package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type idJSON struct {
	ID    string `json:"id"`
	RunID string `json:"runId"`
}

func setupAppEnv(t *testing.T) (*adminEnv, string, string) {
	t.Helper()
	e := newAdminEnv(t, fakeValidator{})
	repo := decodeJSON[idJSON](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g"}))
	pub := decodeJSON[idJSON](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c"}))
	area := decodeJSON[idJSON](t, e.call("POST", "/api/v1/areas", e.admin, map[string]any{"name": "Financeiro"}))
	rec := decodeJSON[recipeJSON](t, e.call("POST", "/api/v1/recipes", e.admin, map[string]any{
		"name": "Web", "areaIds": []string{area.ID}, "repoConnectionId": repo.ID, "publisherConnectionId": pub.ID, "initialFiles": testInitialFiles,
	}))
	return e, area.ID, rec.ID
}

func TestAreasMembersAndUsersEndpoints(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	if rr := e.call("POST", "/api/v1/areas", e.user, map[string]any{"name": "X"}); rr.Code != http.StatusForbidden {
		t.Fatalf("user criando área = %d", rr.Code)
	}
	rr := e.call("POST", "/api/v1/areas", e.admin, map[string]any{"name": "Financeiro"})
	if rr.Code != http.StatusCreated || !strings.Contains(rr.Body.String(), `"slug":"financeiro"`) {
		t.Fatalf("create = %d %s", rr.Code, rr.Body)
	}
	area := decodeJSON[idJSON](t, rr)
	if dup := e.call("POST", "/api/v1/areas", e.admin, map[string]any{"name": "financeiro"}); dup.Code != http.StatusConflict || !strings.Contains(dup.Body.String(), "area.name_taken") {
		t.Fatalf("duplicada = %d %s", dup.Code, dup.Body)
	}
	if bad := e.call("POST", "/api/v1/areas", e.admin, map[string]any{"name": "  "}); bad.Code != http.StatusBadRequest {
		t.Fatalf("nome vazio = %d", bad.Code)
	}

	users := decodeJSON[[]struct {
		ID      string   `json:"id"`
		Email   string   `json:"email"`
		AreaIDs []string `json:"areaIds"`
	}](t, e.call("GET", "/api/v1/users", e.admin, nil))
	var maria string
	for _, u := range users {
		if u.Email == "maria@acme.com" {
			maria = u.ID
		}
	}
	if maria == "" || len(users) != 2 {
		t.Fatalf("users = %+v", users)
	}

	// antes de entrar em uma área, o user vê "nenhuma área"
	if me := e.call("GET", "/api/v1/me", e.user, nil); !strings.Contains(me.Body.String(), `"areas":[]`) {
		t.Fatalf("/me sem áreas = %s", me.Body)
	}
	if rr := e.call("PUT", "/api/v1/areas/"+area.ID+"/members/"+maria, e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("add member = %d %s", rr.Code, rr.Body)
	}
	if me := e.call("GET", "/api/v1/me", e.user, nil); !strings.Contains(me.Body.String(), "Financeiro") {
		t.Fatalf("/me com área = %s", me.Body)
	}
	if rr := e.call("PUT", "/api/v1/areas/"+area.ID+"/members/naoexiste", e.admin, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("membro inexistente = %d", rr.Code)
	}
	list := e.call("GET", "/api/v1/areas", e.admin, nil)
	if !strings.Contains(list.Body.String(), `"members":1`) {
		t.Fatalf("areas = %s", list.Body)
	}
	if rr := e.call("DELETE", "/api/v1/areas/"+area.ID+"/members/"+maria, e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("remove = %d", rr.Code)
	}
	if me := e.call("GET", "/api/v1/me", e.user, nil); !strings.Contains(me.Body.String(), `"areas":[]`) {
		t.Fatalf("/me após remover = %s", me.Body)
	}
}

func TestCreateAppReturns202AndRunProgresses(t *testing.T) {
	e, areaID, recipeID := setupAppEnv(t)
	rr := e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "orcamento", "areaId": areaID, "recipeId": recipeID})
	if rr.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", rr.Code, rr.Body)
	}
	res := decodeJSON[idJSON](t, rr)
	if res.ID == "" || res.RunID == "" {
		t.Fatalf("resposta = %s", rr.Body)
	}

	run := e.call("GET", "/api/v1/runs/"+res.RunID, e.admin, nil)
	if !strings.Contains(run.Body.String(), `"state":"pending"`) || !strings.Contains(run.Body.String(), `"name":"repositorio"`) {
		t.Fatalf("run antes = %s", run.Body)
	}
	if err := e.eng.Process(context.Background(), res.RunID); err != nil {
		t.Fatal(err)
	}
	if run := e.call("GET", "/api/v1/runs/"+res.RunID, e.admin, nil); !strings.Contains(run.Body.String(), `"state":"done"`) {
		t.Fatalf("run depois = %s", run.Body)
	}

	detail := e.call("GET", "/api/v1/apps/"+res.ID, e.admin, nil)
	if detail.Code != 200 || !strings.Contains(detail.Body.String(), `"areaName":"Financeiro"`) || !strings.Contains(detail.Body.String(), `"workspaceState":"preparing"`) {
		t.Fatalf("detalhe = %d %s", detail.Code, detail.Body)
	}
	if list := e.call("GET", "/api/v1/apps", e.admin, nil); !strings.Contains(list.Body.String(), `"name":"orcamento"`) {
		t.Fatalf("lista = %s", list.Body)
	}
	if rr := e.call("GET", "/api/v1/apps", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user listando apps = %d", rr.Code)
	}
}

