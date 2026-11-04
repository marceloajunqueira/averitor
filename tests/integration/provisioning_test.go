package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/averitor/averitor/internal/config"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/recipes"
	defaultrecipe "github.com/averitor/averitor/internal/recipes/default"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/users"
)

// fakeRepo é um RepoProvider em memória que conta o que foi criado e permite injetar falhas.
type fakeRepo struct {
	mu       sync.Mutex
	creates  map[string]int
	calls    map[string]int
	fail     map[string]error // método -> erro devolvido uma vez
	keys     map[string]providers.DeployKey
	hooks    map[string]providers.Webhook
	files    []providers.File
	members  []providers.Member
	repos    map[string]bool
	deleted  []string
	snapshot map[string]string
	contents map[string]string // caminho -> conteúdo, para ReadFile
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{creates: map[string]int{}, calls: map[string]int{}, fail: map[string]error{}, keys: map[string]providers.DeployKey{}, hooks: map[string]providers.Webhook{}, repos: map[string]bool{}}
}

func (f *fakeRepo) enter(m string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[m]++
	if err := f.fail[m]; err != nil {
		delete(f.fail, m)
		return err
	}
	return nil
}

func (f *fakeRepo) Name() string { return "gitea" }
func (f *fakeRepo) Capabilities() providers.RepoCapabilities {
	return providers.RepoCapabilities{MirrorsAreas: true, WebhookAuthHeader: true}
}
func (f *fakeRepo) Test(context.Context) error { return f.enter("Test") }
func (f *fakeRepo) ReadFile(_ context.Context, _ providers.RemoteRepo, _, path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c, ok := f.contents[path]; ok {
		return []byte(c), nil
	}
	return nil, &providers.Error{Code: providers.CodeNotFound, Provider: "fake", Op: "read_file"}
}
func (f *fakeRepo) FetchSnapshot(_ context.Context, _ providers.RemoteRepo, _, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	f.mu.Lock()
	files := f.snapshot
	f.mu.Unlock()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dst, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
func (f *fakeRepo) DeleteRepo(_ context.Context, r providers.RemoteRepo) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, r.Owner+"/"+r.Name)
	delete(f.repos, r.Owner+"/"+r.Name)
	return nil
}
func (f *fakeRepo) TransferRepo(_ context.Context, r providers.RemoteRepo, to providers.RemoteArea) (providers.RemoteRepo, error) {
	if err := f.enter("TransferRepo"); err != nil {
		return r, err
	}
	delete(f.repos, r.Owner+"/"+r.Name)
	f.repos[to.Org+"/"+r.Name] = true
	f.creates["transfer"]++
	r.Owner = to.Org
	r.SSHURL = "ssh://git@gitea/" + to.Org + "/" + r.Name + ".git"
	return r, nil
}
func (f *fakeRepo) EnsureArea(_ context.Context, a providers.AreaRef) (providers.RemoteArea, error) {
	if err := f.enter("EnsureArea"); err != nil {
		return providers.RemoteArea{}, err
	}
	return providers.RemoteArea{Org: a.Slug, TeamID: "7"}, nil
}
func (f *fakeRepo) SyncMembers(_ context.Context, _ providers.RemoteArea, m []providers.Member) error {
	if err := f.enter("SyncMembers"); err != nil {
		return err
	}
	f.members = m
	return nil
}
func (f *fakeRepo) EnsureRepo(_ context.Context, s providers.RepoSpec) (providers.RemoteRepo, error) {
	if err := f.enter("EnsureRepo"); err != nil {
		return providers.RemoteRepo{}, err
	}
	k := s.Area.Org + "/" + s.Name
	if !f.repos[k] {
		f.repos[k] = true
		f.creates["repo"]++
	}
	return providers.RemoteRepo{Owner: s.Area.Org, Name: s.Name, SSHURL: "ssh://git@gitea/" + k + ".git", WebURL: "https://gitea/" + k, DefaultBranch: "main"}, nil
}
func (f *fakeRepo) SeedFiles(_ context.Context, _ providers.RemoteRepo, files []providers.File) error {
	if err := f.enter("SeedFiles"); err != nil {
		return err
	}
	if f.files == nil {
		f.files = files
		f.creates["seed"]++
	}
	return nil
}
func (f *fakeRepo) EnsureDeployKey(_ context.Context, _ providers.RemoteRepo, k providers.DeployKey) error {
	if err := f.enter("EnsureDeployKey"); err != nil {
		return err
	}
	if _, ok := f.keys[k.Title]; !ok {
		f.creates["key"]++
	}
	f.keys[k.Title] = k
	return nil
}
func (f *fakeRepo) EnsureWebhook(_ context.Context, _ providers.RemoteRepo, h providers.Webhook) error {
	if err := f.enter("EnsureWebhook"); err != nil {
		return err
	}
	if _, ok := f.hooks[h.URL]; !ok {
		f.creates["hook"]++
	}
	f.hooks[h.URL] = h
	return nil
}

