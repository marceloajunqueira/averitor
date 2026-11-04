package offsite

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

const bkName = "20261104T030000Z-auto.tar.gz"

func TestReservedAppID(t *testing.T) {
	for _, id := range []string{"apps", "workspaces", "averitor-instance"} {
		if !ReservedAppID(id) {
			t.Errorf("%q deveria ser reservado", id)
		}
	}
	for _, id := range []string{"", "app1", "apps2", "myapps"} {
		if ReservedAppID(id) {
			t.Errorf("%q não deveria ser reservado", id)
		}
	}
}

// Standalone no S3: {prefixo}/apps/{app}/…, {prefixo}/workspaces/{app}/… e {prefixo}/averitor-instance/… (raiz, inalterado).
func TestS3SectionsStandaloneLayout(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3(t)
	f.region = "us-east-1"
	base := f.store(t, "backups")
	put := func(s Store, app string) {
		t.Helper()
		if err := s.Put(ctx, app, bkName, 1, strings.NewReader("z")); err != nil {
			t.Fatal(err)
		}
	}
	put(Section(base, SectionWorkspaces), "ws1")
	put(Section(base, SectionApps), "pub1")
	put(base, "averitor-instance")
	for _, k := range []string{
		"backups/workspaces/ws1/" + bkName, "backups/apps/pub1/" + bkName, "backups/averitor-instance/" + bkName,
	} {
		if _, ok := f.objects[k]; !ok {
			t.Errorf("faltou %s; chaves = %v", k, keys(f.objects))
		}
	}
	// cada seção só enxerga as próprias cópias
	if l, _ := Section(base, SectionWorkspaces).List(ctx, ""); len(l) != 1 || l[0].AppID != "ws1" {
		t.Fatalf("workspaces = %+v", l)
	}
	if l, _ := Section(base, SectionApps).List(ctx, ""); len(l) != 1 || l[0].AppID != "pub1" {
		t.Fatalf("apps = %+v", l)
	}
}

// Multi-tenant no S3: a pasta do tenant é o nome escolhido (slug do primeiro uso), com apps/ e workspaces/ dentro.
func TestS3TenantFolderUsesTheLabelAndSectionsNestInside(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3(t)
	f.region = "us-east-1"
	base := f.store(t, "backups")
	tenant := ScopedFolder(base, "t-0001", "acme-renomeado", "acme")
	if err := Section(tenant, SectionApps).Put(ctx, "pub1", bkName, 1, strings.NewReader("z")); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.objects["backups/acme/apps/pub1/"+bkName]; !ok {
		t.Fatalf("chaves = %v", keys(f.objects))
	}
	// o layout antigo (pasta pelo id do tenant) continua alcançável sem rótulo
	if err := Scoped(base, "t-0001", "").Put(ctx, "ws1", bkName, 1, strings.NewReader("z")); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.objects["backups/t-0001/ws1/"+bkName]; !ok {
		t.Fatalf("chaves = %v", keys(f.objects))
	}
	// nome de pasta que não serve cai na chave
	if err := ScopedFolder(base, "t-0002", "x", "../x y").Put(ctx, "ws1", bkName, 1, strings.NewReader("z")); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.objects["backups/t-0002/ws1/"+bkName]; !ok {
		t.Fatalf("chaves = %v", keys(f.objects))
	}
}

