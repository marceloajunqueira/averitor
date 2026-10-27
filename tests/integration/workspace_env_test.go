package integration

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/scheduler"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
)

// fakeDocker simula o ambiente: guarda o que foi iniciado e o que foi escrito por exec.
type fakeDocker struct {
	mu       sync.Mutex
	dir      string
	started  map[string]docker.StartSpec
	running  map[string]bool
	execs    []string
	stops    []string
	attached []string
	workdirs []string
	execErr  error
	startErr error
	gate     chan struct{} // se definido, Start espera ele abrir (imita um início demorado)
	inflight int
	peak     int
}

func (f *fakeDocker) LocalRunDir(id string) string { return filepath.Join(f.dir, "run", id) }
func (f *fakeDocker) HostRunDir(id string) string  { return "/host/run/" + id }
func (f *fakeDocker) Start(_ context.Context, s docker.StartSpec) (*docker.Started, error) {
	f.mu.Lock()
	f.inflight++
	if f.inflight > f.peak {
		f.peak = f.inflight
	}
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inflight--
	if f.startErr != nil {
		return nil, f.startErr
	}
	if len(s.Files) > 0 { // o runtime grava os arquivos em run/{app} (pasta 0700), como o docker.Client
		dir := f.LocalRunDir(s.AppID)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		for _, file := range s.Files {
			if err := os.WriteFile(filepath.Join(dir, file.Name), file.Data, 0o644); err != nil {
				return nil, err
			}
		}
	}
	f.started[s.AppID] = s
	f.running[s.AppID] = true
	return &docker.Started{ContainerID: "ctr-" + s.AppID, Network: docker.NetworkName(s.AppID), Addr: docker.Addr(s.AppID)}, nil
}
func (f *fakeDocker) Stop(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops = append(f.stops, id)
	delete(f.running, id)
	_ = os.RemoveAll(f.LocalRunDir(id))
	return nil
}
func (f *fakeDocker) ExecOutput(_ context.Context, _, _ string, _ []string, stdin []byte) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.execErr != nil {
		return "", f.execErr
	}
	f.execs = append(f.execs, string(stdin))
	return "", nil
}
func (f *fakeDocker) PrepareWorkdir(_ context.Context, id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.workdirs = append(f.workdirs, id+":"+name)
	return nil
}
func (f *fakeDocker) Attach(_ context.Context, id string) error {
	f.attached = append(f.attached, id)
	return nil
}
func (f *fakeDocker) Reconcile(context.Context) ([]docker.Running, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []docker.Running
	for id := range f.running {
		out = append(out, docker.Running{AppID: id, ContainerID: "ctr-" + id, Running: true})
	}
	return out, nil
}

type noopValidator struct{}

func (noopValidator) Validate(context.Context, aikeys.AI, string) error { return nil }

type wsEnv struct {
	ctx   context.Context
	d     *db.DB
	org   string
	now   time.Time
	cmu   sync.Mutex // o relógio de teste é lido também por goroutines dos handlers
	svc   *workspaces.Service
	win   *workspaces.Windows
	lock  *workspaces.Lock
	dock  *fakeDocker
	apps  *apps.Repo
	al    *alerts.Service
	set   *settings.Service
	ai    *aikeys.Service
	aiKey *aikeys.Key
	area  *areas.Area
	app   *apps.App
	ws    *apps.Workspace
	maria *users.User
	joao  *users.User
	admin *users.User
	out   *users.User // fora da área
	disk  *scheduler.DiskDeps
	usage map[string]int64
}

func (e *wsEnv) clock() time.Time {
	e.cmu.Lock()
	defer e.cmu.Unlock()
	return e.now
}

func (e *wsEnv) advance(d time.Duration) {
	e.cmu.Lock()
	e.now = e.now.Add(d)
	e.cmu.Unlock()
}

