package api

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/backups"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/pubbackup"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
)

// ---------- dublês mínimos do Docker e do destino de publicação ----------

type pbDocker struct {
	root string
	mu   sync.Mutex
	gate chan struct{} // se não nil, DumpMount espera
	size int64
}

func (d *pbDocker) PublishedTmp(id string) (string, string, error) {
	p := filepath.Join(d.root, "tmp", id)
	return p, p, os.MkdirAll(p, 0o700)
}
func (d *pbDocker) RemovePublishedTmp(id string) error {
	return os.RemoveAll(filepath.Join(d.root, "tmp", id))
}
func (d *pbDocker) LocalPublishedBackupDir(app string) string {
	return filepath.Join(d.root, "backups", "apps", app)
}
func (d *pbDocker) MeasureMount(context.Context, string, int, providers.Mount) (int64, error) {
	return d.size, nil
}
func (d *pbDocker) DumpMount(_ context.Context, run string, idx int, _ providers.Mount) error {
	d.mu.Lock()
	gate := d.gate
	d.mu.Unlock()
	if gate != nil {
		<-gate
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: "app.db", Mode: 0o644, Size: 9, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("CONTEUDO!"))
	_ = tw.Close()
	local, _, _ := d.PublishedTmp(run)
	return os.WriteFile(filepath.Join(local, "0.tar"), buf.Bytes(), 0o600)
}
func (d *pbDocker) LoadMount(context.Context, string, int, providers.Mount) error { return nil }

type pbPublisher struct {
	providers.Publisher
	env []providers.EnvVar
	// uso do app para o monitoramento (UsageSource)
	usageState string
	usageMem   uint64
	usageCPU   uint64
	usageErr   error
}

func (p *pbPublisher) Usage(context.Context, providers.RemoteApp) (string, uint64, uint64, error) {
	return p.usageState, p.usageMem, p.usageCPU, p.usageErr
}

func (p *pbPublisher) Capabilities() providers.PublisherCapabilities {
	return providers.PublisherCapabilities{Envs: true, Restart: true, Stop: true}
}
func (p *pbPublisher) ListEnv(context.Context, providers.RemoteApp) ([]providers.EnvVar, error) {
	return p.env, nil
}
func (p *pbPublisher) SyncEnv(_ context.Context, _ providers.RemoteApp, set []providers.EnvVar, _ []string) error {
	p.env = set
	return nil
}
func (p *pbPublisher) Stop(context.Context, providers.RemoteApp) error    { return nil }
func (p *pbPublisher) Restart(context.Context, providers.RemoteApp) error { return nil }
func (p *pbPublisher) Mounts(context.Context, providers.RemoteApp) ([]providers.Mount, error) {
	return []providers.Mount{{Type: providers.MountVolume, Name: "v", Destination: "/data"}}, nil
}

type pbTargets struct {
	pub       *pbPublisher
	unmanaged bool
}

func (t *pbTargets) Resolve(_ context.Context, org, app string) (*publications.Target, error) {
	if t.unmanaged {
		return nil, publications.ErrNoPublication
	}
	return &publications.Target{App: &apps.App{ID: app, OrgID: org}, Publisher: t.pub, Remote: providers.RemoteApp{UUID: "u-" + app}}, nil
}

// ---------- ambiente ----------

type pbEnv struct {
	h       http.Handler
	admin   *http.Cookie
	user    *http.Cookie
	org     string
	d       *db.DB
	svc     *pubbackup.Service
	app     dbtest.SeededApp
	docker  *pbDocker
	pub     *pbPublisher
	targets *pbTargets
	audit   *audit.Recorder
	ops     *OperationsAPI
	col     *metrics.Collector
	now     time.Time
}

var pbKey = bytes.Repeat([]byte{4}, 32)

