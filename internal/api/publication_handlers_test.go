package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/appaccess"
	"github.com/averitor/averitor/internal/appenv"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/gateway"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/users"
)

// fakePub e fakeRepoProv implementam só o que a gestão da publicação usa; o resto vem da interface embutida (nula).
type fakePub struct {
	providers.Publisher
	envs     map[string]providers.EnvVar
	restarts atomic.Int32
	deploys  atomic.Int32
	deps     []providers.Deployment
	logs     map[string]string
	pinned   string
}

func (f *fakePub) Capabilities() providers.PublisherCapabilities {
	return providers.PublisherCapabilities{Envs: true, Restart: true, AppLogs: true, PinnedCommit: true, DeploymentLog: true}
}
func (f *fakePub) ListEnv(context.Context, providers.RemoteApp) ([]providers.EnvVar, error) {
	var out []providers.EnvVar
	for _, e := range f.envs {
		out = append(out, e)
	}
	return out, nil
}
func (f *fakePub) SyncEnv(_ context.Context, _ providers.RemoteApp, set []providers.EnvVar, remove []string) error {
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
func (f *fakePub) Restart(context.Context, providers.RemoteApp) error { f.restarts.Add(1); return nil }
func (f *fakePub) Stop(context.Context, providers.RemoteApp) error    { return nil }
func (f *fakePub) Start(context.Context, providers.RemoteApp) error   { return nil }
func (f *fakePub) Deploy(context.Context, providers.RemoteApp) error  { f.deploys.Add(1); return nil }
func (f *fakePub) PinCommit(_ context.Context, _ providers.RemoteApp, sha string) error {
	f.pinned = sha
	return nil
}
func (f *fakePub) ListDeployments(context.Context, providers.RemoteApp, int) ([]providers.Deployment, error) {
	return f.deps, nil
}
func (f *fakePub) DeploymentLog(_ context.Context, _ providers.RemoteApp, ref string, offset int) (string, int, bool, error) {
	text, ok := f.logs[ref]
	if !ok {
		return "", 0, false, &providers.Error{Code: providers.CodeNotFound, Provider: "fake"}
	}
	return text[offset:], len(text), true, nil
}
func (f *fakePub) AppLog(context.Context, providers.RemoteApp, int) (string, error) {
	return "linha do app", nil
}

type fakeRepoProv struct {
	providers.RepoProvider
	files map[string]string
}

func (f *fakeRepoProv) ReadFile(_ context.Context, _ providers.RemoteRepo, _, path string) ([]byte, error) {
	if c, ok := f.files[path]; ok {
		return []byte(c), nil
	}
	return nil, &providers.Error{Code: providers.CodeNotFound, Provider: "fake"}
}

type fakeProv struct {
	pub  *fakePub
	repo *fakeRepoProv
}

func (f fakeProv) Repo(context.Context, string, string) (providers.RepoProvider, error) {
	return f.repo, nil
}
func (f fakeProv) Publisher(context.Context, string, string) (providers.Publisher, error) {
	return f.pub, nil
}

type pubAPIEnv struct {
	h      http.Handler
	d      *db.DB
	org    string
	app    *apps.App
	areas  *areas.Repo
	apps   *apps.Repo
	pub    *fakePub
	repo   *fakeRepoProv
	pubs   *publications.Service
	admin  *http.Cookie
	maria  *http.Cookie // membro da área
	joao   *http.Cookie // fora da área
	mariaU *users.User
	adminU *users.User
	area   string
	// acesso aos apps publicados
	access     *AppAccessAPI
	accessSvc  *appaccess.Service
	idp        *fakeIDP
	keys       *gateway.Keys
	domains    []string
	external   bool
	heartbeats *appaccess.Heartbeats
}

const gatewayToken = "token-do-gateway-1234"

func newPubAPIEnv(t *testing.T) *pubAPIEnv {
	t.Helper()
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	seed := dbtest.SeedApp(t, d, org, "orcamento")
	sealer, _ := secrets.New(bytes.Repeat([]byte{4}, 32))
	us := users.New(d)
	sessions := auth.NewSessions(d, bytes.Repeat([]byte{5}, 32), time.Hour)
	mk := func(email, role string) (*http.Cookie, *users.User) {
		u, err := us.Create(ctx, org, email, strings.Split(email, "@")[0], role)
		if err != nil {
			t.Fatal(err)
		}
		v, _, err := sessions.Create(ctx, u.ID, "")
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: auth.CookieName, Value: v}, u
	}
	e := &pubAPIEnv{d: d, org: org, area: seed.Area}
	var admin, maria, joao *users.User
	e.admin, admin = mk("admin@acme.com", users.RoleAdmin)
	e.maria, maria = mk("maria@acme.com", users.RoleUser)
	e.joao, joao = mk("joao@acme.com", users.RoleUser)
	_ = joao
	e.adminU = admin
	e.mariaU = maria
	e.areas, e.apps = areas.NewRepo(d), apps.NewRepo(d)
	if err := e.areas.AddMember(ctx, seed.Area, maria.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.apps.SetRefs(ctx, seed.App, `{"owner":"acme","repo":"orcamento","sshUrl":"ssh://x","webUrl":"https://x","branch":"main"}`,
		`{"appUuid":"u1","appName":"fin-orcamento"}`, "https://orcamento.apps.acme.com"); err != nil {
		t.Fatal(err)
	}
	e.app, _ = e.apps.Get(ctx, org, seed.App)
	e.pub = &fakePub{}
	e.repo = &fakeRepoProv{files: map[string]string{"compose.yaml": "services:\n  app:\n    environment:\n      API_URL: ${API_URL}\n      API_TOKEN: ${API_TOKEN:?obrigatória}\n"}}
	au := audit.New(d)
	al := alerts.New(d)
	targets := &publications.Resolver{Apps: e.apps, Recipes: recipes.NewRepo(d), Providers: fakeProv{e.pub, e.repo}}
	envRepo := appenv.NewRepo(d, sealer)
	e.pubs = &publications.Service{Repo: publications.NewRepo(d), Targets: targets, Apps: e.apps, Audit: au, Alerts: al,
		SecretValues: envRepo.SecretValues, Poll: time.Millisecond, RestartWait: 5 * time.Millisecond, Timeout: time.Second}
	envs := &appenv.Service{Repo: envRepo, Targets: targets, Pubs: e.pubs, Audit: au, Alerts: al}
	papi := &PublicationAPI{Apps: e.apps, Areas: e.areas, Env: envs, Pubs: e.pubs}

	set := settings.New(d)
	if _, err := set.Save(ctx, org, settings.Settings{AppLoginConnectionID: "default", AppSessionHours: 8, RevocationMinutes: 5}); err != nil {
		t.Fatal(err)
	}
	e.idp = &fakeIDP{}
	e.heartbeats = &appaccess.Heartbeats{}
	var err error
	if e.keys, err = gateway.NewKeys(bytes.Repeat([]byte{3}, 32)); err != nil {
		t.Fatal(err)
	}
	e.accessSvc = &appaccess.Service{Repo: appaccess.NewRepo(d), DB: d, Apps: e.apps, Areas: e.areas, Users: us, Settings: set, Audit: au,
		Domains:         func(context.Context, string) ([]string, error) { return e.domains, nil },
		LoginConfigured: func(context.Context, string) bool { return true },
		External:        func(context.Context, string) bool { return e.external },
		Upstream:        func(context.Context, string, *apps.App) string { return "http://coolify-proxy:80" }, PollEvery: time.Millisecond}
	e.access = &AppAccessAPI{Svc: e.accessSvc, Apps: e.apps, Settings: set, Logins: auth.StaticLogins{IDP: e.idp, Domains: func(context.Context, string) ([]string, error) { return e.domains, nil }}, Keys: e.keys, Token: gatewayToken,
		Heartbeats: e.heartbeats, PublicURL: "https://averitor.test", Secure: true, Audit: au}
	papi.External = func(context.Context, string) bool { return e.external }
	papi.Extra = append(papi.Extra, e.access.MountManage)
	papi.Heartbeats = e.heartbeats
	e.h = Router(Deps{Org: orgctx.Single{OrgID: org}, Logins: auth.StaticLogins{IDP: &fakeIDP{}}, Sessions: sessions, Users: us, Areas: e.areas,
		Mounts: []func(*http.ServeMux, Guards){papi.Mount}, Public: []func(*http.ServeMux){e.access.MountPublic}})
	return e
}

func (e *pubAPIEnv) call(method, path string, c *http.Cookie, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c != nil {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, req)
	return rr
}

func (e *pubAPIEnv) path(suffix string) string { return "/api/v1/apps/" + e.app.ID + suffix }

func TestPublicationGuardAdminMemberWithAndWithoutRelease(t *testing.T) {
	e := newPubAPIEnv(t)
	ctx := context.Background()
	check := func(who string, c *http.Cookie, want int) {
		t.Helper()
		if rr := e.call("GET", e.path("/publication"), c, ""); rr.Code != want {
			t.Fatalf("%s: %d (esperado %d) %s", who, rr.Code, want, rr.Body)
		}
	}
	check("sem sessão", nil, http.StatusUnauthorized)
	check("admin", e.admin, http.StatusOK)
	check("membro sem liberação", e.maria, http.StatusForbidden)
	check("fora da área", e.joao, http.StatusForbidden)

	if err := e.apps.SetPublicationMgmtEnabled(ctx, e.app.ID, true); err != nil {
		t.Fatal(err)
	}
	check("membro com liberação", e.maria, http.StatusOK)
	check("fora da área mesmo com liberação", e.joao, http.StatusForbidden)

	// app inexistente: admin vê 404; quem não é admin não descobre que ele existe
	if rr := e.call("GET", "/api/v1/apps/nao-existe/publication", e.admin, ""); rr.Code != http.StatusNotFound {
		t.Fatalf("admin app inexistente = %d", rr.Code)
	}
	if rr := e.call("GET", "/api/v1/apps/nao-existe/publication", e.maria, ""); rr.Code != http.StatusForbidden {
		t.Fatalf("membro app inexistente = %d", rr.Code)
	}

	// remover o membro da área tira a gestão na hora, sem alterar nada no app
	if err := e.areas.RemoveMember(ctx, e.area, e.mariaU.ID); err != nil {
		t.Fatal(err)
	}
	check("membro removido da área", e.maria, http.StatusForbidden)
	if got, _ := e.apps.Get(ctx, e.org, e.app.ID); !got.PublicationMgmtEnabled {
		t.Fatal("a liberação do app não muda ao remover o membro")
	}
	// desligar a liberação tira a gestão do membro que continua na área
	_ = e.areas.AddMember(ctx, e.area, e.mariaU.ID)
	check("membro de volta", e.maria, http.StatusOK)
	_ = e.apps.SetPublicationMgmtEnabled(ctx, e.app.ID, false)
	check("liberação desligada", e.maria, http.StatusForbidden)
}

func TestPublicationEnvEndpointsHideSecretsFromTheMember(t *testing.T) {
	e := newPubAPIEnv(t)
	ctx := context.Background()
	_ = e.apps.SetPublicationMgmtEnabled(ctx, e.app.ID, true)
	secret := "s3gr3d0-xyz"

	list := e.call("GET", e.path("/publication/env"), e.maria, "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"name":"API_TOKEN"`) || !strings.Contains(list.Body.String(), `"required":true`) {
		t.Fatalf("lista = %d %s", list.Code, list.Body)
	}
	if rr := e.call("PUT", e.path("/publication/env/API_URL"), e.maria, `{"value":"https://api.acme.com"}`); rr.Code != http.StatusNoContent {
		t.Fatalf("put url = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", e.path("/publication/env/API_TOKEN"), e.maria, `{"value":"`+secret+`"}`); rr.Code != http.StatusNoContent {
		t.Fatalf("put token = %d %s", rr.Code, rr.Body)
	}
	list = e.call("GET", e.path("/publication/env"), e.maria, "")
	body := list.Body.String()
	if strings.Contains(body, secret) || !strings.Contains(body, "https://api.acme.com") || !strings.Contains(body, `"pendingChanges":2`) {
		t.Fatalf("o segredo nunca volta; o valor comum sim: %s", body)
	}
	if rr := e.call("POST", e.path("/publication/env"), e.maria, `{"name":"1ruim","value":"x"}`); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "env.invalid_name") {
		t.Fatalf("nome inválido = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("DELETE", e.path("/publication/env/API_URL"), e.maria, ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "env.declared_in_use") {
		t.Fatalf("declarada em uso = %d %s", rr.Code, rr.Body)
	}
	apply := e.call("POST", e.path("/publication/env/apply"), e.maria, "")
	if apply.Code != http.StatusAccepted || !strings.Contains(apply.Body.String(), "publicationId") {
		t.Fatalf("aplicar = %d %s", apply.Code, apply.Body)
	}
	if e.pub.envs["API_TOKEN"].Value != secret || e.pub.restarts.Load() != 1 {
		t.Fatalf("destino: %+v restarts=%d", e.pub.envs, e.pub.restarts.Load())
	}
	if again := e.call("POST", e.path("/publication/env/apply"), e.maria, ""); again.Code != http.StatusOK || !strings.Contains(again.Body.String(), `"publicationId":null`) {
		t.Fatalf("sem pendência = %d %s", again.Code, again.Body)
	}
	// aplicar com obrigatória sem valor devolve a lista do que falta
	if rr := e.call("PUT", e.path("/publication/env/API_TOKEN"), e.maria, `{"value":""}`); rr.Code != http.StatusNoContent {
		t.Fatal(rr.Code)
	}
	if rr := e.call("POST", e.path("/publication/env/apply"), e.maria, ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "env.missing_required") || !strings.Contains(rr.Body.String(), "API_TOKEN") {
		t.Fatalf("obrigatória sem valor = %d %s", rr.Code, rr.Body)
	}
	// o segredo também não aparece na auditoria
	rows, _ := e.d.Read.Query(`SELECT details FROM audit_log`)
	defer rows.Close()
	for rows.Next() {
		var d string
		_ = rows.Scan(&d)
		if strings.Contains(d, secret) {
			t.Fatalf("segredo na auditoria: %s", d)
		}
	}
}

func TestPublicationSummaryHistoryAndLogs(t *testing.T) {
	e := newPubAPIEnv(t)
	ctx := context.Background()
	_ = e.apps.SetPublicationMgmtEnabled(ctx, e.app.ID, true)

	sum := e.call("GET", e.path("/publication"), e.maria, "")
	if !strings.Contains(sum.Body.String(), `"state":"none"`) || !strings.Contains(sum.Body.String(), `"visibility":"protected"`) ||
		!strings.Contains(sum.Body.String(), `"address":"https://orcamento.apps.acme.com"`) || !strings.Contains(sum.Body.String(), `"capabilities"`) {
		t.Fatalf("resumo = %s", sum.Body)
	}

	// uma publicação com falha e log
	pub, err := e.pubs.Begin(ctx, publications.Publication{OrgID: e.org, AppID: e.app.ID, Source: publications.SourceManual, CommitSHA: "abc123456"}, false)
	if err != nil {
		t.Fatal(err)
	}
	e.pub.deps = []providers.Deployment{{Ref: "d1", State: "failed", Stage: providers.StageFailed, FailedStage: providers.StageBuilding, StartedAt: time.Now(), FinishedAt: time.Now()}}
	e.pub.logs = map[string]string{"d1": "npm ERR! build quebrou"}
	t0, _ := e.pubs.Targets.Resolve(ctx, e.org, e.app.ID)
	if err := e.pubs.Track(ctx, t0, pub.ID, false); err != nil {
		t.Fatal(err)
	}

	sum = e.call("GET", e.path("/publication"), e.maria, "")
	if !strings.Contains(sum.Body.String(), `"state":"failed"`) || !strings.Contains(sum.Body.String(), `"failedStage":"building"`) {
		t.Fatalf("resumo depois da falha = %s", sum.Body)
	}
	hist := e.call("GET", e.path("/publications?limit=5"), e.maria, "")
	if hist.Code != http.StatusOK || !strings.Contains(hist.Body.String(), pub.ID) {
		t.Fatalf("histórico = %d %s", hist.Code, hist.Body)
	}
	detail := e.call("GET", e.path("/publications/"+pub.ID), e.maria, "")
	if !strings.Contains(detail.Body.String(), `"stages"`) {
		t.Fatalf("detalhe = %s", detail.Body)
	}
	log := e.call("GET", e.path("/publications/"+pub.ID+"/log?offset=0"), e.maria, "")
	if log.Code != http.StatusOK || !strings.Contains(log.Body.String(), "npm ERR! build quebrou") || !strings.Contains(log.Body.String(), `"source":"live"`) {
		t.Fatalf("log = %d %s", log.Code, log.Body)
	}
	if rr := e.call("GET", e.path("/publications/inexistente/log"), e.maria, ""); rr.Code != http.StatusNotFound {
		t.Fatalf("publicação inexistente = %d", rr.Code)
	}
	if rr := e.call("GET", e.path("/publication/app-log?lines=10"), e.maria, ""); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "linha do app") {
		t.Fatalf("log do app = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("GET", e.path("/publication/drift"), e.maria, ""); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"drift":false`) {
		t.Fatalf("deriva = %d %s", rr.Code, rr.Body)
	}
}

func TestPublicationActionsRoutes(t *testing.T) {
	e := newPubAPIEnv(t)
	ctx := context.Background()
	_ = e.apps.SetPublicationMgmtEnabled(ctx, e.app.ID, true)

	if rr := e.call("POST", e.path("/publication/deploy"), e.joao, ""); rr.Code != http.StatusForbidden {
		t.Fatalf("fora da área = %d", rr.Code)
	}
	if rr := e.call("POST", e.path("/publication/rollback"), e.maria, `{"publicationId":"x"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("voltar sem confirmar = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", e.path("/publication/rollback"), e.maria, `{"publicationId":"x","confirm":true}`); rr.Code != http.StatusNotFound {
		t.Fatalf("voltar para inexistente = %d %s", rr.Code, rr.Body)
	}
	rr := e.call("POST", e.path("/publication/deploy"), e.maria, "")
	if rr.Code != http.StatusAccepted || !strings.Contains(rr.Body.String(), "publicationId") || e.pub.deploys.Load() != 1 {
		t.Fatalf("deploy = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", e.path("/publication/deploy"), e.maria, ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "publication.in_progress") {
		t.Fatalf("segundo deploy = %d %s", rr.Code, rr.Body)
	}
	_ = e.apps.SetPinnedCommit(ctx, e.app.ID, "abc")
	if rr := e.call("POST", e.path("/publication/deploy"), e.admin, ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "publication.pinned") {
		t.Fatalf("deploy fixado = %d %s", rr.Code, rr.Body)
	}
}
