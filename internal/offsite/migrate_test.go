package offsite

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

const bk2 = "20261105T030000Z-auto.tar.gz"

// failing derruba o Put de um nome para simular uma passada interrompida.
type failing struct {
	Store
	failOnce map[string]bool
}

func (f *failing) Put(ctx context.Context, app, name string, size int64, r io.Reader) error {
	if f.failOnce[app+"/"+name] {
		delete(f.failOnce, app+"/"+name)
		_, _ = io.Copy(io.Discard, r)
		return errors.New("rede caiu")
	}
	return f.Store.Put(ctx, app, name, size, r)
}

func sizes(t *testing.T, s Store) map[string]string {
	t.Helper()
	l, err := s.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, o := range l {
		out[o.AppID+"/"+o.Name] = "x"
	}
	return out
}

// Pelo fluxo (destinos sem cópia no servidor): idempotente, retomável e sem nunca perder uma cópia.
func TestMigrateLayoutByStreamIsResumableAndNeverLosesACopy(t *testing.T) {
	ctx := context.Background()
	raw := newScopable()
	_ = raw.Put(ctx, "ws1", bkName, 3, strings.NewReader("abc"))
	_ = raw.Put(ctx, "ws1", bk2, 3, strings.NewReader("def"))
	_ = raw.Put(ctx, "ws2", bkName, 3, strings.NewReader("ghi"))
	_ = raw.Put(ctx, "averitor-instance", "i.enc", 1, strings.NewReader("i")) // reservado: fica
	_ = raw.Put(ctx, "apps", "x.avpub", 1, strings.NewReader("x"))            // reservado: fica
	cur := &failing{Store: Section(raw, SectionWorkspaces), failOnce: map[string]bool{"ws1/" + bk2: true}}

	res, err := MigrateLayout(ctx, raw, cur)
	if err == nil || res.Done || res.Left != 1 || res.Objects != 2 {
		t.Fatalf("1ª passada interrompida: %+v %v", res, err)
	}
	// a cópia que falhou continua no antigo; nenhuma ficou ausente
	if got := sizes(t, raw); got["ws1/"+bk2] == "" {
		t.Fatalf("a cópia que falhou deveria continuar no layout antigo: %v", got)
	}
	// segunda passada termina
	res, err = MigrateLayout(ctx, raw, cur)
	if err != nil || !res.Done || res.Left != 0 || res.Objects != 1 {
		t.Fatalf("2ª passada: %+v %v", res, err)
	}
	// terceira: nada a fazer
	if res, err = MigrateLayout(ctx, raw, cur); err != nil || !res.Done || res.Objects != 0 || res.Apps != 0 {
		t.Fatalf("3ª passada: %+v %v", res, err)
	}
	// tudo no layout novo, e os reservados intocados
	for _, k := range []string{"ws1/" + bkName, "ws1/" + bk2, "ws2/" + bkName} {
		if _, ok := raw.files["workspaces/"+k]; !ok {
			t.Errorf("faltou workspaces/%s: %v", k, raw.files)
		}
		if _, ok := raw.files[k]; ok {
			t.Errorf("%s deveria ter saído da raiz", k)
		}
	}
	if raw.files["workspaces/ws1/"+bkName] != "abc" {
		t.Fatal("conteúdo diferente")
	}
	if _, ok := raw.files["averitor-instance/i.enc"]; !ok {
		t.Fatal("o backup do Averitor deveria ficar na raiz")
	}
	if _, ok := raw.files["apps/x.avpub"]; !ok {
		t.Fatal("as cópias de apps publicados deveriam ficar")
	}
}

func TestMigrateLayoutResumesWhenTheNewLayoutAlreadyHasTheCopy(t *testing.T) {
	ctx := context.Background()
	raw := newScopable()
	_ = raw.Put(ctx, "ws1", bkName, 3, strings.NewReader("abc"))
	cur := Section(raw, SectionWorkspaces)
	_ = cur.Put(ctx, "ws1", bkName, 3, strings.NewReader("abc")) // o envio terminou, mas a antiga não foi apagada
	res, err := MigrateLayout(ctx, raw, cur)
	if err != nil || !res.Done || res.Objects != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, ok := raw.files["ws1/"+bkName]; ok {
		t.Fatal("a cópia antiga deveria ter sido apagada")
	}
}