func newPbEnv(t *testing.T, multi bool) *pbEnv {
	t.Helper()
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	seed := dbtest.SeedApp(t, d, org, "meu-app")
	if _, err := d.Write.Exec(`UPDATE apps SET publisher_ref = ? WHERE id = ?`, `{"appUuid":"u-`+seed.App+`","appName":"x"}`, seed.App); err != nil {
		t.Fatal(err)
	}
	us := users.New(d)
	sessions := auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour)
	cookie := func(email, role string) *http.Cookie {
		u, err := us.Create(ctx, org, email, email, role)
		if err != nil {
			t.Fatal(err)
		}
		v, _, err := sessions.Create(ctx, u.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: auth.CookieName, Value: v}
	}
	set := settings.New(d)
	e := &pbEnv{org: org, d: d, app: seed, admin: cookie("admin@acme.com", users.RoleAdmin), user: cookie("maria@acme.com", users.RoleUser), audit: audit.New(d)}
	e.docker = &pbDocker{root: t.TempDir(), size: 1 << 20}
	e.pub = &pbPublisher{env: []providers.EnvVar{{Name: "DB_URL", Value: "postgres://SEGREDO-NO-ARQUIVO", IsSecret: true}, {Name: "MODO", Value: "prod"}}}
	e.targets = &pbTargets{pub: e.pub}
	repo := &pubbackup.Repo{DB: d}
	var src pubbackup.LimitSource = pubbackup.StandaloneLimits{Settings: set}
	if multi {
		src = pbLimitSource{}
	}
	e.svc = &pubbackup.Service{
		Repo: repo, Apps: apps.NewRepo(d), Targets: e.targets, Docker: e.docker, Dest: &backups.Service{Settings: set}, Settings: set,
		Limiter: &pubbackup.Limiter{Repo: repo, Source: src}, Alerts: alerts.New(d), Audit: e.audit,
		Key: func(string) []byte { return pbKey }, Ctx: ctx, FreeSpace: func(string) (uint64, error) { return 100 << 30, nil },
	}
	e.now = time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	e.ops = &OperationsAPI{DB: d, Apps: apps.NewRepo(d), Areas: areas.NewRepo(d), Recipes: recipes.NewRepo(d), Settings: set, Lock: &workspaces.Lock{DB: d},
		Alerts: alerts.New(d), Published: e.svc, Now: func() time.Time { return e.now },
		HostMemory: func() (uint64, uint64, error) { return 8 << 30, 4 << 30, nil }, HostCPU: func() (float64, int, error) { return 10, 4, nil },
		HostDisk: func() (uint64, uint64, error) { return 100 << 30, 10 << 30, nil }}
	papi := &PublishedBackupsAPI{Svc: e.svc, Settings: set, Areas: areas.NewRepo(d), Audit: e.audit, Multi: multi}
	e.h = Router(Deps{
		Org: orgctx.Single{OrgID: org}, Logins: auth.StaticLogins{IDP: &fakeIDP{}}, Sessions: sessions, Users: us, Areas: areas.NewRepo(d), Apps: apps.NewRepo(d), Settings: set,
		Mounts: []func(*http.ServeMux, Guards){papi.Mount, e.ops.Mount},
	})
	return e
}

type pbLimitSource struct{}

func (pbLimitSource) Defaults(context.Context, string) (int64, string, error) {
	return 5 << 30, "central@x.com", nil
}
func (pbLimitSource) TenantLimit(context.Context, string) (*int64, error) {
	v := int64(8 << 30)
	return &v, nil
}

func (e *pbEnv) call(method, path string, c *http.Cookie, body any) *httptest.ResponseRecorder {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c != nil {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, req)
	return rr
}

