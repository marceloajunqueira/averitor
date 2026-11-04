package pubbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/backups"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/settings"
)

// ---------- Docker falso: volumes em memória, tars de verdade ----------

type fakeDocker struct {
	mu      sync.Mutex
	root    string
	volumes map[string]map[string]string // caminho de montagem -> arquivo -> conteúdo
	size    map[string]int64             // tamanho medido forçado por montagem
	dumps   int
	loads   int
	loaded  []string
	dumpErr map[string]error
	loadErr map[string]error
	gate    chan struct{} // se não nil, DumpMount espera
	started chan struct{}
}

func newFakeDocker(t *testing.T) *fakeDocker {
	return &fakeDocker{root: t.TempDir(), volumes: map[string]map[string]string{}, size: map[string]int64{}, dumpErr: map[string]error{}, loadErr: map[string]error{}}
}

func (d *fakeDocker) PublishedTmp(runID string) (string, string, error) {
	p := filepath.Join(d.root, "tmp", runID)
	return p, p, os.MkdirAll(p, 0o700)
}
func (d *fakeDocker) RemovePublishedTmp(runID string) error {
	return os.RemoveAll(filepath.Join(d.root, "tmp", runID))
}
func (d *fakeDocker) LocalPublishedBackupDir(appID string) string {
	return filepath.Join(d.root, "backups", "apps", appID)
}

func (d *fakeDocker) MeasureMount(_ context.Context, _ string, _ int, m providers.Mount) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if n, ok := d.size[m.Destination]; ok {
		return n, nil
	}
	var n int64
	for _, c := range d.volumes[m.Destination] {
		n += int64(len(c))
	}
	return n, nil
}

func (d *fakeDocker) DumpMount(_ context.Context, runID string, idx int, m providers.Mount) error {
	d.mu.Lock()
	err := d.dumpErr[m.Destination]
	gate, started := d.gate, d.started
	d.mu.Unlock()
	if err != nil {
		return err
	}
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dumps++
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	files := d.volumes[m.Destination]
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		_ = tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(files[n])), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(files[n]))
	}
	_ = tw.Close()
	local, _, _ := d.PublishedTmp(runID)
	return os.WriteFile(filepath.Join(local, fmt.Sprintf("%d.tar", idx)), buf.Bytes(), 0o600)
}

func (d *fakeDocker) LoadMount(_ context.Context, runID string, idx int, m providers.Mount) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.loadErr[m.Destination]; err != nil {
		return err // falha antes de tocar no volume: o conteúdo atual continua
	}
	local, _, _ := d.PublishedTmp(runID)
	b, err := os.ReadFile(filepath.Join(local, fmt.Sprintf("%d.tar", idx)))
	if err != nil {
		return err
	}
	files := map[string]string{}
	tr := tar.NewReader(bytes.NewReader(b))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		c, _ := io.ReadAll(tr)
		files[h.Name] = string(c)
	}
	d.volumes[m.Destination] = files
	d.loads++
	d.loaded = append(d.loaded, m.Destination)
	return nil
}

func (d *fakeDocker) vol(dest string) map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[string]string{}
	for k, v := range d.volumes[dest] {
		out[k] = v
	}
	return out
}

// ---------- destino de publicação falso ----------

type fakePublisher struct {
	providers.Publisher // o que o teste não usa panica
	mu                  sync.Mutex
	env                 []providers.EnvVar
	mounts              []providers.Mount
	notLocal            bool
	noEnvs              bool
	calls               []string
	listErr             error
	syncErr             error
}

func (p *fakePublisher) Capabilities() providers.PublisherCapabilities {
	return providers.PublisherCapabilities{Envs: !p.noEnvs, Restart: true, Stop: true}
}
func (p *fakePublisher) ListEnv(context.Context, providers.RemoteApp) ([]providers.EnvVar, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listErr != nil {
		return nil, p.listErr
	}
	p.calls = append(p.calls, "ListEnv")
	return append([]providers.EnvVar(nil), p.env...), nil
}
func (p *fakePublisher) SyncEnv(_ context.Context, _ providers.RemoteApp, set []providers.EnvVar, remove []string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.syncErr != nil {
		return p.syncErr
	}
	p.calls = append(p.calls, "SyncEnv")
	byName := map[string]providers.EnvVar{}
	for _, e := range p.env {
		byName[e.Name] = e
	}
	for _, e := range set {
		byName[e.Name] = e
	}
	for _, n := range remove {
		delete(byName, n)
	}
	p.env = p.env[:0]
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		p.env = append(p.env, byName[n])
	}
	return nil
}
func (p *fakePublisher) Stop(context.Context, providers.RemoteApp) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, "Stop")
	return nil
}
func (p *fakePublisher) Start(context.Context, providers.RemoteApp) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, "Start")
	return nil
}
func (p *fakePublisher) Restart(context.Context, providers.RemoteApp) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, "Restart")
	return nil
}
func (p *fakePublisher) Mounts(context.Context, providers.RemoteApp) ([]providers.Mount, error) {
	if p.notLocal {
		return nil, providers.ErrNotLocal
	}
	return p.mounts, nil
}
func (p *fakePublisher) called() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

// ---------- alvo falso ----------

type fakeTargets struct {
	pub       providers.Publisher
	unmanaged bool
}

func (f *fakeTargets) Resolve(ctx context.Context, orgID, appID string) (*publications.Target, error) {
	if f.unmanaged {
		return nil, publications.ErrNoPublication
	}
	return &publications.Target{App: &apps.App{ID: appID, OrgID: orgID}, Publisher: f.pub, Remote: providers.RemoteApp{UUID: "uuid-" + appID, Name: "x"}}, nil
}

// ---------- destino externo em memória que sabe se separar em pastas ----------