type fakePub struct {
	mu       sync.Mutex
	creates  map[string]int
	fail     map[string]error
	status   providers.DeployStatus
	apps     map[string]providers.RemoteApp
	domain   string
	keyPEM   string
	deleted  []string
	lastSpec providers.PublishSpec
	deploys  atomic.Int32

	// gestão da publicação (spec 002)
	envs        map[string]providers.EnvVar
	deployments []providers.Deployment
	logs        map[string]string // ref -> texto completo do log
	appLog      string
	restarts    atomic.Int32
	pinned      string
	noCaps      bool
	// parar e religar o app (suspensão e retomada do tenant)
	stopCap       bool
	stops, starts atomic.Int32
}

func newFakePub() *fakePub {
	return &fakePub{creates: map[string]int{}, fail: map[string]error{}, apps: map[string]providers.RemoteApp{}, status: providers.DeployStatus{State: "success"}}
}

func (f *fakePub) enter(m string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.fail[m]; err != nil {
		delete(f.fail, m)
		return err
	}
	return nil
}
func (f *fakePub) Test(context.Context) error { return f.enter("Test") }
func (f *fakePub) EnsureProject(_ context.Context, a providers.AreaRef) (providers.RemoteProject, error) {
	if err := f.enter("EnsureProject"); err != nil {
		return providers.RemoteProject{}, err
	}
	return providers.RemoteProject{UUID: "proj-" + a.Slug}, nil
}
func (f *fakePub) EnsureApp(_ context.Context, s providers.PublishSpec) (providers.RemoteApp, error) {
	if err := f.enter("EnsureApp"); err != nil {
		return providers.RemoteApp{}, err
	}
	if a, ok := f.apps[s.Name]; ok {
		return a, nil
	}
	f.creates["app"]++
	f.keyPEM = s.ReadKeyPEM
	f.lastSpec = s
	a := providers.RemoteApp{UUID: "uuid-" + s.Name, Name: s.Name}
	f.apps[s.Name] = a
	return a, nil
}
func (f *fakePub) SetDomain(_ context.Context, _ providers.RemoteApp, host string) error {
	if err := f.enter("SetDomain"); err != nil {
		return err
	}
	f.domain = host
	return nil
}
func (f *fakePub) DeployHookURL(_ context.Context, a providers.RemoteApp) (string, providers.HeaderAuth, error) {
	return "https://coolify/deploy?uuid=" + a.UUID, providers.HeaderAuth{Name: "Authorization", Value: "Bearer tok"}, nil
}
func (f *fakePub) Deploy(context.Context, providers.RemoteApp) error {
	f.deploys.Add(1)
	return nil
}
func (f *fakePub) LatestDeployment(context.Context, providers.RemoteApp) (providers.DeployStatus, error) {
	if err := f.enter("LatestDeployment"); err != nil {
		return providers.DeployStatus{}, err
	}
	return f.status, nil
}
func (f *fakePub) DeleteApp(_ context.Context, a providers.RemoteApp) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, a.Name)
	delete(f.apps, a.Name)
	return nil
}

