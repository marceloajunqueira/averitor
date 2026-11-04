package backups

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/settings"
)

// treeStore é um destino em memória que sabe se separar em subpastas (Scope), como o Drive e o S3.
type treeStore struct {
	mu     *sync.Mutex
	files  map[string]string // caminho completo: prefixo + app + "/" + nome
	prefix string
}

func newTree() *treeStore { return &treeStore{mu: &sync.Mutex{}, files: map[string]string{}} }

func (s *treeStore) Test(context.Context) error { return nil }
func (s *treeStore) Scope(key, _ string) offsite.Store {
	return &treeStore{mu: s.mu, files: s.files, prefix: s.prefix + key + "/"}
}
func (s *treeStore) Put(_ context.Context, app, name string, _ int64, r io.Reader) error {
	b, _ := io.ReadAll(r)
	s.mu.Lock()
	s.files[s.prefix+app+"/"+name] = string(b)
	s.mu.Unlock()
	return nil
}
func (s *treeStore) List(_ context.Context, app string) ([]offsite.Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []offsite.Object
	for k, v := range s.files {
		rest, ok := strings.CutPrefix(k, s.prefix)
		if !ok {
			continue
		}
		a, n, _ := strings.Cut(rest, "/")
		if app == "" || a == app {
			out = append(out, offsite.Object{AppID: a, Name: n, Size: int64(len(v))})
		}
	}
	return out, nil
}
func (s *treeStore) Open(_ context.Context, app, name string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.files[s.prefix+app+"/"+name]
	if !ok {
		return nil, offsite.ErrNotFound
	}
	return io.NopCloser(strings.NewReader(v)), nil
}
func (s *treeStore) Delete(_ context.Context, app, name string) error {
	s.mu.Lock()
	delete(s.files, s.prefix+app+"/"+name)
	s.mu.Unlock()
	return nil
}

type treeRemotes struct{ root *treeStore }

func (r treeRemotes) Store(context.Context, string, string) (offsite.Store, error) {
	return r.root, nil
}
func (treeRemotes) Name(context.Context, string, string) string { return "S3" }

const oldBackup = "20260701T030000Z-auto.tar.gz"

// Backups antigos (pasta do app na raiz) continuam listados enquanto o layout do destino é v1; os novos vão para workspaces/.
// Marcado o v2, só o layout novo vale.
func TestWorkspaceBackupsReadBothLayoutsUntilTheDestinationIsMarkedV2(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	set := settings.New(d)
	root := newTree()
	root.files["app1/"+oldBackup] = "antigo"
	root.files["apps/app9/x.avpub"] = "publicado"       // do layout novo: não é app
	root.files["averitor-instance/i.enc"] = "instancia" // nem o do Averitor
	in := settings.Defaults()
	in.BackupStorage, in.BackupConnectionID = settings.StorageExternal, "conn1"
	if _, err := set.Save(ctx, org, in); err != nil {
		t.Fatal(err)
	}
	s := &Service{Settings: set, Remotes: treeRemotes{root}, Now: func() time.Time { return time.Date(2026, 7, 10, 3, 0, 0, 0, time.UTC) }}

	dest, err := s.destination(ctx, org)
	if err != nil || dest.store == nil || len(dest.parts) != 1 || dest.parts[0].legacy == nil {
		t.Fatalf("destino: %+v %v", dest, err)
	}
	if got, err := dest.store.List(ctx, ""); err != nil || len(got) != 1 || got[0].AppID != "app1" || got[0].Name != oldBackup {
		t.Fatalf("lista (v1) = %+v %v", got, err)
	}
	rc, err := dest.store.Open(ctx, "app1", oldBackup)
	if err != nil {
		t.Fatalf("o backup antigo deveria abrir: %v", err)
	}
	rc.Close()

	// gravação nova: só no layout novo
	if err := dest.store.Put(ctx, "app1", "20260710T030000Z-manual.tar.gz", 3, strings.NewReader("zip")); err != nil {
		t.Fatal(err)
	}
	if _, ok := root.files["workspaces/app1/20260710T030000Z-manual.tar.gz"]; !ok {
		t.Fatalf("a cópia nova deveria ir para workspaces/: %v", keysOf(root.files))
	}
	if got, _ := dest.store.List(ctx, "app1"); len(got) != 2 {
		t.Fatalf("antigo + novo = %+v", got)
	}

	// migrado: marca v2 e o layout antigo deixa de ser lido
	if err := set.SetBackupLayout(ctx, org, "conn1", settings.LayoutV2); err != nil {
		t.Fatal(err)
	}
	dest, _ = s.destination(ctx, org)
	if dest.parts[0].legacy != nil {
		t.Fatal("em v2 não há mais leitura do layout antigo")
	}
	if got, _ := dest.store.List(ctx, ""); len(got) != 1 || got[0].Name != "20260710T030000Z-manual.tar.gz" {
		t.Fatalf("lista (v2) = %+v", got)
	}

	// outra seção (apps publicados) nunca lê o layout antigo
	pub, err := s.Destination(ctx, org, offsite.SectionApps)
	if err != nil || pub.Store() == nil || pub.Name() != "S3" || pub.ConnectionID() != "conn1" || !pub.External() || pub.KeepsLocal() {
		t.Fatalf("destino dos apps: %+v %v", pub, err)
	}
	if err := pub.Store().Put(ctx, "pub1", "x.avpub", 1, strings.NewReader("p")); err != nil {
		t.Fatal(err)
	}
	if _, ok := root.files["apps/pub1/x.avpub"]; !ok {
		t.Fatalf("o backup do app publicado deveria ir para apps/: %v", keysOf(root.files))
	}
	if got, _ := pub.Store().List(ctx, ""); len(got) != 2 { // pub1 e o app9 já existente na seção
		t.Fatalf("lista dos apps = %+v", got)
	}
}

