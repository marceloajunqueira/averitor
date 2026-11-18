package backups

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/settings"
)

// memStore é um destino externo em memória.
type memStore struct {
	files   map[string][]byte // appID/name
	putErr  error
	listErr error
}

func newMemStore() *memStore { return &memStore{files: map[string][]byte{}} }

func (m *memStore) Test(context.Context) error { return nil }
func (m *memStore) Put(_ context.Context, appID, name string, _ int64, r io.Reader) error {
	if m.putErr != nil {
		return m.putErr
	}
	b, err := io.ReadAll(r)
	m.files[appID+"/"+name] = b
	return err
}
func (m *memStore) List(_ context.Context, appID string) ([]offsite.Object, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	var out []offsite.Object
	for k, b := range m.files {
		a, n := k[:indexByte(k, '/')], k[indexByte(k, '/')+1:]
		if appID == "" || a == appID {
			out = append(out, offsite.Object{AppID: a, Name: n, Size: int64(len(b))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func (m *memStore) Open(_ context.Context, appID, name string) (io.ReadCloser, error) {
	b, ok := m.files[appID+"/"+name]
	if !ok {
		return nil, offsite.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (m *memStore) Delete(_ context.Context, appID, name string) error {
	delete(m.files, appID+"/"+name)
	return nil
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

type fakeRemotes struct {
	store *memStore
	err   error
}

func (f fakeRemotes) Store(context.Context, string, string) (offsite.Store, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.store, nil
}
func (fakeRemotes) Name(context.Context, string, string) string { return "Drive da empresa" }

func localFiles(t *testing.T, s *Service, appID string) []string {
	t.Helper()
	l, err := s.list(context.Background(), appID)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, b := range l {
		out = append(out, b.Name)
	}
	return out
}

func TestCreateStoredByDestination(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 10, 3, 0, 0, 0, time.UTC)

	// só no servidor: nada sobe
	s := newSvc(t, now)
	ms := newMemStore()
	b, err := s.createStored(ctx, &destination{storage: settings.StorageLocal}, "app1", KindManual)
	if err != nil || !b.Local || b.External || len(ms.files) != 0 {
		t.Fatalf("local: %+v %v", b, err)
	}

	// ambos: fica nos dois
	s = newSvc(t, now)
	b, err = s.createStored(ctx, &destination{storage: settings.StorageBoth, store: ms}, "app1", KindManual)
	if err != nil || !b.Local || !b.External || len(ms.files) != 1 || len(localFiles(t, s, "app1")) != 1 {
		t.Fatalf("ambos: %+v %v %v", b, err, ms.files)
	}
	if string(ms.files["app1/"+b.Name]) != "zip" {
		t.Fatalf("conteúdo enviado: %q", ms.files["app1/"+b.Name])
	}

	// só externo: sobe e sai do servidor
	s = newSvc(t, now)
	ms = newMemStore()
	b, err = s.createStored(ctx, &destination{storage: settings.StorageExternal, store: ms}, "app1", KindAuto)
	if err != nil || b.Local || !b.External || len(ms.files) != 1 || len(localFiles(t, s, "app1")) != 0 {
		t.Fatalf("externo: %+v %v", b, err)
	}

	// a cópia antes de restaurar nunca sai do servidor
	b, err = s.createStored(ctx, &destination{storage: settings.StorageExternal, store: ms}, "app1", KindPreRestore)
	if err != nil || !b.Local || len(ms.files) != 1 || len(localFiles(t, s, "app1")) != 1 {
		t.Fatalf("pre-restore: %+v %v", b, err)
	}

	// falha no envio: o backup do servidor fica e o erro volta
	s = newSvc(t, now)
	ms = newMemStore()
	ms.putErr = errors.New("sem espaço no Drive")
	b, err = s.createStored(ctx, &destination{storage: settings.StorageExternal, store: ms}, "app1", KindManual)
	if err == nil || b == nil || len(localFiles(t, s, "app1")) != 1 {
		t.Fatalf("falha no envio: %+v %v", b, err)
	}

	// destino externo que não pôde ser montado: idem
	s = newSvc(t, now)
	_, err = s.createStored(ctx, &destination{storage: settings.StorageBoth, err: errors.New("credenciais")}, "app1", KindManual)
	if err == nil || len(localFiles(t, s, "app1")) != 1 {
		t.Fatalf("sem destino: %v", err)
	}
}

func TestMergeMarksWhereEachBackupLives(t *testing.T) {
	local := []Info{
		{Name: "20260701T030000Z-auto.tar.gz", Kind: KindAuto, CreatedAt: "2026-07-01T03:00:00Z", SizeBytes: 10, Local: true},
		{Name: "20260702T030000Z-auto.tar.gz", Kind: KindAuto, CreatedAt: "2026-07-02T03:00:00Z", SizeBytes: 20, Local: true},
	}
	ext := []offsite.Object{{Name: "20260702T030000Z-auto.tar.gz", Size: 20}, {Name: "20260703T030000Z-manual.tar.gz", Size: 30}, {Name: "lixo.txt", Size: 5}}
	got := merge(local, ext)
	if len(got) != 3 || got[0].Name != "20260703T030000Z-manual.tar.gz" || got[0].Local || !got[0].External || got[0].Kind != KindManual {
		t.Fatalf("merge: %+v", got)
	}
	if !got[1].Local || !got[1].External || got[2].External || !got[2].Local {
		t.Fatalf("marcas: %+v", got)
	}
	l, e := sumBytes(got)
	if l != 30 || e != 50 {
		t.Fatalf("bytes local=%d externo=%d", l, e)
	}
}

func TestDailyAppWithExternalStoreAvoidsDuplicatesAndPrunesBothSides(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 4, 0, 0, 0, time.UTC)
	s := newSvc(t, now)
	ms := newMemStore()
	dest := &destination{storage: settings.StorageExternal, store: ms}
	st := &settings.Settings{BackupRetentionDays: 7}
	app := &apps.App{ID: "app1", Name: "vendas"}

	for _, n := range []string{"20260701T030000Z-auto.tar.gz", "20260719T030000Z-auto.tar.gz"} {
		ms.files["app1/"+n] = []byte("x")
	}
	objs, _ := ms.List(ctx, "app1")
	if err := s.dailyApp(ctx, app, st, dest, objs, now, true); err != nil {
		t.Fatal(err)
	}
	if _, ok := ms.files["app1/20260720T040000Z-auto.tar.gz"]; !ok {
		t.Fatalf("o backup do dia deveria ter subido: %v", ms.files)
	}
	if _, ok := ms.files["app1/20260701T030000Z-auto.tar.gz"]; ok {
		t.Fatal("a cópia externa vencida deveria ser apagada")
	}
	if len(ms.files) != 2 || len(localFiles(t, s, "app1")) != 0 {
		t.Fatalf("restaram: %v local=%v", ms.files, localFiles(t, s, "app1"))
	}

	// nova rodada no mesmo dia: o backup automático já existe no destino externo, então não duplica
	objs, _ = ms.List(ctx, "app1")
	s.Now = func() time.Time { return now.Add(time.Hour) }
	if err := s.dailyApp(ctx, app, st, dest, objs, now.Add(time.Hour), true); err != nil {
		t.Fatal(err)
	}
	if len(ms.files) != 2 {
		t.Fatalf("duplicou: %v", ms.files)
	}
}

func TestDailyAppPrunesEvenWhenTheDailyBackupFails(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 4, 0, 0, 0, time.UTC)
	s := newSvc(t, now)
	ms := newMemStore()
	ms.putErr = errors.New("sem espaço no Drive")
	dest := &destination{storage: settings.StorageBoth, store: ms}
	app := &apps.App{ID: "app1", Name: "vendas"}
	for _, n := range []string{"20260701T030000Z-auto.tar.gz", "20260715T030000Z-auto.tar.gz"} {
		ms.files["app1/"+n] = []byte("x")
	}
	objs, _ := ms.List(ctx, "app1")
	if err := s.dailyApp(ctx, app, &settings.Settings{BackupRetentionDays: 7}, dest, objs, now, true); err == nil {
		t.Fatal("a falha do envio deveria voltar")
	}
	if _, ok := ms.files["app1/20260701T030000Z-auto.tar.gz"]; ok {
		t.Fatalf("o vencido deveria sair mesmo com o backup do dia falhando: %v", ms.files)
	}
}

func TestPruneNeverDeletesTheNewestAcrossBothSides(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)
	s := newSvc(t, now)
	ms := newMemStore()
	ms.files["app1/20260701T030000Z-auto.tar.gz"] = []byte("x")
	objs, _ := ms.List(ctx, "app1")
	dest := &destination{storage: settings.StorageExternal, store: ms}
	app := &apps.App{ID: "app1", Name: "vendas"}
	// tudo vencido, mas o único backup existente (o externo) é o mais novo: fica
	if err := s.dailyApp(ctx, app, &settings.Settings{BackupRetentionDays: 7}, dest, objs, now, false); err != nil {
		t.Fatal(err)
	}
	if len(ms.files) != 1 {
		t.Fatalf("o mais recente deve ficar: %v", ms.files)
	}
}

func TestDownloadBringsTheExternalCopyToTheServer(t *testing.T) {
	ctx := context.Background()
	s := newSvc(t, time.Now())
	ms := newMemStore()
	ms.files["app1/20260701T030000Z-manual.tar.gz"] = []byte("conteudo")
	if err := s.download(ctx, ms, "app1", "20260701T030000Z-manual.tar.gz"); err != nil {
		t.Fatal(err)
	}
	b, err := s.Runtime.StatBackup(ctx, "app1", "20260701T030000Z-manual.tar.gz")
	if err != nil || b.Size != int64(len("conteudo")) {
		t.Fatalf("stat = %+v %v", b, err)
	}
	if err := s.download(ctx, ms, "app1", "20260702T030000Z-manual.tar.gz"); !errors.Is(err, offsite.ErrNotFound) {
		t.Fatalf("inexistente = %v", err)
	}
	if _, err := s.Runtime.StatBackup(ctx, "app1", "20260702T030000Z-manual.tar.gz"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("não deveria existir: %v", err)
	}
}

func TestDestinationFollowsTheSettings(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	set := settings.New(d)
	ms := newMemStore()
	s := &Service{Settings: set, Remotes: fakeRemotes{store: ms}}

	if dest, err := s.destination(ctx, org); err != nil || dest.external() || dest.store != nil {
		t.Fatalf("padrão deve ser local: %+v %v", dest, err)
	}
	in := settings.Defaults()
	in.BackupStorage, in.BackupConnectionID = settings.StorageBoth, "conn1"
	if _, err := set.Save(ctx, org, in); err != nil {
		t.Fatal(err)
	}
	dest, err := s.destination(ctx, org)
	if err != nil || !dest.external() || !dest.keepsLocal() || dest.store == nil || dest.connID != "conn1" {
		t.Fatalf("ambos: %+v %v", dest, err)
	}
	in.BackupStorage = settings.StorageExternal
	_, _ = set.Save(ctx, org, in)
	if dest, _ := s.destination(ctx, org); dest.keepsLocal() {
		t.Fatal("só externo não guarda no servidor")
	}

	// conexão que não monta: o erro vai no destino (a listagem avisa; o backup falha)
	s.Remotes = fakeRemotes{err: errors.New("credenciais")}
	if dest, err := s.destination(ctx, org); err != nil || dest.err == nil || dest.store != nil {
		t.Fatalf("erro do destino: %+v %v", dest, err)
	}

	// sem o resolvedor tudo fica no servidor
	s.Remotes = nil
	if dest, _ := s.destination(ctx, org); dest.external() {
		t.Fatal("sem Remotes o destino é local")
	}
}

func TestSettingsRequireConnectionForExternalStorage(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	set := settings.New(d)
	in := settings.Defaults()
	in.BackupStorage = settings.StorageExternal
	if _, err := set.Save(context.Background(), org, in); err == nil {
		t.Fatal("externo sem conexão deveria ser recusado")
	}
	in.BackupStorage = "nuvem"
	if _, err := set.Save(context.Background(), org, in); err == nil {
		t.Fatal("valor desconhecido deveria ser recusado")
	}
}

func TestTransferCancelsWhenItStopsMoving(t *testing.T) {
	old := stallAfter
	stallAfter = 60 * time.Millisecond
	defer func() { stallAfter = old }()
	s := newSvc(t, time.Now())
	block := make(chan struct{})
	defer close(block)
	pr, pw := io.Pipe()
	defer pw.Close()
	err := s.transfer(context.Background(), "app1", "o envio", pr, func(ctx context.Context, r io.Reader) error {
		go func() { <-ctx.Done(); pr.CloseWithError(ctx.Err()) }()
		_, err := io.Copy(io.Discard, r) // nunca recebe nada: simula a rede parada
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "parou de andar") {
		t.Fatalf("envio parado deveria virar erro claro: %v", err)
	}
}

func TestTransferReportsProgress(t *testing.T) {
	s := newSvc(t, time.Now())
	s.setStep("app1", StepUpload, 8)
	err := s.transfer(context.Background(), "app1", "o envio", strings.NewReader("12345678"), func(ctx context.Context, r io.Reader) error {
		_, err := io.Copy(io.Discard, r)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if name, done, total := s.stepOf("app1"); name != StepUpload || done != 8 || total != 8 {
		t.Fatalf("andamento = %s %d/%d", name, done, total)
	}
	s.fail("app1", errors.New("Google Drive: cota"))
	if msg, at := s.lastFail("app1"); msg != "Google Drive: cota" || at == "" {
		t.Fatalf("falha = %q %q", msg, at)
	}
	s.clearFail("app1")
	if msg, _ := s.lastFail("app1"); msg != "" {
		t.Fatal("a falha deveria sumir")
	}
}

type fakeDefault struct {
	store *memStore
	err   error
}

func (f fakeDefault) Store(context.Context, string) (offsite.Store, string, error) {
	if f.err != nil {
		return nil, "Averitor Padrão", f.err
	}
	if f.store == nil {
		return nil, "", nil
	}
	return f.store, "Averitor Padrão", nil
}

func TestAveritorPadraoOnAnExternalDestination(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	set := settings.New(d)
	padrao, own := newMemStore(), newMemStore()
	s := &Service{Settings: set, Remotes: fakeRemotes{store: own}, Default: fakeDefault{store: padrao}}

	// Padrão sozinho (nada configurado): vai ao destino da central e não fica no servidor
	dest, err := s.destination(ctx, org)
	if err != nil || dest.storage != settings.StorageExternal || dest.keepsLocal() || dest.store == nil || dest.name != "Averitor Padrão" {
		t.Fatalf("padrão externo: %+v %v", dest, err)
	}

	// Padrão + integração própria: grava nos dois destinos externos e nada no servidor
	in := settings.Defaults()
	in.BackupStorage, in.BackupConnectionID = settings.StorageBoth, "conn1"
	if _, err := set.Save(ctx, org, in); err != nil {
		t.Fatal(err)
	}
	dest, _ = s.destination(ctx, org)
	if dest.keepsLocal() || dest.store == nil || dest.name != "Averitor Padrão, Drive da empresa" || dest.connID != "conn1" {
		t.Fatalf("padrão + própria: %+v", dest)
	}
	now := time.Date(2026, 7, 10, 3, 0, 0, 0, time.UTC)
	svc := newSvc(t, now)
	b, err := svc.createStored(ctx, dest, "app1", KindManual)
	if err != nil || b.Local || !b.External || len(padrao.files) != 1 || len(own.files) != 1 || len(localFiles(t, svc, "app1")) != 0 {
		t.Fatalf("envio aos dois: %+v %v %v %v", b, err, padrao.files, own.files)
	}

	// só a integração própria: o Padrão fica de fora
	in.BackupStorage = settings.StorageExternal
	_, _ = set.Save(ctx, org, in)
	dest, _ = s.destination(ctx, org)
	if dest.name != "Drive da empresa" || dest.keepsLocal() {
		t.Fatalf("só própria: %+v", dest)
	}

	// Padrão na pasta do servidor (a central não definiu destino externo): como era "local"
	s.Default = fakeDefault{}
	in.BackupStorage = settings.StorageBoth
	_, _ = set.Save(ctx, org, in)
	if dest, _ = s.destination(ctx, org); dest.storage != settings.StorageBoth || !dest.keepsLocal() || dest.name != "Drive da empresa" {
		t.Fatalf("padrão local + própria: %+v", dest)
	}

	// o destino padrão não monta: o erro vai no destino e nada é enviado pela metade
	s.Default = fakeDefault{err: errors.New("credenciais do padrão")}
	if dest, _ = s.destination(ctx, org); dest.err == nil || dest.store != nil || dest.keepsLocal() {
		t.Fatalf("erro do padrão: %+v", dest)
	}
}