func pbErrCode(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	var b struct {
		Error struct {
			Code   string         `json:"code"`
			Params map[string]any `json:"params"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &b); err != nil {
		t.Fatalf("corpo não é erro de API (%d): %s", rr.Code, rr.Body.String())
	}
	return b.Error.Code
}

func (e *pbEnv) waitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for e.svc.BusyOp(e.app.App) != "" {
		if time.Now().After(deadline) {
			t.Fatal("a operação não terminou")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *pbEnv) appPath(suffix string) string { return "/api/v1/apps/" + e.app.App + suffix }

func TestPublishedBackupRoutesAreAdminOnly(t *testing.T) {
	e := newPbEnv(t, false)
	routes := [][2]string{
		{"GET", "/api/v1/published-backups"}, {"POST", "/api/v1/published-backups"}, {"GET", e.appPath("/published-backups")}, {"POST", e.appPath("/published-backups")},
		{"PUT", e.appPath("/published-backups/settings")}, {"POST", e.appPath("/published-backups/20261104T030000Z-auto.avpub/restore")},
		{"DELETE", e.appPath("/published-backups/20261104T030000Z-auto.avpub")}, {"GET", e.appPath("/published-backups/20261104T030000Z-auto.avpub/download")},
		{"GET", "/api/v1/published-backups/config"}, {"PUT", "/api/v1/published-backups/config"}, {"GET", "/api/v1/volume-limits"}, {"PUT", "/api/v1/volume-limits"}, {"PUT", e.appPath("/volume-limit")},
	}
	for _, r := range routes {
		if rr := e.call(r[0], r[1], nil, map[string]any{}); rr.Code != http.StatusUnauthorized {
			t.Errorf("%s %s sem sessão = %d", r[0], r[1], rr.Code)
		}
		if rr := e.call(r[0], r[1], e.user, map[string]any{}); rr.Code != http.StatusForbidden {
			t.Errorf("%s %s como pessoa comum = %d", r[0], r[1], rr.Code)
		}
	}
}

func TestPublishedBackupFlowBackupListDownloadRestoreAndDelete(t *testing.T) {
	e := newPbEnv(t, false)

	// antes do primeiro ciclo: pendente; o app de fora do Averitor aparece como sem cobertura
	other := dbtest.SeedApp(t, e.d, e.org, "app-de-fora")
	rr := e.call("GET", "/api/v1/published-backups", e.admin, nil)
	if rr.Code != 200 {
		t.Fatalf("overview = %d %s", rr.Code, rr.Body.String())
	}
	var ov struct {
		Storage string `json:"storage"`
		Apps    []struct {
			AppID, AppName, AreaName string
			Coverage                 string
			Enabled                  bool
			LimitBytes               int64
			Backups                  []map[string]any
		}
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &ov)
	if len(ov.Apps) != 2 || ov.Apps[0].AppName != "app-de-fora" || ov.Apps[0].Coverage != "unmanaged" || ov.Apps[0].AppID != other.App ||
		ov.Apps[1].Coverage != "pending" || !ov.Apps[1].Enabled || ov.Apps[1].LimitBytes != 5<<30 || ov.Apps[1].AreaName != "Financeiro" {
		t.Fatalf("overview = %s", rr.Body.String())
	}

	// backup manual: 202 e, quando termina, aparece na lista, com histórico
	if rr := e.call("POST", e.appPath("/published-backups"), e.admin, nil); rr.Code != http.StatusAccepted {
		t.Fatalf("criar = %d %s", rr.Code, rr.Body.String())
	}
	e.waitIdle(t)
	rr = e.call("GET", e.appPath("/published-backups"), e.admin, nil)
	var app struct {
		Enabled  bool
		Coverage string
		LastOkAt string
		Backups  []struct {
			Name     string
			Kind     string
			Bytes    int64
			Local    bool
			External bool
		}
		Runs []struct{ Kind, Status string }
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &app)
	if rr.Code != 200 || app.Coverage != "full" || app.LastOkAt == "" || len(app.Backups) != 1 || app.Backups[0].Kind != "manual" || !app.Backups[0].Local || len(app.Runs) != 1 || app.Runs[0].Status != "ok" {
		t.Fatalf("app = %d %s", rr.Code, rr.Body.String())
	}
	name := app.Backups[0].Name

	// download: o arquivo cifrado, sem nenhum valor secreto em claro
	rr = e.call("GET", e.appPath("/published-backups/"+name+"/download"), e.admin, nil)
	if rr.Code != 200 || rr.Header().Get("Content-Disposition") == "" || !strings.Contains(rr.Header().Get("Content-Disposition"), name) || rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("download = %d %v", rr.Code, rr.Header())
	}
	if bytes.Contains(rr.Body.Bytes(), []byte("SEGREDO-NO-ARQUIVO")) || bytes.Contains(rr.Body.Bytes(), []byte("CONTEUDO!")) {
		t.Fatal("o arquivo baixado não pode ter nada em texto claro")
	}
	if a, err := pubbackup.OpenArchive(bytes.NewReader(rr.Body.Bytes()), pbKey); err != nil || len(a.Env) != 2 {
		t.Fatalf("o arquivo baixado abre com a chave do tenant: %v", err)
	}

	// dry run: plano só com nomes e nada é alterado
	e.pub.env = []providers.EnvVar{{Name: "MODO", Value: "dev"}, {Name: "NOVA", Value: "x"}}
	rr = e.call("POST", e.appPath("/published-backups/"+name+"/restore"), e.admin, map[string]any{"dryRun": true})
	var plan pubbackup.RestorePlan
	_ = json.Unmarshal(rr.Body.Bytes(), &plan)
	if rr.Code != 200 || len(plan.EnvAdd) != 1 || plan.EnvAdd[0] != "DB_URL" || len(plan.EnvChange) != 1 || plan.EnvChange[0] != "MODO" || len(plan.EnvRemove) != 1 || plan.EnvRemove[0] != "NOVA" ||
		len(plan.Mounts) != 1 || plan.Mounts[0].Match != "ok" {
		t.Fatalf("plano = %d %s", rr.Code, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "SEGREDO") || strings.Contains(rr.Body.String(), "postgres") {
		t.Fatal("o plano não pode trazer valores")
	}
	if len(e.pub.env) != 2 || e.pub.env[0].Value != "dev" {
		t.Fatalf("o dry run não pode alterar as variáveis: %+v", e.pub.env)
	}

	// restaurar sem confirmação: 400; com confirmação: 202 e as variáveis voltam
	if rr := e.call("POST", e.appPath("/published-backups/"+name+"/restore"), e.admin, map[string]any{}); rr.Code != http.StatusBadRequest || pbErrCode(t, rr) != "confirm_required" {
		t.Fatalf("sem confirmação = %d %s", rr.Code, rr.Body.String())
	}
	if rr := e.call("POST", e.appPath("/published-backups/"+name+"/restore"), e.admin, map[string]any{"confirm": true}); rr.Code != http.StatusAccepted {
		t.Fatalf("restaurar = %d %s", rr.Code, rr.Body.String())
	}
	e.waitIdle(t)
	if len(e.pub.env) != 2 || e.pub.env[0].Name != "DB_URL" {
		t.Fatalf("variáveis depois de restaurar: %+v", e.pub.env)
	}

	// apagar: 204; de novo, 404
	if rr := e.call("DELETE", e.appPath("/published-backups/"+name), e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("apagar = %d %s", rr.Code, rr.Body.String())
	}
	if rr := e.call("DELETE", e.appPath("/published-backups/"+name), e.admin, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("apagar de novo = %d", rr.Code)
	}
	// a auditoria registrou o que mudou, sem valores de variáveis
	list, _ := audit.Query(context.Background(), e.d, e.org, audit.Filter{Limit: 100})
	got := map[string]int{}
	for _, ev := range list {
		got[ev.Action]++
		if b, _ := json.Marshal(ev.Details); strings.Contains(string(b), "SEGREDO") {
			t.Fatalf("auditoria com valor de variável: %+v", ev)
		}
	}
	for _, want := range []string{"published_backup.run", "published_backup.restore", "published_backup.delete"} {
		if got[want] == 0 {
			t.Errorf("auditoria sem %s: %v", want, got)
		}
	}
}

func TestPublishedBackupToggleBusyUnmanagedAndUnknownResources(t *testing.T) {
	e := newPbEnv(t, false)
	// desligar: 204, e o backup manual passa a ser recusado (409)
	if rr := e.call("PUT", e.appPath("/published-backups/settings"), e.admin, map[string]any{"enabled": false}); rr.Code != http.StatusNoContent {
		t.Fatalf("desligar = %d %s", rr.Code, rr.Body.String())
	}
	if rr := e.call("POST", e.appPath("/published-backups"), e.admin, nil); rr.Code != http.StatusConflict || pbErrCode(t, rr) != "published_backup.disabled" {
		t.Fatalf("backup desligado = %d %s", rr.Code, rr.Body.String())
	}
	rr := e.call("GET", e.appPath("/published-backups"), e.admin, nil)
	var app struct {
		Enabled        bool
		Coverage       string
		CoverageReason string
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &app)
	if app.Enabled || app.Coverage != "none" || app.CoverageReason != "disabled" {
		t.Fatalf("app desligado = %s", rr.Body.String())
	}
	if rr := e.call("PUT", e.appPath("/published-backups/settings"), e.admin, map[string]any{}); rr.Code != http.StatusBadRequest {
		t.Fatalf("sem campo = %d", rr.Code)
	}
	_ = e.call("PUT", e.appPath("/published-backups/settings"), e.admin, map[string]any{"enabled": true})

	// duas operações ao mesmo tempo: 409 backup.busy
	e.docker.gate = make(chan struct{})
	if rr := e.call("POST", e.appPath("/published-backups"), e.admin, nil); rr.Code != http.StatusAccepted {
		t.Fatalf("primeiro backup = %d", rr.Code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.svc.BusyOp(e.app.App) == "" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if rr := e.call("POST", e.appPath("/published-backups"), e.admin, nil); rr.Code != http.StatusConflict || pbErrCode(t, rr) != "backup.busy" {
		t.Fatalf("segundo backup = %d %s", rr.Code, rr.Body.String())
	}
	close(e.docker.gate)
	e.waitIdle(t)

	// publicado fora do Averitor: 422
	e.targets.unmanaged = true
	if rr := e.call("POST", e.appPath("/published-backups"), e.admin, nil); rr.Code != http.StatusUnprocessableEntity || pbErrCode(t, rr) != "published_backup.unsupported" {
		t.Fatalf("fora do Averitor = %d %s", rr.Code, rr.Body.String())
	}
	e.targets.unmanaged = false

	// recursos que não existem: 404
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/v1/apps/naoexiste/published-backups", nil}, {"POST", "/api/v1/apps/naoexiste/published-backups", nil},
		{"PUT", "/api/v1/apps/naoexiste/published-backups/settings", map[string]any{"enabled": true}},
		{"PUT", "/api/v1/apps/naoexiste/volume-limit", map[string]any{"limitBytes": 1 << 30}},
		{"GET", e.appPath("/published-backups/20200101T000000Z-auto.avpub/download"), nil}, {"GET", e.appPath("/published-backups/..%2Fx/download"), nil},
		{"DELETE", e.appPath("/published-backups/20200101T000000Z-auto.avpub"), nil},
	} {
		if rr := e.call(r.method, r.path, e.admin, r.body); rr.Code != http.StatusNotFound {
			t.Errorf("%s %s = %d %s", r.method, r.path, rr.Code, rr.Body.String())
		}
	}
	if rr := e.call("POST", e.appPath("/published-backups/20200101T000000Z-auto.avpub/restore"), e.admin, map[string]any{"confirm": true}); rr.Code != http.StatusNotFound {
		t.Errorf("restaurar inexistente = %d", rr.Code)
	}
}

func TestVolumeLimitRoutesInStandaloneAreEditableAndValidated(t *testing.T) {
	e := newPbEnv(t, false)
	rr := e.call("GET", "/api/v1/volume-limits", e.admin, nil)
	var v struct {
		DefaultBytes, EffectiveBytes int64
		TenantBytes                  *int64
		Contact                      string
		Editable                     bool
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &v)
	if rr.Code != 200 || v.DefaultBytes != 5<<30 || v.EffectiveBytes != 5<<30 || v.TenantBytes != nil || !v.Editable {
		t.Fatalf("limites = %d %s", rr.Code, rr.Body.String())
	}
	if rr := e.call("PUT", "/api/v1/volume-limits", e.admin, map[string]any{"defaultBytes": 10 << 30, "contact": "ti@empresa.com"}); rr.Code != 200 {
		t.Fatalf("alterar padrão = %d %s", rr.Code, rr.Body.String())
	}
	rr = e.call("GET", "/api/v1/volume-limits", e.admin, nil)
	_ = json.Unmarshal(rr.Body.Bytes(), &v)
	if v.DefaultBytes != 10<<30 || v.Contact != "ti@empresa.com" {
		t.Fatalf("limites depois = %s", rr.Body.String())
	}
	// faixa 100 MB a 2 TB e contato de até 200 caracteres
	for _, bad := range []map[string]any{{"defaultBytes": 10 << 20}, {"defaultBytes": 3 << 40}, {"defaultBytes": 1 << 30, "contact": strings.Repeat("x", 201)}} {
		if rr := e.call("PUT", "/api/v1/volume-limits", e.admin, bad); rr.Code != http.StatusBadRequest || pbErrCode(t, rr) != "volume_limit.invalid" {
			t.Errorf("%v = %d %s", bad, rr.Code, rr.Body.String())
		}
	}
	// exceção por app: grava, aparece no limite efetivo da lista e pode ser removida
	if rr := e.call("PUT", e.appPath("/volume-limit"), e.admin, map[string]any{"limitBytes": 20 << 30}); rr.Code != http.StatusNoContent {
		t.Fatalf("limite do app = %d %s", rr.Code, rr.Body.String())
	}
	rr = e.call("GET", e.appPath("/published-backups"), e.admin, nil)
	var app struct {
		LimitBytes  int64
		LimitSource string
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &app)
	if app.LimitBytes != 20<<30 || app.LimitSource != "app" {
		t.Fatalf("limite efetivo = %s", rr.Body.String())
	}
	if rr := e.call("PUT", e.appPath("/volume-limit"), e.admin, map[string]any{"limitBytes": 1 << 20}); rr.Code != http.StatusBadRequest || pbErrCode(t, rr) != "volume_limit.invalid" {
		t.Fatalf("limite do app inválido = %d", rr.Code)
	}
	if rr := e.call("PUT", e.appPath("/volume-limit"), e.admin, map[string]any{"limitBytes": nil}); rr.Code != http.StatusNoContent {
		t.Fatalf("remover exceção = %d", rr.Code)
	}
	rr = e.call("GET", e.appPath("/published-backups"), e.admin, nil)
	_ = json.Unmarshal(rr.Body.Bytes(), &app)
	if app.LimitSource != "default" || app.LimitBytes != 10<<30 {
		t.Fatalf("depois de remover = %s", rr.Body.String())
	}
	// toda alteração foi auditada, com valor antigo e novo
	list, _ := audit.Query(context.Background(), e.d, e.org, audit.Filter{Limit: 100})
	n := 0
	for _, ev := range list {
		if ev.Action == "volume_limit.set" {
			n++
			if _, ok := ev.Details["from"]; !ok {
				t.Errorf("auditoria sem valor antigo: %+v", ev)
			}
		}
	}
	if n != 3 {
		t.Fatalf("auditorias volume_limit.set = %d", n)
	}
}

func TestVolumeLimitsAreReadOnlyForATenantInMultiTenantMode(t *testing.T) {
	e := newPbEnv(t, true)
	rr := e.call("GET", "/api/v1/volume-limits", e.admin, nil)
	var v struct {
		DefaultBytes, EffectiveBytes int64
		TenantBytes                  *int64
		Contact                      string
		Editable                     bool
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &v)
	if rr.Code != 200 || v.Editable || v.DefaultBytes != 5<<30 || v.TenantBytes == nil || *v.TenantBytes != 8<<30 || v.EffectiveBytes != 8<<30 || v.Contact != "central@x.com" {
		t.Fatalf("limites do tenant = %d %s", rr.Code, rr.Body.String())
	}
	if rr := e.call("PUT", "/api/v1/volume-limits", e.admin, map[string]any{"defaultBytes": 50 << 30}); rr.Code != http.StatusForbidden || pbErrCode(t, rr) != "volume_limit.central_only" {
		t.Fatalf("alterar padrão = %d %s", rr.Code, rr.Body.String())
	}
	if rr := e.call("PUT", e.appPath("/volume-limit"), e.admin, map[string]any{"limitBytes": 50 << 30}); rr.Code != http.StatusForbidden || pbErrCode(t, rr) != "volume_limit.central_only" {
		t.Fatalf("alterar limite do app = %d %s", rr.Code, rr.Body.String())
	}
	if s, _ := e.svc.Repo.Settings(context.Background(), e.app.App); s.LimitBytes != nil {
		t.Fatal("o admin de um tenant não pode aumentar o próprio limite")
	}
}

func TestPublishedBackupAllStartsEveryEnabledApp(t *testing.T) {
	e := newPbEnv(t, false)
	other := dbtest.SeedApp(t, e.d, e.org, "app-desligado")
	if _, err := e.d.Write.Exec(`UPDATE apps SET publisher_ref = ? WHERE id = ?`, `{"appUuid":"u-`+other.App+`","appName":"y"}`, other.App); err != nil {
		t.Fatal(err)
	}
	if rr := e.call("PUT", "/api/v1/apps/"+other.App+"/published-backups/settings", e.admin, map[string]any{"enabled": false}); rr.Code != http.StatusNoContent {
		t.Fatalf("desligar = %d", rr.Code)
	}
	rr := e.call("POST", "/api/v1/published-backups", e.admin, nil)
	var res struct{ Started, Skipped int }
	_ = json.Unmarshal(rr.Body.Bytes(), &res)
	if rr.Code != http.StatusAccepted || res.Started != 1 || res.Skipped != 1 {
		t.Fatalf("backup de tudo = %d %s", rr.Code, rr.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && e.svc.BusyOp(e.app.App) != "" {
		time.Sleep(20 * time.Millisecond)
	}
	l, err := e.svc.List(context.Background(), e.org, e.app.App)
	if err != nil || len(l.Backups) != 1 {
		t.Fatalf("o app ligado deveria ter 1 backup: %+v %v", l.Backups, err)
	}
}

func TestPublishedBackupConfigMirrorsThenSavesValidatesAndAudits(t *testing.T) {
	e := newPbEnv(t, false)
	rr := e.call("GET", "/api/v1/published-backups/config", e.admin, nil)
	var got settings.PublishedBackup
	_ = json.Unmarshal(rr.Body.Bytes(), &got)
	if rr.Code != 200 || got.Custom || got.RetentionDays != 7 || got.Hour != 3 || got.Storage != "local" {
		t.Fatalf("espelho = %d %s", rr.Code, rr.Body.String())
	}
	for name, body := range map[string]map[string]any{
		"hora inválida":    {"retentionDays": 7, "hour": 30, "storage": "local"},
		"externo sem id":   {"retentionDays": 7, "hour": 3, "storage": "external"},
		"destino inválido": {"retentionDays": 7, "hour": 3, "storage": "nuvem"},
	} {
		if rr := e.call("PUT", "/api/v1/published-backups/config", e.admin, body); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "settings.invalid") {
			t.Errorf("%s = %d %s", name, rr.Code, rr.Body.String())
		}
	}
	rr = e.call("PUT", "/api/v1/published-backups/config", e.admin, map[string]any{"retentionDays": 30, "hour": 22, "storage": "local"})
	_ = json.Unmarshal(rr.Body.Bytes(), &got)
	if rr.Code != 200 || !got.Custom || got.RetentionDays != 30 || got.Hour != 22 {
		t.Fatalf("salvar = %d %s", rr.Code, rr.Body.String())
	}
	if rr := e.call("GET", "/api/v1/published-backups/config", e.admin, nil); !strings.Contains(rr.Body.String(), `"hour":22`) {
		t.Fatalf("persistiu? %s", rr.Body.String())
	}
	var n int
	_ = e.d.Read.QueryRow(`SELECT COUNT(1) FROM audit_log WHERE action = 'published_backup.config'`).Scan(&n)
	if n != 1 {
		t.Fatalf("auditoria = %d", n)
	}
}

// O app sem publicação gerenciada abre como "unmanaged" (a página de backups do app não mostra a aba) e não pode ligar o backup.
func TestPublishedBackupAppEndpointReportsUnmanagedApps(t *testing.T) {
	e := newPbEnv(t, false)
	if _, err := e.d.Write.Exec(`UPDATE apps SET publisher_ref = '{}' WHERE id = ?`, e.app.App); err != nil {
		t.Fatal(err)
	}
	rr := e.call("GET", e.appPath("/published-backups"), e.admin, nil)
	var got struct {
		Coverage string
		Enabled  bool
		Backups  []any
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &got)
	if rr.Code != 200 || got.Coverage != "unmanaged" || got.Enabled || got.Backups == nil {
		t.Fatalf("app não gerenciado = %d %s", rr.Code, rr.Body.String())
	}
}
