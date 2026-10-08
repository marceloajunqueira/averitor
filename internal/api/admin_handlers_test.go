package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/aikeys"
	"github.com/craftero/craftero/internal/alerts"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/auth"
	"github.com/craftero/craftero/internal/branding"
	"github.com/craftero/craftero/internal/connections"
	"github.com/craftero/craftero/internal/db"
	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/orgctx"
	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/provisioning"
	"github.com/craftero/craftero/internal/recipes"
	defaultrecipe "github.com/craftero/craftero/internal/recipes/default"
	"github.com/craftero/craftero/internal/secrets"
	"github.com/craftero/craftero/internal/settings"
	"github.com/craftero/craftero/internal/users"
	"github.com/craftero/craftero/internal/workspaces"
)

type fakeValidator struct{ err error }

func (f fakeValidator) Validate(context.Context, aikeys.AI, string) error { return f.err }

type adminEnv struct {
	h      http.Handler
	admin  *http.Cookie
	user   *http.Cookie
	userID string
	org    string
	areas  *areas.Repo
	apps   *apps.Repo
	rec    *recipes.Repo
	eng    *provisioning.Engine
	alerts *alerts.Service
	d      *db.DB
	lock   *workspaces.Lock
	fail   bool
}

func newAdminEnv(t *testing.T, val aikeys.Validator) *adminEnv {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	sl, _ := secrets.New(bytes.Repeat([]byte{6}, 32))
	us := users.New(d)
	sessions := auth.NewSessions(d, bytes.Repeat([]byte{7}, 32), time.Hour)
	ctx := context.Background()
	mkCookie := func(email, role string) *http.Cookie {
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
	e := &adminEnv{org: org, admin: mkCookie("admin@acme.com", users.RoleAdmin), user: mkCookie("maria@acme.com", users.RoleUser)}
	if mu, err := us.GetByEmail(ctx, org, "maria@acme.com"); err == nil {
		e.userID = mu.ID
	}

	conns := connections.New(d, sl, nil)
	set := settings.New(d)
	aiKeys := aikeys.New(d, sl, val)
	e.areas, e.apps, e.rec = areas.NewRepo(d), apps.NewRepo(d), recipes.NewRepo(d)
	au := audit.New(d)
	rsvc := &recipes.Service{Repo: e.rec, Areas: e.areas, Conns: conns, Audit: au}
	seeder := &defaultrecipe.Seeder{Recipes: rsvc, Conns: conns, Flags: set}
	ra := &RecipesAPI{Svc: rsvc, Updater: &apps.RecipeUpdater{Apps: e.apps, Recipes: e.rec, Audit: au}}
	ca := &ConnectionsAPI{Conns: conns, Settings: set, Audit: au,
		AfterConnectionCreated: func(ctx context.Context, orgID string) { _, _ = seeder.EnsureDefault(ctx, orgID) }}

	areaSvc := &areas.Service{Repo: e.areas, Audit: au}
	e.eng = &provisioning.Engine{
		DB: d, Apps: e.apps, Areas: e.areas, Recipes: e.rec, Settings: set, Alerts: alerts.New(d),
		Pipeline: map[string][]provisioning.Step{provisioning.KindCreate: {
			{Name: "validar", Run: func(context.Context, *provisioning.Env) (map[string]any, error) { return map[string]any{}, nil }},
			{Name: "repositorio", Run: func(context.Context, *provisioning.Env) (map[string]any, error) {
				if e.fail {
					return nil, provisioning.Fail("teste", errors.New("falhou de propósito"))
				}
				return map[string]any{}, nil
			}},
		}},
	}
	appSvc := &apps.Service{Repo: e.apps, Areas: e.areas, Recipes: e.rec, AIKeys: aiKeys, Starter: e.eng, Audit: au}
	auapi := &AreasUsersAPI{Areas: areaSvc, Users: us}
	apapi := &AppsAPI{Svc: appSvc, Areas: e.areas, Engine: e.eng}
	e.alerts = alerts.New(d)
	e.d = d
	e.lock = &workspaces.Lock{DB: d}
	auditapi := &AuditAPI{DB: d}
	aikapi := &AIKeysAPI{Svc: aiKeys, Audit: au}
	ghapi := &GitHubAppAPI{Conns: conns, Audit: au, PublicURL: "https://craftero.test", MasterKey: bytes.Repeat([]byte{8}, 32),
		AfterConnectionCreated: func(ctx context.Context, orgID string) { _, _ = seeder.EnsureDefault(ctx, orgID) }}
	brapi := &BrandingAPI{Svc: &branding.Service{DB: d}, Audit: au}
	opapi := &OperationsAPI{DB: d, Apps: e.apps, Areas: e.areas, Recipes: e.rec, Settings: set, Lock: e.lock, Alerts: e.alerts,
		HostMemory: func() (uint64, uint64, error) { return 22 << 30, 6 << 30, nil },
		HostCPU:    func() (float64, int, error) { return 37.5, 8, nil },
		HostDisk:   func() (uint64, uint64, error) { return 500 << 30, 180 << 30, nil }}

	e.h = Router(Deps{
		Org: orgctx.Single{OrgID: org}, Logins: auth.StaticLogins{IDP: &fakeIDP{}}, Sessions: sessions, Users: us, Areas: e.areas,
		Mounts: []func(*http.ServeMux, Guards){ra.Mount, ca.Mount, auapi.Mount, apapi.Mount, opapi.Mount, brapi.Mount, auditapi.Mount, aikapi.Mount, ghapi.Mount},
	})
	return e
}

func (e *adminEnv) call(method, path string, c *http.Cookie, body any) *httptest.ResponseRecorder {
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

func decodeJSON[T any](t *testing.T, rr *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rr.Body.Bytes(), &v); err != nil {
		t.Fatalf("resposta não é JSON: %v: %s", err, rr.Body)
	}
	return v
}

func TestAdminOnlyRoutes(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	for _, p := range []string{"/api/v1/recipes", "/api/v1/connections", "/api/v1/settings"} {
		if rr := e.call("GET", p, nil, nil); rr.Code != http.StatusUnauthorized {
			t.Errorf("%s anônimo = %d", p, rr.Code)
		}
		if rr := e.call("GET", p, e.user, nil); rr.Code != http.StatusForbidden {
			t.Errorf("%s como user = %d", p, rr.Code)
		}
		if rr := e.call("GET", p, e.admin, nil); rr.Code != http.StatusOK {
			t.Errorf("%s como admin = %d %s", p, rr.Code, rr.Body)
		}
	}
}

func TestConnectionsNeverExposeCredentials(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	rr := e.call("POST", "/api/v1/connections", e.admin, map[string]any{
		"kind": "repo", "provider": "gitea", "name": "Gitea", "config": map[string]any{"baseUrl": "https://g.acme"}, "credentials": "tok-secreto",
	})
	if rr.Code != http.StatusCreated || strings.Contains(rr.Body.String(), "tok-secreto") || !strings.Contains(rr.Body.String(), `"credentialsSet":true`) {
		t.Fatalf("create = %d %s", rr.Code, rr.Body)
	}
	if list := e.call("GET", "/api/v1/connections", e.admin, nil); strings.Contains(list.Body.String(), "tok-secreto") {
		t.Fatal("listagem vazou a credencial")
	}
	dup := e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "Gitea"})
	if dup.Code != http.StatusConflict || !strings.Contains(dup.Body.String(), "connection.name_taken") {
		t.Fatalf("duplicada = %d %s", dup.Code, dup.Body)
	}
	if bad := e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "x", "name": "n", "campoNovo": 1}); bad.Code != http.StatusBadRequest {
		t.Fatalf("campo desconhecido = %d", bad.Code)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"maxRunning": 5})
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"maxRunning":5`) {
		t.Fatalf("put = %d %s", rr.Code, rr.Body)
	}
	got := e.call("GET", "/api/v1/settings", e.admin, nil)
	if !strings.Contains(got.Body.String(), `"ttlMinutes":240`) || !strings.Contains(got.Body.String(), `"maxRunning":5`) {
		t.Fatalf("get = %s", got.Body)
	}
	bad := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"ttlMinutes": -1})
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), `"field":"ttlMinutes"`) {
		t.Fatalf("negativo = %d %s", bad.Code, bad.Body)
	}
}

func TestAIKeysAreAdminOnlyAndNeverExposeTheSecret(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	if rr := e.call("GET", "/api/v1/ai-keys", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user = %d", rr.Code)
	}
	body := map[string]any{"name": "Principal", "baseUrl": "https://llm/v1", "model": "m", "apiKey": "sk-abc"}
	rr := e.call("POST", "/api/v1/ai-keys", e.admin, body)
	if rr.Code != http.StatusCreated || strings.Contains(rr.Body.String(), "sk-abc") {
		t.Fatalf("create = %d %s", rr.Code, rr.Body)
	}
	k := decodeJSON[struct{ ID string }](t, rr)
	if list := e.call("GET", "/api/v1/ai-keys", e.admin, nil); list.Code != 200 || strings.Contains(list.Body.String(), "sk-abc") || !strings.Contains(list.Body.String(), "Principal") {
		t.Fatalf("list = %d %s", list.Code, list.Body)
	}
	if dup := e.call("POST", "/api/v1/ai-keys", e.admin, body); dup.Code != http.StatusConflict || !strings.Contains(dup.Body.String(), "ai_key.name_taken") {
		t.Fatalf("duplicada = %d %s", dup.Code, dup.Body)
	}
	if up := e.call("PATCH", "/api/v1/ai-keys/"+k.ID, e.admin, map[string]any{"name": "Renomeada", "baseUrl": "https://llm/v1", "model": "m"}); up.Code != 200 || !strings.Contains(up.Body.String(), "Renomeada") {
		t.Fatalf("update = %d %s", up.Code, up.Body)
	}
	if del := e.call("DELETE", "/api/v1/ai-keys/"+k.ID, e.admin, nil); del.Code != http.StatusNoContent {
		t.Fatalf("delete = %d", del.Code)
	}
}

func TestInvalidAIKeyIsRejected(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{err: aikeys.ErrKeyRejected})
	rr := e.call("POST", "/api/v1/ai-keys", e.admin, map[string]any{"name": "x", "baseUrl": "https://llm/v1", "apiKey": "ruim"})
	if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "settings.ai_key_invalid") {
		t.Fatalf("post = %d %s", rr.Code, rr.Body)
	}
}

type recipeJSON struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Version        int      `json:"version"`
	AreaIDs        []string `json:"areaIds"`
	ApprovalPolicy string   `json:"approvalPolicy"`
}

func TestRecipeLifecycleViaAPI(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	repo := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g"}))
	pub := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c"}))

	// a Receita padrão foi semeada ao existirem os dois tipos de conexão
	list := decodeJSON[[]recipeJSON](t, e.call("GET", "/api/v1/recipes", e.admin, nil))
	if len(list) != 1 || list[0].Name != defaultrecipe.Name || list[0].ApprovalPolicy != "safe" {
		t.Fatalf("Receita padrão não semeada: %+v", list)
	}

	area, _ := e.areas.Create(context.Background(), e.org, "Financeiro")
	body := map[string]any{"name": "Web", "areaIds": []string{area.ID}, "repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "agentsMd": "v1"}
	rr := e.call("POST", "/api/v1/recipes", e.admin, body)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rr.Code, rr.Body)
	}
	web := decodeJSON[recipeJSON](t, rr)
	if web.Version != 1 || len(web.AreaIDs) != 1 || web.ApprovalPolicy != "safe" {
		t.Fatalf("recipe = %+v", web)
	}
	if again := e.call("POST", "/api/v1/recipes", e.admin, body); again.Code != http.StatusConflict || !strings.Contains(again.Body.String(), "recipe.name_taken") {
		t.Fatalf("nome repetido = %d %s", again.Code, again.Body)
	}
	verBody := map[string]any{"repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "agentsMd": "v2"}
	if v := e.call("POST", "/api/v1/recipes/"+web.ID+"/versions", e.admin, verBody); v.Code != http.StatusCreated || !strings.Contains(v.Body.String(), `"version":2`) {
		t.Fatalf("nova versão = %d %s", v.Code, v.Body)
	}
	if bad := e.call("POST", "/api/v1/recipes/"+web.ID+"/versions", e.admin, map[string]any{"repoConnectionId": "x"}); bad.Code != http.StatusBadRequest {
		t.Fatalf("versão inválida = %d", bad.Code)
	}
	if rr := e.call("PUT", "/api/v1/recipes/"+web.ID+"/areas", e.admin, map[string]any{"areaIds": []string{}}); rr.Code != http.StatusNoContent {
		t.Fatalf("areas = %d %s", rr.Code, rr.Body)
	}

	// exclusão em uso → recipe.in_use com a lista de apps
	v, _ := e.rec.LatestVersion(context.Background(), web.ID)
	app := &apps.App{OrgID: e.org, AreaID: area.ID, RecipeID: web.ID, RecipeVersionID: v.ID, Name: "orcamento"}
	if err := e.apps.Create(context.Background(), app); err != nil {
		t.Fatal(err)
	}
	del := e.call("DELETE", "/api/v1/recipes/"+web.ID, e.admin, nil)
	if del.Code != http.StatusConflict || !strings.Contains(del.Body.String(), "recipe.in_use") || !strings.Contains(del.Body.String(), app.ID) {
		t.Fatalf("delete em uso = %d %s", del.Code, del.Body)
	}
	if nf := e.call("DELETE", "/api/v1/recipes/naoexiste", e.admin, nil); nf.Code != http.StatusNotFound {
		t.Fatalf("delete inexistente = %d", nf.Code)
	}
}

func TestChangeAppRecipeEndpoint(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	ctx := context.Background()
	repo := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g"}))
	pub := decodeJSON[struct{ ID string }](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c"}))
	area, _ := e.areas.Create(ctx, e.org, "Financeiro")
	mk := func(name, policy string) recipeJSON {
		rr := e.call("POST", "/api/v1/recipes", e.admin, map[string]any{"name": name, "areaIds": []string{area.ID}, "repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "approvalPolicy": policy})
		return decodeJSON[recipeJSON](t, rr)
	}
	a, b := mk("A", "safe"), mk("B", "full")
	va, _ := e.rec.LatestVersion(ctx, a.ID)
	app := &apps.App{OrgID: e.org, AreaID: area.ID, RecipeID: a.ID, RecipeVersionID: va.ID, Name: "orcamento"}
	_ = e.apps.Create(ctx, app)

	rr := e.call("POST", "/api/v1/apps/"+app.ID+"/recipe", e.admin, map[string]any{"recipeId": b.ID})
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"approvalPolicy":"full"`) {
		t.Fatalf("troca = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/v1/apps/"+app.ID+"/recipe", e.user, map[string]any{"recipeId": a.ID}); rr.Code != http.StatusForbidden {
		t.Fatalf("user não pode trocar Receita: %d", rr.Code)
	}
}

func TestUpstreamFailuresDoNotUse502BecauseCloudflareReplacesThatPage(t *testing.T) {
	rr := httptest.NewRecorder()
	writeErr(rr, fmt.Errorf("%w: Get \"https://llm.acme.com/v1/models\": dial tcp: lookup llm.acme.com: no such host", aikeys.ErrUnreachable))
	if rr.Code != http.StatusFailedDependency || !strings.Contains(rr.Body.String(), "no such host") || !strings.Contains(rr.Body.String(), "settings.ai_unreachable") {
		t.Fatalf("IA inalcançável = %d %s", rr.Code, rr.Body)
	}
	rr = httptest.NewRecorder()
	writeErr(rr, &providers.Error{Code: providers.CodeUnreachable, Provider: "coolify", Op: "test"})
	if rr.Code == http.StatusBadGateway || rr.Code == http.StatusGatewayTimeout {
		t.Fatalf("provedor fora do ar usou %d", rr.Code)
	}
}