type tree struct {
	mu     *sync.Mutex
	files  map[string][]byte
	prefix string
	putErr error
	puts   *int
}

func newTree() *tree { return &tree{mu: &sync.Mutex{}, files: map[string][]byte{}, puts: new(int)} }

func (s *tree) Test(context.Context) error { return nil }
func (s *tree) Scope(key, _ string) offsite.Store {
	c := *s
	c.prefix = s.prefix + key + "/"
	return &c
}
func (s *tree) Put(_ context.Context, app, name string, _ int64, r io.Reader) error {
	b, err := io.ReadAll(r)
	if s.putErr != nil {
		return s.putErr
	}
	s.mu.Lock()
	s.files[s.prefix+app+"/"+name] = b
	*s.puts++
	s.mu.Unlock()
	return err
}
func (s *tree) List(_ context.Context, app string) ([]offsite.Object, error) {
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
func (s *tree) Open(_ context.Context, app, name string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.files[s.prefix+app+"/"+name]
	if !ok {
		return nil, offsite.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(v)), nil
}
func (s *tree) Delete(_ context.Context, app, name string) error {
	s.mu.Lock()
	delete(s.files, s.prefix+app+"/"+name)
	s.mu.Unlock()
	return nil
}
func (s *tree) names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.files {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

type treeRemotes struct{ root *tree }

func (r treeRemotes) Store(context.Context, string, string) (offsite.Store, error) {
	return r.root, nil
}
func (treeRemotes) Name(context.Context, string, string) string { return "S3 da empresa" }

// ---------- ambiente de teste completo ----------

type env struct {
	t       *testing.T
	d       *db.DB
	org     string
	app     dbtest.SeededApp
	set     *settings.Service
	docker  *fakeDocker
	pub     *fakePublisher
	targets *fakeTargets
	remote  *tree
	svc     *Service
	log     *bytes.Buffer
	now     time.Time
}

var envKey = bytes.Repeat([]byte{9}, 32)

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	seed := dbtest.SeedApp(t, d, org, "meu-app")
	if _, err := d.Write.Exec(`UPDATE apps SET publisher_ref = ? WHERE id = ?`, `{"appUuid":"uuid-`+seed.App+`","appName":"x"}`, seed.App); err != nil {
		t.Fatal(err)
	}
	set := settings.New(d)
	e := &env{t: t, d: d, org: org, app: seed, set: set, docker: newFakeDocker(t), remote: newTree(), log: &bytes.Buffer{}, now: time.Date(2026, 11, 4, 3, 0, 0, 0, time.UTC)}
	e.pub = &fakePublisher{
		env: []providers.EnvVar{
			{Name: "DATABASE_URL", Value: "postgres://u:SENHA-SECRETA-123@h/db", IsSecret: true},
			{Name: "MULTI", Value: "a\nb\n"},
			{Name: "VAZIA", Value: ""},
		},
		mounts: []providers.Mount{
			{Type: providers.MountVolume, Name: "vol_data", Destination: "/app/data"},
			{Type: providers.MountVolume, Name: "vol_up", Destination: "/app/uploads"},
		},
	}
	e.docker.volumes["/app/data"] = map[string]string{"app.db": "SQLITE-CONTEUDO", "nested/a.txt": "A"}
	e.docker.volumes["/app/uploads"] = map[string]string{"foto.png": "PNG\x00\x01"}
	e.targets = &fakeTargets{pub: e.pub}
	repo := &Repo{DB: d}
	bsvc := &backups.Service{Settings: set, Remotes: treeRemotes{e.remote}}
	e.svc = &Service{
		Repo: repo, Apps: apps.NewRepo(d), Targets: e.targets, Docker: e.docker, Dest: bsvc, Settings: set,
		Limiter: &Limiter{Repo: repo, Source: StandaloneLimits{Settings: set}}, Alerts: alerts.New(d), Audit: audit.New(d),
		Key: func(string) []byte { return envKey },
		Log: slog.New(slog.NewTextHandler(e.log, &slog.HandlerOptions{Level: slog.LevelDebug})), Ctx: context.Background(),
		Now: func() time.Time { return e.now }, FreeSpace: func(string) (uint64, error) { return 100 << 30, nil },
	}
	return e
}

// useExternal configura o destino externo (S3 falso): both = também no servidor.
func (e *env) useExternal(storage string) {
	e.t.Helper()
	in := settings.Defaults()
	in.BackupStorage, in.BackupConnectionID = storage, "conn1"
	if _, err := e.set.Save(context.Background(), e.org, in); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) localNames() []string {
	infos, err := e.svc.listLocal(e.app.App)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, i := range infos {
		out = append(out, i.Name)
	}
	sort.Strings(out)
	return out
}

func (e *env) openLocal(name string) *Reader {
	e.t.Helper()
	f, err := os.Open(filepath.Join(e.docker.LocalPublishedBackupDir(e.app.App), name))
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { f.Close() })
	a, err := OpenArchive(f, envKey)
	if err != nil {
		e.t.Fatal(err)
	}
	return a
}

func (e *env) alertKinds() []string {
	l, err := e.svc.Alerts.List(context.Background(), e.org, false, 50)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range l {
		out = append(out, a.Kind)
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

var _ = errors.New

// backupsWithBrokenRemote devolve um serviço de destinos cuja integração externa não monta.
func backupsWithBrokenRemote(e *env) Destinations {
	return &backups.Service{Settings: e.set, Remotes: brokenRemotes{}}
}

type brokenRemotes struct{}

func (brokenRemotes) Store(context.Context, string, string) (offsite.Store, error) {
	return nil, errors.New("credenciais inválidas")
}
func (brokenRemotes) Name(context.Context, string, string) string { return "S3 quebrado" }