func TestCreateAppValidationErrors(t *testing.T) {
	e, areaID, recipeID := setupAppEnv(t)
	post := func(name string) *httptest.ResponseRecorder {
		return e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": name, "areaId": areaID, "recipeId": recipeID})
	}
	if rr := post("Nome Inválido"); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "app.name_invalid") || !strings.Contains(rr.Body.String(), `"suggestion":"nome-invalido"`) {
		t.Fatalf("nome inválido = %d %s", rr.Code, rr.Body)
	}
	if rr := post("orcamento"); rr.Code != http.StatusAccepted {
		t.Fatalf("primeiro = %d %s", rr.Code, rr.Body)
	}
	if rr := post("orcamento"); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "app.name_taken") || !strings.Contains(rr.Body.String(), `"suggestion":"orcamento-2"`) {
		t.Fatalf("nome repetido = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "outro", "areaId": areaID, "recipeId": "nao-existe"}); rr.Code != http.StatusNotFound {
		t.Fatalf("receita inexistente = %d", rr.Code)
	}
}

func TestRetryEndpointResumesFailedRun(t *testing.T) {
	e, areaID, recipeID := setupAppEnv(t)
	e.fail = true
	res := decodeJSON[idJSON](t, e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "orcamento", "areaId": areaID, "recipeId": recipeID}))
	_ = e.eng.Process(context.Background(), res.RunID)
	run := e.call("GET", "/api/v1/runs/"+res.RunID, e.admin, nil)
	if !strings.Contains(run.Body.String(), `"state":"failed"`) || !strings.Contains(run.Body.String(), "provisioning.step_failed") {
		t.Fatalf("run falhou = %s", run.Body)
	}
	e.fail = false
	rr := e.call("POST", "/api/v1/apps/"+res.ID+"/retry", e.admin, nil)
	if rr.Code != http.StatusAccepted || !strings.Contains(rr.Body.String(), res.RunID) {
		t.Fatalf("retry = %d %s", rr.Code, rr.Body)
	}
	_ = e.eng.Process(context.Background(), res.RunID)
	if run := e.call("GET", "/api/v1/runs/"+res.RunID, e.admin, nil); !strings.Contains(run.Body.String(), `"state":"done"`) {
		t.Fatalf("após retry = %s", run.Body)
	}
	if rr := e.call("POST", "/api/v1/apps/naoexiste/retry", e.admin, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("retry inexistente = %d", rr.Code)
	}
}