func (f *fakePub) Capabilities() providers.PublisherCapabilities {
	if f.noCaps {
		return providers.PublisherCapabilities{}
	}
	return providers.PublisherCapabilities{Envs: true, Restart: true, AppLogs: true, PinnedCommit: true, DeploymentLog: true, Stop: f.stopCap}
}
func (f *fakePub) ListEnv(context.Context, providers.RemoteApp) ([]providers.EnvVar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]providers.EnvVar, 0, len(f.envs))
	for _, e := range f.envs {
		out = append(out, e)
	}
	return out, nil
}
func (f *fakePub) SyncEnv(_ context.Context, _ providers.RemoteApp, set []providers.EnvVar, remove []string) error {
	if err := f.enter("SyncEnv"); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.envs == nil {
		f.envs = map[string]providers.EnvVar{}
	}
	for _, e := range set {
		f.envs[e.Name] = e
	}
	for _, n := range remove {
		delete(f.envs, n)
	}
	return nil
}
func (f *fakePub) Restart(context.Context, providers.RemoteApp) error {
	f.restarts.Add(1)
	return f.enter("Restart")
}
func (f *fakePub) Stop(context.Context, providers.RemoteApp) error {
	f.stops.Add(1)
	return nil
}
func (f *fakePub) Start(context.Context, providers.RemoteApp) error {
	f.starts.Add(1)
	return nil
}
func (f *fakePub) ListDeployments(context.Context, providers.RemoteApp, int) ([]providers.Deployment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]providers.Deployment(nil), f.deployments...), nil
}
func (f *fakePub) DeploymentLog(_ context.Context, _ providers.RemoteApp, ref string, offset int) (string, int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	text, ok := f.logs[ref]
	if !ok {
		return "", 0, false, &providers.Error{Code: providers.CodeNotFound, Provider: "fake", Op: "deployment_log"}
	}
	if offset < 0 || offset > len(text) {
		offset = len(text)
	}
	done := true
	for _, d := range f.deployments {
		if d.Ref == ref && (d.State == "queued" || d.State == "running") {
			done = false
		}
	}
	return text[offset:], len(text), done, nil
}
func (f *fakePub) AppLog(context.Context, providers.RemoteApp, int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.appLog, nil
}
func (f *fakePub) PinCommit(_ context.Context, _ providers.RemoteApp, sha string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pinned = sha
	return nil
}

type fakeProviders struct {
	repo *fakeRepo
	pub  *fakePub
}

func (f fakeProviders) Repo(context.Context, string, string) (providers.RepoProvider, error) {
	return f.repo, nil
}
func (f fakeProviders) Publisher(context.Context, string, string) (providers.Publisher, error) {
	return f.pub, nil
}

type fakeRuntime struct {
	dirs     []string
	images   []string
	err      error
	imageErr error
	hang     bool // CheckImage só volta quando o contexto termina (imita um download travado)
}

// dockerDown imita docker.UnavailableError sem importar o pacote do Docker.
type dockerDown struct{}

func (dockerDown) Error() string           { return "Docker inalcançável" }
func (dockerDown) DockerUnavailable() bool { return true }

func (f *fakeRuntime) EnsureDataDir(_ context.Context, id string) error {
	f.dirs = append(f.dirs, id)
	return f.err
}
func (f *fakeRuntime) CheckImage(ctx context.Context, ref string) error {
	f.images = append(f.images, ref)
	if f.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	return f.imageErr
}

type provEnv struct {
	ctx     context.Context
	org     string
	engine  *provisioning.Engine
	svc     *apps.Service
	repo    *fakeRepo
	pub     *fakePub
	rt      *fakeRuntime
	alerts  *alerts.Service
	appsR   *apps.Repo
	area    *areas.Area
	recipe  *recipes.Recipe
	keys    *provisioning.Keys
	key     []byte
	conns   *connections.Service
	pubConn string
	d       *db.DB
	sealer  secrets.Sealer
	deps    *provisioning.StepDeps
}