func keys(m map[string][]byte) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Drive: tenant (propriedade com o id, nome do rótulo) > seção > pasta do app > arquivo; a raiz da conexão não mistura nada.
func TestDriveSectionsNestUnderTheTenantFolder(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	base := f.drive(t, oauthCreds, "pasta-compartilhada")
	tenant := ScopedFolder(base, "t-0001", "acme", "pasta-ignorada-no-drive")
	apps, ws := Section(tenant, SectionApps), Section(tenant, SectionWorkspaces)
	if err := apps.Put(WithLabel(ctx, "Orçamento"), "pub1", bkName, 1, strings.NewReader("a")); err != nil {
		t.Fatal(err)
	}
	if err := ws.Put(WithLabel(ctx, "Orçamento"), "ws1", bkName, 1, strings.NewReader("w")); err != nil {
		t.Fatal(err)
	}
	// nomes das pastas: acme > apps|workspaces > app
	names := map[string]string{} // nome -> nome do pai
	byID := map[string]*fakeFile{}
	for _, fl := range f.files {
		byID[fl.ID] = fl
	}
	for _, fl := range f.files {
		if fl.Mime == folderMIME && fl.ID != "pasta-compartilhada" {
			names[fl.Name] = byID[fl.Parent].Name
		}
	}
	if names["acme"] != byID["pasta-compartilhada"].Name || names["apps"] != "acme" || names["workspaces"] != "acme" {
		t.Fatalf("hierarquia = %v", names)
	}
	if l, err := apps.List(ctx, ""); err != nil || len(l) != 1 || l[0].AppID != "pub1" {
		t.Fatalf("apps = %+v %v", l, err)
	}
	if l, err := ws.List(ctx, ""); err != nil || len(l) != 1 || l[0].AppID != "ws1" {
		t.Fatalf("workspaces = %+v %v", l, err)
	}
	rc, err := ws.Open(ctx, "ws1", bkName)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "w" {
		t.Fatalf("conteúdo = %q", b)
	}
	if f.tokens != 1 {
		t.Fatalf("as seções usam o token do Drive base: %d pedidos", f.tokens)
	}
	// a raiz da conexão só tem a pasta do tenant: nada de app nem de seção aparece como app
	if l, _ := base.List(ctx, ""); len(l) != 0 {
		t.Fatalf("a raiz não deveria listar apps: %+v", l)
	}
	// seção direto na raiz da conexão (standalone)
	if err := Section(base, SectionApps).Put(WithLabel(ctx, "Outro"), "pub2", bkName, 1, strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	if l, _ := Section(base, SectionApps).List(ctx, ""); len(l) != 1 || l[0].AppID != "pub2" {
		t.Fatalf("seção na raiz = %+v", l)
	}
}

func TestFanScopesEveryMember(t *testing.T) {
	ctx := context.Background()
	a, b := newScopable(), newScopable()
	f := Fan([]Named{{"padrão", a}, {"B2", b}})
	sec := Section(f, SectionApps)
	if err := sec.Put(ctx, "pub1", bkName, 1, strings.NewReader("z")); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*scopable{a, b} {
		if _, ok := m.files["apps/pub1/"+bkName]; !ok {
			t.Fatalf("faltou a seção em um dos destinos: %v", m.files)
		}
	}
	if l, err := sec.List(ctx, ""); err != nil || len(l) != 1 {
		t.Fatalf("lista = %+v %v", l, err)
	}
}

// scopable é um destino em memória que sabe se separar em seções (o memStore comum não sabe).
type scopable struct {
	mu     *sync.Mutex
	files  map[string]string // prefixo completo + app + "/" + nome
	prefix string
}

func newScopable() *scopable { return &scopable{mu: &sync.Mutex{}, files: map[string]string{}} }

func (s *scopable) Test(context.Context) error { return nil }
func (s *scopable) Scope(key, _ string) Store {
	return &scopable{mu: s.mu, files: s.files, prefix: s.prefix + key + "/"}
}
func (s *scopable) Put(_ context.Context, app, name string, _ int64, r io.Reader) error {
	b, _ := io.ReadAll(r)
	s.mu.Lock()
	s.files[s.prefix+app+"/"+name] = string(b)
	s.mu.Unlock()
	return nil
}
func (s *scopable) List(_ context.Context, app string) ([]Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Object{}
	for k, v := range s.files {
		rest, ok := strings.CutPrefix(k, s.prefix)
		if !ok {
			continue
		}
		a, n, _ := strings.Cut(rest, "/")
		if app == "" || a == app {
			out = append(out, Object{AppID: a, Name: n, Size: int64(len(v))})
		}
	}
	return out, nil
}
func (s *scopable) Open(_ context.Context, app, name string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.files[s.prefix+app+"/"+name]
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(strings.NewReader(v)), nil
}
func (s *scopable) Delete(_ context.Context, app, name string) error {
	s.mu.Lock()
	delete(s.files, s.prefix+app+"/"+name)
	s.mu.Unlock()
	return nil
}

// Mover a pasta do app para a seção só troca o pai: o arquivo continua o mesmo e nada é copiado.
func TestDriveMoveAppAndRenameScope(t *testing.T) {
	ctx := context.Background()
	f := newFakeDrive(t)
	base := f.drive(t, oauthCreds, "pasta-compartilhada")
	tenant := Scoped(base, "t-0001", "acme-antigo")
	legacy := tenant
	cur := Section(tenant, SectionWorkspaces)
	if err := legacy.Put(WithLabel(ctx, "Orçamento"), "ws1", bkName, 1, strings.NewReader("w")); err != nil {
		t.Fatal(err)
	}
	mover, ok := legacy.(FolderMover)
	if !ok {
		t.Fatal("o Drive deveria implementar FolderMover")
	}
	moved, err := mover.MoveApp(ctx, cur, "ws1")
	if err != nil || !moved {
		t.Fatalf("MoveApp = %v, %v", moved, err)
	}
	if f.moves != 1 {
		t.Fatalf("moves = %d", f.moves)
	}
	if l, _ := legacy.List(ctx, ""); len(l) != 0 {
		t.Fatalf("o legado deveria ficar vazio: %+v", l)
	}
	if l, _ := cur.List(ctx, ""); len(l) != 1 || l[0].AppID != "ws1" || l[0].Name != bkName {
		t.Fatalf("a seção deveria ter o backup: %+v", l)
	}
	// segunda vez: nada para mover
	if moved, err := mover.MoveApp(ctx, cur, "ws1"); err != nil || moved {
		t.Fatalf("segunda vez = %v, %v", moved, err)
	}
	// dst que já tem pasta do app: não move (para não haver duas pastas do mesmo app)
	if err := legacy.Put(WithLabel(ctx, "Orçamento"), "ws1", "20261105T030000Z-auto.tar.gz", 1, strings.NewReader("n")); err != nil {
		t.Fatal(err)
	}
	if moved, err := mover.MoveApp(ctx, cur, "ws1"); err != nil || moved {
		t.Fatalf("dst já tem a pasta = %v, %v", moved, err)
	}
	// destino de outro tipo ou outro Drive: não move
	if moved, _ := mover.MoveApp(ctx, newMem(), "ws1"); moved {
		t.Fatal("outro tipo de destino não deveria mover")
	}
	other := newFakeDrive(t).drive(t, oauthCreds, "pasta-compartilhada")
	if moved, _ := mover.MoveApp(ctx, other, "ws1"); moved {
		t.Fatal("outro Drive não deveria mover")
	}

	// renomear a pasta do tenant: achada pela chave, só o nome muda
	if err := tenant.(ScopeRenamer).RenameScope(ctx, "acme-novo"); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, fl := range f.files {
		if fl.Props[propScope] == "t-0001" {
			names = append(names, fl.Name)
		}
	}
	if len(names) != 1 || names[0] != "acme-novo" {
		t.Fatalf("pasta do tenant = %v", names)
	}
	if err := tenant.(ScopeRenamer).RenameScope(ctx, "acme-novo"); err != nil { // idempotente
		t.Fatal(err)
	}
	if l, _ := cur.List(ctx, ""); len(l) != 1 {
		t.Fatalf("depois de renomear continua acessível: %+v", l)
	}
	// o Drive sem escopo e escopo ainda sem pasta não fazem nada
	if err := base.RenameScope(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if err := Scoped(base, "t-9999", "z").(ScopeRenamer).RenameScope(ctx, "novo"); err != nil {
		t.Fatal(err)
	}
}

func TestS3CopyToCopiesOnTheServerAndRefusesOtherAccounts(t *testing.T) {
	ctx := context.Background()
	f := newFakeS3(t)
	f.region = "us-east-1"
	base := f.store(t, "backups")
	legacy := Scoped(base, "t-0001", "").(*S3)
	cur := Section(ScopedFolder(base, "t-0001", "acme", "acme"), SectionWorkspaces).(*S3)
	if err := legacy.Put(ctx, "ws1", bkName, 3, strings.NewReader("abc")); err != nil {
		t.Fatal(err)
	}
	ok, err := legacy.CopyTo(ctx, cur, "ws1", bkName)
	if err != nil || !ok {
		t.Fatalf("CopyTo = %v, %v", ok, err)
	}
	if f.copies != 1 || string(f.objects["backups/acme/workspaces/ws1/"+bkName]) != "abc" {
		t.Fatalf("cópia no servidor: copies=%d chaves=%v", f.copies, keys(f.objects))
	}
	if _, still := f.objects["backups/t-0001/ws1/"+bkName]; !still {
		t.Fatal("CopyTo não apaga a origem")
	}
	// objeto que não existe: o S3 recusa e quem chama copia pelo fluxo (que também falhará)
	if ok, err := legacy.CopyTo(ctx, cur, "ws1", "nao-existe.tar.gz"); err != nil || ok {
		t.Fatalf("inexistente = %v, %v", ok, err)
	}
	// destinos de outro tipo ou outra conta
	if ok, _ := legacy.CopyTo(ctx, newMem(), "ws1", bkName); ok {
		t.Fatal("outro tipo de destino não deveria copiar no servidor")
	}
	otherBucket := *cur
	otherBucket.Bucket = "outro"
	if ok, _ := legacy.CopyTo(ctx, &otherBucket, "ws1", bkName); ok {
		t.Fatal("outro bucket não deveria copiar no servidor")
	}
}

func TestDualReadsBothLayoutsWritesOnlyTheNewOneAndDeletesFromBoth(t *testing.T) {
	ctx := context.Background()
	legacy, current := newScopable(), newScopable()
	// o layout antigo tem apps na raiz, mais as pastas do layout novo e a do Averitor (não são apps)
	_ = legacy.Put(ctx, "ws-velho", bkName, 1, strings.NewReader("v"))
	_ = legacy.Put(ctx, "ws-igual", bkName, 1, strings.NewReader("l"))
	_ = legacy.Put(ctx, "apps", "x.avpub", 1, strings.NewReader("x"))
	_ = legacy.Put(ctx, "averitor-instance", "i.enc", 1, strings.NewReader("i"))
	_ = current.Put(ctx, "ws-igual", bkName, 1, strings.NewReader("n"))
	d := NewDual(legacy, current)

	list, err := d.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, o := range list {
		got[o.AppID] = true
	}
	if len(list) != 2 || !got["ws-velho"] || !got["ws-igual"] {
		t.Fatalf("lista = %+v", list)
	}
	// o mesmo backup nos dois layouts: abre o do novo
	rc, err := d.Open(ctx, "ws-igual", bkName)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(rc); string(b) != "n" {
		t.Fatalf("abriu %q, esperado o do layout novo", b)
	}
	rc.Close()
	if rc, err = d.Open(ctx, "ws-velho", bkName); err != nil {
		t.Fatal(err)
	} else {
		rc.Close()
	}
	if _, err := d.Open(ctx, "ninguem", bkName); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inexistente = %v", err)
	}
	// gravar vai só para o novo
	if err := d.Put(ctx, "ws-novo", bkName, 1, strings.NewReader("z")); err != nil {
		t.Fatal(err)
	}
	if l, _ := legacy.List(ctx, "ws-novo"); len(l) != 0 {
		t.Fatalf("o layout antigo não recebe cópias novas: %+v", l)
	}
	if l, _ := current.List(ctx, "ws-novo"); len(l) != 1 {
		t.Fatalf("o layout novo deveria ter a cópia: %+v", l)
	}
	// apagar tira dos dois
	if err := d.Delete(ctx, "ws-igual", bkName); err != nil {
		t.Fatal(err)
	}
	if l, _ := legacy.List(ctx, "ws-igual"); len(l) != 0 {
		t.Fatal("deveria ter apagado do antigo")
	}
	if l, _ := current.List(ctx, "ws-igual"); len(l) != 0 {
		t.Fatal("deveria ter apagado do novo")
	}
	// sem layout antigo, devolve o novo
	if NewDual(nil, current) != Store(current) {
		t.Fatal("sem legado devolve o destino novo")
	}
}