func TestAdminPreregistersUserAndPutsThemInAnArea(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	area := decodeJSON[struct {
		ID string `json:"id"`
	}](t, e.call("POST", "/api/v1/areas", e.admin, map[string]any{"name": "Financeiro"}))
	rr := e.call("POST", "/api/v1/users", e.admin, map[string]any{"email": "Novo@Acme.com", "name": "Novo"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("cadastro = %d %s", rr.Code, rr.Body)
	}
	u := decodeJSON[struct {
		ID    string `json:"id"`
		Email string `json:"email"`
		Role  string `json:"role"`
	}](t, rr)
	if u.Email != "novo@acme.com" || u.Role != "user" {
		t.Fatalf("usuário: %+v", u)
	}
	if rr := e.call("PUT", "/api/v1/areas/"+area.ID+"/members/"+u.ID, e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("pôr na área = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/v1/users", e.admin, map[string]any{"email": "novo@acme.com"}); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "user.email_taken") {
		t.Fatalf("repetido = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/v1/users", e.admin, map[string]any{"email": "sem-arroba"}); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "user.bad_email") {
		t.Fatalf("e-mail inválido = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("POST", "/api/v1/users", e.user, map[string]any{"email": "outro@acme.com"}); rr.Code != http.StatusForbidden {
		t.Fatalf("user não cadastra = %d", rr.Code)
	}
}

func TestUserRoleChangeAndLastAdminProtection(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	users := decodeJSON[[]struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}](t, e.call("GET", "/api/v1/users", e.admin, nil))
	ids := map[string]string{}
	for _, u := range users {
		ids[u.Email] = u.ID
	}
	// o último admin não pode ser rebaixado
	rr := e.call("PATCH", "/api/v1/users/"+ids["admin@acme.com"], e.admin, map[string]any{"role": "user"})
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "user.last_admin") {
		t.Fatalf("último admin = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PATCH", "/api/v1/users/"+ids["maria@acme.com"], e.user, map[string]any{"role": "user"}); rr.Code != http.StatusForbidden {
		t.Fatalf("user não muda perfis = %d", rr.Code)
	}
	if rr := e.call("PATCH", "/api/v1/users/"+ids["maria@acme.com"], e.admin, map[string]any{"role": "dono"}); rr.Code != http.StatusBadRequest {
		t.Fatalf("perfil inválido = %d", rr.Code)
	}
	// promover Maria permite rebaixar o primeiro
	if rr := e.call("PATCH", "/api/v1/users/"+ids["maria@acme.com"], e.admin, map[string]any{"role": "admin"}); rr.Code != http.StatusNoContent {
		t.Fatalf("promover = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PATCH", "/api/v1/users/"+ids["admin@acme.com"], e.admin, map[string]any{"role": "user"}); rr.Code != http.StatusNoContent {
		t.Fatalf("rebaixar com outro admin = %d %s", rr.Code, rr.Body)
	}
}

func TestAppLogEndpointShowsTheRunAndTheDetailedEvents(t *testing.T) {
	e, areaID, recipeID := setupAppEnv(t)
	e.fail = true
	res := decodeJSON[idJSON](t, e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "orcamento", "areaId": areaID, "recipeId": recipeID}))
	_ = e.eng.Process(context.Background(), res.RunID)

	rr := e.call("GET", "/api/v1/apps/"+res.ID+"/log", e.admin, nil)
	body := rr.Body.String()
	if rr.Code != http.StatusOK {
		t.Fatalf("log = %d %s", rr.Code, body)
	}
	for _, want := range []string{`"state":"failed"`, "etapa falhou: ", "falhou de propósito", "execução parou"} {
		if !strings.Contains(body, want) {
			t.Errorf("o log deveria ter %q: %s", want, body)
		}
	}
	if rr := e.call("GET", "/api/v1/apps/"+res.ID+"/log", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user comum = %d", rr.Code)
	}
	if rr := e.call("GET", "/api/v1/apps/naoexiste/log", e.admin, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("app inexistente = %d", rr.Code)
	}
}