func newProvEnv(t *testing.T) *provEnv {
	t.Helper()
	d := dbtest.Open(t)
	sl, _ := secrets.New(bytes.Repeat([]byte{2}, 32))
	e := &provEnv{ctx: context.Background(), org: dbtest.SeedOrg(t, d), repo: newFakeRepo(), pub: newFakePub(), rt: &fakeRuntime{}, key: bytes.Repeat([]byte{2}, 32)}
	conns := connections.New(d, sl, nil)
	rc, _ := conns.Create(e.ctx, e.org, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "g"})
	pc, err := conns.Create(e.ctx, e.org, connections.Input{
		Kind: connections.KindPublisher, Provider: "coolify", Name: "c", Config: json.RawMessage(`{"domainSuffix":"Apps.Acme.com"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	e.conns, e.pubConn = conns, pc.ID
	e.d, e.sealer = d, sl
	ar, rr, ap := areas.NewRepo(d), recipes.NewRepo(d), apps.NewRepo(d)
	us := users.New(d)
	set := settings.New(d)
	e.area, _ = ar.Create(e.ctx, e.org, "Financeiro")
	maria, _ := us.Create(e.ctx, e.org, "maria@acme.com", "Maria", users.RoleUser)
	_ = ar.AddMember(e.ctx, e.area.ID, maria.ID)
	spec, _ := defaultrecipe.Spec(rc.ID, pc.ID)
	e.recipe, _, _ = rr.Create(e.ctx, e.org, "Padrão", spec)
	_ = rr.SetAreas(e.ctx, e.recipe.ID, []string{e.area.ID})

	e.alerts = alerts.New(d)
	e.keys = &provisioning.Keys{DB: d, Sealer: sl}
	deps := &provisioning.StepDeps{
		Providers: fakeProviders{e.repo, e.pub}, Conns: conns, Runtime: e.rt, Keys: e.keys, Apps: ap, Areas: ar, Users: us,
		PublicURL: "https://averitor.acme.com", MasterKey: e.key, Poll: time.Millisecond, DeployTimeout: 50 * time.Millisecond,
	}
	e.deps = deps
	e.engine = &provisioning.Engine{
		DB: d, Apps: ap, Areas: ar, Recipes: rr, Settings: set, Alerts: e.alerts,
		Pipeline: map[string][]provisioning.Step{provisioning.KindCreate: deps.CreatePipeline()},
	}
	e.appsR = ap
	e.svc = &apps.Service{Repo: ap, Areas: ar, Recipes: rr, Starter: e.engine, Audit: audit.New(d)}
	return e
}

func (e *provEnv) create(t *testing.T, name string) (*apps.Created, error) {
	t.Helper()
	return e.svc.Create(e.ctx, e.org, "", apps.CreateInput{Name: name, AreaID: e.area.ID, RecipeID: e.recipe.ID})
}

func stepStates(v *provisioning.RunView) map[string]string {
	m := map[string]string{}
	for _, s := range v.Steps {
		m[s.Name] = s.State
	}
	return m
}

func TestProvisioningCompletesAllStepsInOrder(t *testing.T) {
	e := newProvEnv(t)
	res, err := e.create(t, "orcamento")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	run, err := e.engine.Get(e.ctx, e.org, res.RunID)
	if err != nil || run.State != provisioning.StateDone || len(run.Steps) != 8 {
		t.Fatalf("run = %+v %v", run, err)
	}
	want := []string{"validar", "repositorio", "acesso", "chave_implantacao", "ambiente", "publicacao", "webhooks", "primeira_publicacao"}
	for i, s := range run.Steps {
		if s.Name != want[i] || s.State != provisioning.StateDone || s.Attempts != 1 {
			t.Errorf("etapa %d = %+v", i, s)
		}
	}

	app, _ := e.appsR.Get(e.ctx, e.org, res.App.ID)
	if app.PublicURL != "https://orcamento.apps.acme.com" || e.pub.domain != "orcamento.apps.acme.com" {
		t.Fatalf("domínio = %q / %q", app.PublicURL, e.pub.domain)
	}
	if !strings.Contains(app.RepoRef, "financeiro") || !strings.Contains(app.PublisherRef, "uuid-financeiro-orcamento") {
		t.Fatalf("refs = %s | %s", app.RepoRef, app.PublisherRef)
	}
	if app.LastPublicationStatus != "success" {
		t.Fatalf("status da publicação = %q", app.LastPublicationStatus)
	}
	ws, _ := e.appsR.WorkspaceByApp(e.ctx, app.ID)
	if ws.State != apps.StateStopped {
		t.Fatalf("o ambiente deve ficar em pausa: %s", ws.State)
	}
	if len(e.rt.dirs) != 1 || e.rt.dirs[0] != app.ID || e.rt.images[0] != config.DefaultWorkspaceImage {
		t.Fatalf("runtime: %v %v", e.rt.dirs, e.rt.images)
	}
	// arquivos iniciais nunca incluem AGENTS.md
	for _, f := range e.repo.files {
		if strings.EqualFold(f.Path, "AGENTS.md") {
			t.Fatal("AGENTS.md não pode ser semeado")
		}
	}
	if len(e.repo.files) != 4 || len(e.repo.members) != 1 || e.repo.members[0].Email != "maria@acme.com" {
		t.Fatalf("arquivos=%d membros=%v", len(e.repo.files), e.repo.members)
	}
	// chaves: leitura para o destino, escrita para o ambiente; a privada de leitura foi entregue ao destino
	if !e.repo.keys["averitor-publicacao"].ReadOnly || e.repo.keys["averitor-ambiente"].ReadOnly {
		t.Fatalf("chaves: %+v", e.repo.keys)
	}
	if !strings.Contains(e.pub.keyPEM, "PRIVATE KEY") {
		t.Fatal("o destino deve receber a chave privada de leitura")
	}
	if _, err := e.keys.Get(e.ctx, app.ID, provisioning.KeyWrite); err != nil {
		t.Fatalf("chave de escrita não foi guardada: %v", err)
	}
	// dois webhooks: deploy (Coolify) e varredura (Averitor) com segredo derivado
	scan := "https://averitor.acme.com/hooks/repo/gitea/" + app.ID
	if h, ok := e.repo.hooks[scan]; !ok || h.Secret != provisioning.HookSecret(e.key, app.ID) {
		t.Fatalf("webhook de varredura: %+v", e.repo.hooks)
	}
	if h := e.repo.hooks["https://coolify/deploy?uuid=uuid-financeiro-orcamento"]; h.AuthHeader != "Bearer tok" {
		t.Fatalf("webhook de deploy: %+v", e.repo.hooks)
	}
	// nada de segredos nas saídas gravadas
	for _, s := range run.Steps {
		if strings.Contains(s.Detail, "PRIVATE") {
			t.Fatal("segredo na saída da etapa")
		}
	}
}

func TestProvisioningResumesFromFailedStepWithoutDuplicating(t *testing.T) {
	e := newProvEnv(t)
	res, _ := e.create(t, "orcamento")
	e.repo.fail["EnsureDeployKey"] = &providers.Error{Code: providers.CodeUnreachable, Provider: "gitea", Op: "ensure_deploy_key"}

	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	run, _ := e.engine.Get(e.ctx, e.org, res.RunID)
	st := stepStates(run)
	if run.State != provisioning.StateFailed || st["chave_implantacao"] != "failed" || st["repositorio"] != "done" || st["acesso"] != "done" || st["ambiente"] != "pending" {
		t.Fatalf("estado após falha: %s %v", run.State, st)
	}
	var failed provisioning.StepView
	for _, s := range run.Steps {
		if s.Name == "chave_implantacao" {
			failed = s
		}
	}
	if failed.ErrorCode != "provider.unreachable" || failed.Params["step"] != "chave_implantacao" {
		t.Fatalf("erro da etapa = %+v", failed)
	}
	if n, _ := e.alerts.UnreadCount(e.ctx, e.org); n != 1 {
		t.Fatalf("falha de provedor deve gerar alerta, contador = %d", n)
	}

	if _, err := e.engine.Retry(e.ctx, e.org, res.App.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	run, _ = e.engine.Get(e.ctx, e.org, res.RunID)
	if run.State != provisioning.StateDone {
		t.Fatalf("depois de retomar: %s %v", run.State, stepStates(run))
	}
	attempts := map[string]int{}
	for _, s := range run.Steps {
		attempts[s.Name] = s.Attempts
	}
	if attempts["repositorio"] != 1 || attempts["chave_implantacao"] != 2 || attempts["validar"] != 1 {
		t.Fatalf("etapas concluídas não devem rodar de novo: %v", attempts)
	}
	if e.repo.creates["repo"] != 1 || e.repo.creates["seed"] != 1 || e.repo.creates["key"] != 2 || e.pub.creates["app"] != 1 {
		t.Fatalf("duplicou: repo=%v pub=%v", e.repo.creates, e.pub.creates)
	}
}

func TestEachStepIsIdempotentWhenRunTwice(t *testing.T) {
	e := newProvEnv(t)
	res, _ := e.create(t, "orcamento")
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	// força a reexecução de todas as etapas: as chamadas repetidas aos provedores não podem duplicar nada
	if _, err := e.engine.DB.Write.Exec(`UPDATE provisioning_steps SET state='pending' WHERE run_id=?`, res.RunID); err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	if e.repo.creates["repo"] != 1 || e.repo.creates["key"] != 2 || e.repo.creates["hook"] != 2 || e.pub.creates["app"] != 1 || e.repo.creates["seed"] != 1 {
		t.Fatalf("duplicou: repo=%v pub=%v", e.repo.creates, e.pub.creates)
	}
}

func TestProvisioningFailsFastOnMissingDomainSuffix(t *testing.T) {
	e := newProvEnv(t)
	if _, err := e.conns.Update(e.ctx, e.org, e.pubConn, connections.Input{Config: json.RawMessage(`{"domainSuffix":""}`)}); err != nil {
		t.Fatal(err)
	}
	res, _ := e.create(t, "orcamento")
	_ = e.engine.Process(e.ctx, res.RunID)
	run, _ := e.engine.Get(e.ctx, e.org, res.RunID)
	if run.State != provisioning.StateFailed || stepStates(run)["validar"] != "failed" || e.repo.creates["repo"] != 0 {
		t.Fatalf("deve falhar na validação, sem criar nada: %s %v %v", run.State, stepStates(run), e.repo.creates)
	}
	if run.Steps[0].ErrorCode != "provisioning.step_failed" || run.Steps[0].Params["reason"] != "domain_suffix_missing" {
		t.Fatalf("erro = %+v", run.Steps[0])
	}
}

func mustSealer(t *testing.T) secrets.Sealer {
	t.Helper()
	s, _ := secrets.New(bytes.Repeat([]byte{2}, 32))
	return s
}

func TestFirstPublicationFailureAndTimeout(t *testing.T) {
	e := newProvEnv(t)
	res, _ := e.create(t, "a-app")
	e.pub.status = providers.DeployStatus{State: "failed", Message: "build quebrou"}
	_ = e.engine.Process(e.ctx, res.RunID)
	run, _ := e.engine.Get(e.ctx, e.org, res.RunID)
	last := run.Steps[len(run.Steps)-1]
	if run.State != provisioning.StateFailed || last.Name != "primeira_publicacao" || last.State != "failed" || last.Params["reason"] != "publication_failed" {
		t.Fatalf("publicação falha: %+v", last)
	}
	if app, _ := e.appsR.Get(e.ctx, e.org, res.App.ID); app.LastPublicationStatus != "failed" {
		t.Fatalf("status = %q", app.LastPublicationStatus)
	}

	// tentar de novo depois que o destino se recuperou conclui sem refazer o resto
	e.pub.status = providers.DeployStatus{State: "success"}
	_, _ = e.engine.Retry(e.ctx, e.org, res.App.ID)
	_ = e.engine.Process(e.ctx, res.RunID)
	if run, _ = e.engine.Get(e.ctx, e.org, res.RunID); run.State != provisioning.StateDone {
		t.Fatalf("retomada: %s", run.State)
	}

	res2, _ := e.create(t, "b-app")
	e.pub.status = providers.DeployStatus{State: "running"}
	_ = e.engine.Process(e.ctx, res2.RunID)
	run2, _ := e.engine.Get(e.ctx, e.org, res2.RunID)
	if l := run2.Steps[len(run2.Steps)-1]; l.State != "failed" || l.Params["reason"] != "publication_timeout" {
		t.Fatalf("timeout: %+v", l)
	}
}

func TestRuntimeFailureIsReportedAndRetryable(t *testing.T) {
	e := newProvEnv(t)
	e.rt.err = errors.New("docker fora do ar")
	res, _ := e.create(t, "orcamento")
	_ = e.engine.Process(e.ctx, res.RunID)
	run, _ := e.engine.Get(e.ctx, e.org, res.RunID)
	if st := stepStates(run); st["ambiente"] != "failed" || st["publicacao"] != "pending" {
		t.Fatalf("estados: %v", st)
	}
	e.rt.err = nil
	_, _ = e.engine.Retry(e.ctx, e.org, res.App.ID)
	_ = e.engine.Process(e.ctx, res.RunID)
	if run, _ = e.engine.Get(e.ctx, e.org, res.RunID); run.State != provisioning.StateDone {
		t.Fatalf("retomada: %s", run.State)
	}
}

func TestRetryWithoutFailureIsNoop(t *testing.T) {
	e := newProvEnv(t)
	res, _ := e.create(t, "orcamento")
	_ = e.engine.Process(e.ctx, res.RunID)
	id, err := e.engine.Retry(e.ctx, e.org, res.App.ID)
	if err != nil || id != res.RunID {
		t.Fatalf("Retry = %q %v", id, err)
	}
	if _, err := e.engine.Retry(e.ctx, e.org, "nao-existe"); !errors.Is(err, provisioning.ErrRunNotFound) {
		t.Fatalf("app sem execução: %v", err)
	}
}

func TestEnvironmentStepSaysWhenDockerIsUnreachableInsteadOfBlamingTheImage(t *testing.T) {
	e := newProvEnv(t)
	e.rt.imageErr = dockerDown{}
	res, _ := e.create(t, "orcamento")
	_ = e.engine.Process(e.ctx, res.RunID)
	run, _ := e.engine.Get(e.ctx, e.org, res.RunID)
	var failed provisioning.StepView
	for _, s := range run.Steps {
		if s.State == provisioning.StateFailed {
			failed = s
		}
	}
	if failed.Name != "ambiente" || failed.Params["reason"] != "docker_unavailable" {
		t.Fatalf("etapa = %+v", failed)
	}
	e.rt.imageErr = errors.New("imagem inexistente")
	if _, err := e.engine.Retry(e.ctx, e.org, res.App.ID); err != nil {
		t.Fatal(err)
	}
	_ = e.engine.Process(e.ctx, res.RunID)
	run, _ = e.engine.Get(e.ctx, e.org, res.RunID)
	for _, s := range run.Steps {
		if s.State == provisioning.StateFailed && s.Params["reason"] != "image_unavailable" {
			t.Fatalf("outra causa deve continuar como imagem: %+v", s)
		}
	}
}

func TestAStuckStepIsInterruptedAndCanBeRetried(t *testing.T) {
	e := newProvEnv(t)
	e.engine.StepTimeout = 50 * time.Millisecond
	e.rt.hang = true
	res, _ := e.create(t, "orcamento")
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	run, _ := e.engine.Get(e.ctx, e.org, res.RunID)
	var failed provisioning.StepView
	for _, s := range run.Steps {
		if s.State == provisioning.StateFailed {
			failed = s
		}
	}
	if run.State != provisioning.StateFailed || failed.Name != "ambiente" || failed.Params["reason"] != "step_timeout" {
		t.Fatalf("execução %s, etapa %+v", run.State, failed)
	}
	e.rt.hang = false
	_, _ = e.engine.Retry(e.ctx, e.org, res.App.ID)
	_ = e.engine.Process(e.ctx, res.RunID)
	if run, _ = e.engine.Get(e.ctx, e.org, res.RunID); run.State != provisioning.StateDone {
		t.Fatalf("retomada: %s", run.State)
	}
}

func TestTheDetailedLogShowsEveryStepAndTheFullFailure(t *testing.T) {
	e := newProvEnv(t)
	e.pub.fail["EnsureProject"] = errors.New("coolify ensure_project: provider.conflict: resposta inesperada (text/html)")
	res, _ := e.create(t, "orcamento")
	_ = e.engine.Process(e.ctx, res.RunID)
	events, err := e.engine.Events(e.ctx, res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, ev := range events {
		all = append(all, ev.Level+" "+ev.Step+" "+ev.Message)
	}
	text := strings.Join(all, "\n")
	for _, want := range []string{
		"etapa iniciada", "validar", "repositorio", "publicacao",
		"error publicacao etapa falhou: ", "resposta inesperada (text/html)", "execução parou",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("o registro deveria ter %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "primeira_publicacao etapa iniciada") {
		t.Errorf("etapas depois da falha não podem aparecer como iniciadas:\n%s", text)
	}
}