func newWSEnv(t *testing.T) *wsEnv {
	t.Helper()
	d := dbtest.Open(t)
	sl, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
	e := &wsEnv{ctx: context.Background(), d: d, org: dbtest.SeedOrg(t, d), now: time.Date(2026, 1, 10, 9, 0, 0, 0, time.UTC), usage: map[string]int64{}}
	e.dock = &fakeDocker{dir: t.TempDir(), started: map[string]docker.StartSpec{}, running: map[string]bool{}}

	us, ar, ap, rr := users.New(d), areas.NewRepo(d), apps.NewRepo(d), recipes.NewRepo(d)
	e.apps = ap
	mk := func(email, name, role string) *users.User {
		u, err := us.Create(e.ctx, e.org, email, name, role)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.maria, e.joao, e.admin, e.out = mk("maria@acme.com", "Maria Silva", users.RoleUser), mk("joao@acme.com", "João Souza", users.RoleUser), mk("admin@acme.com", "Admin", users.RoleAdmin), mk("fora@acme.com", "Fora", users.RoleUser)
	e.area, _ = ar.Create(e.ctx, e.org, "Financeiro")
	_ = ar.AddMember(e.ctx, e.area.ID, e.maria.ID)
	_ = ar.AddMember(e.ctx, e.area.ID, e.joao.ID)

	conns := connections.New(d, sl, nil)
	rc, _ := conns.Create(e.ctx, e.org, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "g"})
	pc, _ := conns.Create(e.ctx, e.org, connections.Input{Kind: connections.KindPublisher, Provider: "coolify", Name: "c"})
	rec, ver, err := rr.Create(e.ctx, e.org, "Web", recipes.VersionSpec{
		RepoConnectionID: rc.ID, PublisherConnectionID: pc.ID, AgentsMD: "# regras\nsiga o AGENTS", ApprovalPolicy: recipes.ApprovalSafe,
		Resources: `{"memoryMB":512,"cpus":0.5,"diskMB":100}`, EditorConfig: `{"settings":{"editor.fontSize":16}}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.ai = aikeys.New(d, sl, noopValidator{})
	if e.aiKey, err = e.ai.Create(e.ctx, e.org, aikeys.Input{
		Name: "Principal", AI: aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "m", ContextWindow: 128000}, APIKey: "sk-super-secreta",
	}); err != nil {
		t.Fatal(err)
	}
	e.app = &apps.App{OrgID: e.org, AreaID: e.area.ID, AIKeyID: e.aiKey.ID, RecipeID: rec.ID, RecipeVersionID: ver.ID, Name: "orcamento", RepoRef: `{"sshUrl":"ssh://git@gitea/financeiro/orcamento.git"}`, PublisherRef: "{}"}
	if err := ap.Create(e.ctx, e.app); err != nil {
		t.Fatal(err)
	}
	e.ws = &apps.Workspace{OrgID: e.org, AppID: e.app.ID, DataPath: "/data/workspaces/" + e.app.ID, State: apps.StateStopped}
	if err := ap.CreateWorkspace(e.ctx, e.ws); err != nil {
		t.Fatal(err)
	}

	e.set = settings.New(d)
	keys := &provisioning.Keys{DB: d, Sealer: sl}
	if _, err := keys.Ensure(e.ctx, e.app.ID, provisioning.KeyWrite, "ws"); err != nil {
		t.Fatal(err)
	}

	e.al = alerts.New(d)
	e.lock = &workspaces.Lock{DB: d, Now: e.clock}
	e.win = &workspaces.Windows{DB: d, Apps: ap, Lock: e.lock, Settings: e.set, Now: e.clock}
	e.disk = &scheduler.DiskDeps{DB: d, Apps: ap, Recipes: rr, Alerts: e.al, Measure: func(_ context.Context, id string) (int64, error) { return e.usage[id], nil }}
	e.svc = &workspaces.Service{
		Apps: ap, Areas: ar, Recipes: rr, Settings: e.set, AIKeys: e.ai, Keys: keys, Lock: e.lock, Windows: e.win, Runtime: e.dock,
		Alerts: e.al, Disk: e.disk, Audit: audit.New(d), DB: d, Now: e.clock,
	}
	return e
}

func (e *wsEnv) state(t *testing.T) *apps.Workspace {
	t.Helper()
	ws, err := e.apps.WorkspaceByApp(e.ctx, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func (e *wsEnv) heartbeatAll() {
	// mantém as janelas vivas nos testes de tempo
	_, _ = e.d.Write.Exec(`UPDATE window_sessions SET last_heartbeat_at=?, last_activity_at=? WHERE closed_at IS NULL`, e.clock().Format(time.RFC3339Nano), e.clock().Format(time.RFC3339Nano))
}

func contains(s []string, sub string) bool {
	for _, x := range s {
		if strings.Contains(x, sub) {
			return true
		}
	}
	return false
}

type settingsT = settings.Settings

// settingsUpdateWith parte das configurações atuais e aplica a alteração.
func settingsUpdateWith(cur *settings.Settings, f func(*settingsT)) settings.Settings {
	c := *cur
	f(&c)
	return c
}