func TestPatchPublicationMgmtIsAdminOnlyAndAudited(t *testing.T) {
	e, areaID, recipeID := setupAppEnv(t)
	res := decodeJSON[idJSON](t, e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "orcamento", "areaId": areaID, "recipeId": recipeID}))
	if err := e.eng.Process(context.Background(), res.RunID); err != nil {
		t.Fatal(err)
	}
	detail := e.call("GET", "/api/v1/apps/"+res.ID, e.admin, nil)
	if !strings.Contains(detail.Body.String(), `"publicationMgmtEnabled":false`) || !strings.Contains(detail.Body.String(), `"visibility":"protected"`) {
		t.Fatalf("padrão desligado e protegido = %s", detail.Body)
	}
	if rr := e.call("PATCH", "/api/v1/apps/"+res.ID, e.user, map[string]any{"publicationMgmtEnabled": true}); rr.Code != http.StatusForbidden {
		t.Fatalf("user ligando a liberação = %d", rr.Code)
	}
	if rr := e.call("PATCH", "/api/v1/apps/"+res.ID, e.admin, map[string]any{"publicationMgmtEnabled": true}); rr.Code != http.StatusNoContent {
		t.Fatalf("admin = %d %s", rr.Code, rr.Body)
	}
	if detail := e.call("GET", "/api/v1/apps/"+res.ID, e.admin, nil); !strings.Contains(detail.Body.String(), `"publicationMgmtEnabled":true`) {
		t.Fatalf("depois = %s", detail.Body)
	}
	if ev := e.call("GET", "/api/v1/audit?action=app.publication_mgmt&app="+res.ID, e.admin, nil); !strings.Contains(ev.Body.String(), `"enabled":true`) {
		t.Fatalf("auditoria = %s", ev.Body)
	}
}

func TestSettingsAppLoginMustBeAnIdentityConnection(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	oidcConn := decodeJSON[idJSON](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "identity", "provider": "oidc", "name": "Google",
		"config": map[string]any{"issuer": "https://accounts.google.com", "clientId": "id"}, "credentials": "segredo"}))
	ghConn := decodeJSON[idJSON](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "identity", "provider": "github", "name": "GitHub",
		"config": map[string]any{"clientId": "id", "allowedEmailDomains": []string{"acme.com"}}, "credentials": "segredo"}))
	repoConn := decodeJSON[idJSON](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "Gitea"}))

	for name, id := range map[string]string{"repo": repoConn.ID, "inexistente": "nao-existe"} {
		rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"appLoginConnectionId": id})
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "settings.app_login_invalid") {
			t.Fatalf("%s = %d %s", name, rr.Code, rr.Body)
		}
	}
	if rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"appLoginConnectionId": ghConn.ID}); rr.Code != http.StatusOK {
		t.Fatalf("GitHub = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"appLoginConnectionId": oidcConn.ID}); rr.Code != http.StatusOK {
		t.Fatalf("OIDC = %d %s", rr.Code, rr.Body)
	}
	if got := e.call("GET", "/api/v1/settings", e.admin, nil); !strings.Contains(got.Body.String(), oidcConn.ID) {
		t.Fatalf("settings = %s", got.Body)
	}
	if ev := e.call("GET", "/api/v1/audit?action=settings.app_login", e.admin, nil); !strings.Contains(ev.Body.String(), oidcConn.ID) {
		t.Fatalf("auditoria = %s", ev.Body)
	}
	// valor vazio desliga
	if rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"appLoginConnectionId": ""}); rr.Code != http.StatusOK {
		t.Fatalf("vazio = %d", rr.Code)
	}
}

func TestPublisherConnectionValidatesGatewayUpstream(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	bad := e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c",
		"config": map[string]any{"gatewayUpstream": "ftp://x"}})
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "gatewayUpstream") {
		t.Fatalf("inválido = %d %s", bad.Code, bad.Body)
	}
	ok := e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "publisher", "provider": "coolify", "name": "c",
		"config": map[string]any{"gatewayUpstream": "http://coolify-proxy:80/"}})
	if ok.Code != http.StatusCreated || !strings.Contains(ok.Body.String(), `"gatewayUpstream":"http://coolify-proxy:80"`) {
		t.Fatalf("válido = %d %s", ok.Code, ok.Body)
	}
}