func keysOf(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestMigrateLayoutMarksTheDestinationV2AndTheDailyRunDoesIt(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	set := settings.New(d)
	root := newTree()
	root.files["app1/"+oldBackup] = "antigo"
	root.files["app2/"+oldBackup] = "antigo2"
	in := settings.Defaults()
	in.BackupStorage, in.BackupConnectionID = settings.StorageExternal, "conn1"
	if _, err := set.Save(ctx, org, in); err != nil {
		t.Fatal(err)
	}
	s := &Service{Settings: set, Remotes: treeRemotes{root}}

	st, err := s.MigrateLayout(ctx, org)
	if err != nil || len(st) != 1 || st[0].Layout != settings.LayoutV2 || st[0].Moved != 2 || st[0].Left != 0 || st[0].Error != "" {
		t.Fatalf("status = %+v %v", st, err)
	}
	for _, k := range []string{"workspaces/app1/" + oldBackup, "workspaces/app2/" + oldBackup} {
		if _, ok := root.files[k]; !ok {
			t.Errorf("faltou %s: %v", k, keysOf(root.files))
		}
	}
	if len(root.files) != 2 {
		t.Fatalf("sobrou algo no layout antigo: %v", keysOf(root.files))
	}
	if m, _ := set.BackupLayout(ctx, org); m["conn1"] != settings.LayoutV2 {
		t.Fatalf("layout = %v", m)
	}
	// migrado: nada mais a fazer, e o destino não lê mais o layout antigo
	st, err = s.MigrateLayout(ctx, org)
	if err != nil || st[0].Moved != 0 || st[0].Layout != settings.LayoutV2 {
		t.Fatalf("2ª vez: %+v %v", st, err)
	}
	dest, _ := s.destination(ctx, org)
	if dest.pendingLayout() {
		t.Fatal("não deveria haver migração pendente")
	}
}

func TestMigrateLayoutRefusesParallelRunsForTheSameOrg(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	s := &Service{Settings: settings.New(d)}
	mu, _ := layoutRuns.LoadOrStore(org, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()
	if _, err := s.MigrateLayout(ctx, org); err != ErrBusy {
		t.Fatalf("err = %v", err)
	}
}