func TestMigrateLayoutKeepsTheOldCopyWhenTheSizesDiffer(t *testing.T) {
	ctx := context.Background()
	raw := newScopable()
	_ = raw.Put(ctx, "ws1", bkName, 3, strings.NewReader("abc"))
	bad := &truncating{Store: Section(raw, SectionWorkspaces)}
	res, err := MigrateLayout(ctx, raw, bad)
	if err == nil || res.Done {
		t.Fatalf("deveria falhar: %+v %v", res, err)
	}
	if _, ok := raw.files["ws1/"+bkName]; !ok {
		t.Fatal("a cópia antiga não pode ser apagada quando a nova não confere")
	}
}

// truncating grava só metade do que recebe.
type truncating struct{ Store }

func (t *truncating) Put(ctx context.Context, app, name string, size int64, r io.Reader) error {
	b, _ := io.ReadAll(r)
	return t.Store.Put(ctx, app, name, int64(len(b)/2), strings.NewReader(string(b[:len(b)/2])))
}

func TestMigrateLayoutWithTheSameStoreIsANoop(t *testing.T) {
	raw := newScopable()
	_ = raw.Put(context.Background(), "ws1", bkName, 1, strings.NewReader("a"))
	res, err := MigrateLayout(context.Background(), raw, raw)
	if err != nil || !res.Done {
		t.Fatalf("%+v %v", res, err)
	}
	if len(raw.files) != 1 {
		t.Fatal("não pode apagar nada")
	}
}

// No S3 a cópia é no servidor (CopyObject): o arquivo não passa pelo Averitor.
func TestMigrateLayoutOnS3CopiesOnTheServer(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3(t)
	f.region = "us-east-1"
	base := f.store(t, "backups")
	legacy := Scoped(base, "t-0001", "")
	cur := Section(ScopedFolder(base, "t-0001", "acme", "acme"), SectionWorkspaces)
	_ = legacy.Put(ctx, "ws1", bkName, 3, strings.NewReader("abc"))
	_ = legacy.Put(ctx, "ws2", bkName, 3, strings.NewReader("def"))
	puts := f.puts
	res, err := MigrateLayout(ctx, legacy, cur)
	if err != nil || !res.Done || res.Objects != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if f.copies != 2 || f.puts != puts {
		t.Fatalf("deveria copiar no servidor: copies=%d puts=%d→%d", f.copies, puts, f.puts)
	}
	if string(f.objects["backups/acme/workspaces/ws1/"+bkName]) != "abc" {
		t.Fatalf("chaves = %v", keys(f.objects))
	}
	if _, still := f.objects["backups/t-0001/ws1/"+bkName]; still {
		t.Fatal("a antiga deveria ter sido apagada")
	}
}

// No Drive a pasta do app só troca de pai: nenhum arquivo é copiado.
func TestMigrateLayoutOnDriveMovesFolders(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	base := f.drive(t, oauthCreds, "pasta-compartilhada")
	_ = base.Put(WithLabel(ctx, "A"), "ws1", bkName, 1, strings.NewReader("a"))
	_ = base.Put(WithLabel(ctx, "B"), "ws2", bkName, 1, strings.NewReader("b"))
	// segunda cópia do ws1 já presente na seção de destino: cai no fluxo, sem duplicar a pasta
	cur := Section(base, SectionWorkspaces)
	files := len(f.files)
	res, err := MigrateLayout(ctx, base, cur)
	if err != nil || !res.Done || res.Apps != 2 || res.Objects != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if f.moves != 2 {
		t.Fatalf("moves = %d", f.moves)
	}
	if len(f.files) != files+1 { // só a pasta da seção foi criada
		t.Fatalf("arquivos %d → %d", files, len(f.files))
	}
	if l, _ := cur.List(ctx, ""); len(l) != 2 {
		t.Fatalf("seção = %+v", l)
	}
	if res, err = MigrateLayout(ctx, base, cur); err != nil || !res.Done || res.Apps != 0 {
		t.Fatalf("2ª passada: %+v %v", res, err)
	}
}