func TestAppResourcesAreSetByTheAdminValidatedAuditedAndAppliedToTheLimits(t *testing.T) {
	e, areaID, recipeID := setupAppEnv(t)
	res := decodeJSON[idJSON](t, e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "orcamento", "areaId": areaID, "recipeId": recipeID}))
	if err := e.eng.Process(context.Background(), res.RunID); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/apps/" + res.ID + "/resources"
	if detail := e.call("GET", "/api/v1/apps/"+res.ID, e.admin, nil); !strings.Contains(detail.Body.String(), `"memoryMB":0`) || !strings.Contains(detail.Body.String(), `"diskMB":0`) {
		t.Fatalf("por padrão o app segue a Receita: %s", detail.Body)
	}
	if rr := e.call("PUT", path, e.user, map[string]any{"memoryMB": 4096}); rr.Code != http.StatusForbidden {
		t.Fatalf("quem não é admin = %d", rr.Code)
	}
	for name, body := range map[string]map[string]any{
		"memória abaixo do mínimo": {"memoryMB": 100},
		"disco abaixo do mínimo":   {"diskMB": 50},
		"disco acima do máximo":    {"diskMB": 5000000},
		"passa da memória do host": {"memoryMB": 30000},
	} {
		if rr := e.call("PUT", path, e.admin, body); rr.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", name, rr.Code, rr.Body)
		}
	}
	if rr := e.call("PUT", path, e.admin, map[string]any{"memoryMB": 30000}); !strings.Contains(rr.Body.String(), "app.resources_exceed_host") {
		t.Errorf("o motivo deve dizer que passa da memória do servidor: %s", rr.Body)
	}
	rr := e.call("PUT", path, e.admin, map[string]any{"memoryMB": 6144, "diskMB": 8192})
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), `"restartNeeded":false`) {
		t.Fatalf("admin = %d %s", rr.Code, rr.Body)
	}
	if detail := e.call("GET", "/api/v1/apps/"+res.ID, e.admin, nil); !strings.Contains(detail.Body.String(), `"memoryMB":6144`) || !strings.Contains(detail.Body.String(), `"diskMB":8192`) {
		t.Errorf("os limites do app = %s", detail.Body)
	}
	// os limites aparecem na tela de Operação (que mostra o que vale para o ambiente)
	ws, _ := e.apps.WorkspaceByApp(context.Background(), res.ID)
	if err := e.apps.SetWorkspaceRuntime(context.Background(), ws.ID, "running", "c1", "n1"); err != nil {
		t.Fatal(err)
	}
	if op := e.call("GET", "/api/v1/operations", e.admin, nil); !strings.Contains(op.Body.String(), `"memLimitBytes":6442450944`) || !strings.Contains(op.Body.String(), `"diskLimitBytes":8589934592`) {
		t.Errorf("a Operação deve mostrar os limites do app: %s", op.Body)
	}
	if rr := e.call("PUT", path, e.admin, map[string]any{"memoryMB": 8192}); !strings.Contains(rr.Body.String(), `"restartNeeded":true`) {
		t.Errorf("com o ambiente ligado, avisa que vale na próxima vez que ligar: %s", rr.Body)
	}
	// 0 volta a seguir a Receita
	if rr := e.call("PUT", path, e.admin, map[string]any{}); rr.Code != http.StatusOK {
		t.Fatalf("zerar = %d", rr.Code)
	}
	if detail := e.call("GET", "/api/v1/apps/"+res.ID, e.admin, nil); !strings.Contains(detail.Body.String(), `"memoryMB":0`) {
		t.Errorf("voltou a seguir a Receita: %s", detail.Body)
	}
	if audit := e.call("GET", "/api/v1/audit?action=app.resources", e.admin, nil); !strings.Contains(audit.Body.String(), "app.resources") {
		t.Errorf("a mudança deve ficar na auditoria: %s", audit.Body)
	}
}
