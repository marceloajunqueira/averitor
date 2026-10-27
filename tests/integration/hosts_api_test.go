package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/agent"
	"github.com/averitor/averitor/internal/agentclient"
	"github.com/averitor/averitor/internal/api"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

const hostToken = "so-o-agente-e-a-central-sabem-este-token-0123456789"

// hostsEnv monta a API de hosts sobre o registro real, o cliente real do agente e um agente real (HTTPS de teste) com Docker falso.
type hostsEnv struct {
	t      *testing.T
	mux    *http.ServeMux
	store  *wshosts.Store
	router *wshosts.Router
	remote *wshoststest.Fake
	local  *wshoststest.Fake
	audit  *platform.Audit
	ts     *httptest.Server
	tokens []string // tudo o que não pode aparecer em resposta nenhuma
}

func newHostsEnv(t *testing.T, guard func(http.Handler) http.Handler) *hostsEnv {
	t.Helper()
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	store := &wshosts.Store{DB: plat, DefaultLimitPct: 90}
	_ = store.EnsureLocal(ctx)

	local, remote := wshoststest.New(), wshoststest.New()
	local.Info.DockerID = "LOCAL"
	remote.Info.DockerID, remote.Info.ImageRef, remote.Info.ImageDigest = "REMOTE-1", "ghcr.io/x/ws:latest", "sha256:aa"
	srv := &agent.Server{Rt: remote, Token: hostToken, AgentVersion: "test", AIForward: true}
	ts := httptest.NewTLSServer(srv.Handler())
	t.Cleanup(ts.Close)

	box, _ := secrets.New(make([]byte, 32))
	router := &wshosts.Router{Store: store, Local: local}
	router.Dial = func(h *wshosts.Host) (wshosts.HostRuntime, error) {
		tok, err := box.Open(ctx, h.SecretEnc)
		if err != nil {
			return nil, err
		}
		return agentclient.New(h.ID, ts.URL, string(tok), ts.Client().Transport)
	}
	svc := &wshosts.Service{Store: store, Router: router, Sealer: box, AIUpstream: "https://ai.example.com"}
	audit := &platform.Audit{DB: plat}
	a := &api.HostsAPI{Svc: svc, Audit: audit, Alerts: &platform.Alerts{DB: plat}, Moves: &wshosts.MoveService{Store: store, Router: router, Ctx: ctx}}
	if guard == nil {
		guard = func(h http.Handler) http.Handler { return h }
	}
	mux := http.NewServeMux()
	a.Mount(mux, guard)
	return &hostsEnv{t: t, mux: mux, store: store, router: router, remote: remote, local: local, audit: audit, ts: ts}
}

func (e *hostsEnv) call(method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	e.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	rr := httptest.NewRecorder()
	e.mux.ServeHTTP(rr, req)
	var out map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	for _, secret := range e.tokens {
		if strings.Contains(rr.Body.String(), secret) {
			e.t.Fatalf("%s %s devolveu um segredo: %s", method, path, rr.Body)
		}
	}
	return rr, out
}

func TestHostsAPIRegisterTestActivateAndNeverLeakTheToken(t *testing.T) {
	e := newHostsEnv(t, nil)
	// o token que a central gera aparece só na resposta do cadastro
	rr, out := e.call("POST", "/api/v1/platform/hosts", map[string]any{"name": "vps-1", "address": e.ts.URL})
	if rr.Code != http.StatusCreated {
		t.Fatalf("cadastro = %d %s", rr.Code, rr.Body)
	}
	install := out["install"].(map[string]any)
	token := install["token"].(string)
	host := out["host"].(map[string]any)
	id := host["id"].(string)
	if len(token) < 32 || host["state"] != "disabled" || install["env"].(map[string]any)["AI_UPSTREAM"] != "https://ai.example.com" {
		t.Fatalf("resposta do cadastro: %v", out)
	}
	e.tokens = []string{token}
	// o agente de teste confere o token que a central gerou
	e.remote = e.remoteWithToken(token)

	for _, p := range []string{"/api/v1/platform/hosts", "/api/v1/platform/hosts/" + id} {
		if rr, _ := e.call("GET", p, nil); rr.Code != 200 {
			t.Fatalf("GET %s = %d", p, rr.Code)
		}
	}

	rr, out = e.call("POST", "/api/v1/platform/hosts/"+id+"/test", nil)
	if rr.Code != 200 || out["ok"] != true {
		t.Fatalf("teste = %d %s", rr.Code, rr.Body)
	}
	rr, out = e.call("PUT", "/api/v1/platform/hosts/"+id+"/state", map[string]any{"state": "available"})
	if rr.Code != 200 || out["state"] != "available" {
		t.Fatalf("ativar = %d %s", rr.Code, rr.Body)
	}
	_, list := e.call("GET", "/api/v1/platform/hosts", nil)
	hosts := list["hosts"].([]any)
	if len(hosts) != 2 || hosts[0].(map[string]any)["kind"] != "local" {
		t.Fatalf("lista = %v", list)
	}
	mem := hosts[1].(map[string]any)["memory"].(map[string]any)
	if mem["total"].(float64) != float64(16<<30) || mem["limitPct"].(float64) != 90 {
		t.Fatalf("memória = %v", mem)
	}

	// a auditoria registra as ações sem credenciais
	rows, err := e.audit.List(context.Background(), platform.AuditQuery{Limit: 50})
	if err != nil || len(rows) < 3 {
		t.Fatalf("auditoria = %v %v", rows, err)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), token) {
		t.Fatal("a auditoria não pode conter o token")
	}

	// girar as credenciais devolve um token novo, uma vez
	rr, out = e.call("POST", "/api/v1/platform/hosts/"+id+"/credentials", nil)
	if rr.Code != 200 || out["install"].(map[string]any)["token"] == token {
		t.Fatalf("credenciais = %d %s", rr.Code, rr.Body)
	}
}

// remoteWithToken troca o agente de teste por um que aceita o token gerado (o token só existe depois do cadastro).
func (e *hostsEnv) remoteWithToken(token string) *wshoststest.Fake {
	e.t.Helper()
	srv := &agent.Server{Rt: e.remote, Token: token, AgentVersion: "test", AIForward: true}
	e.ts.Config.Handler = srv.Handler()
	return e.remote
}

func TestHostsAPIValidationDuplicatesAndRemoval(t *testing.T) {
	e := newHostsEnv(t, nil)
	post := func(name, addr string) (*httptest.ResponseRecorder, map[string]any) {
		return e.call("POST", "/api/v1/platform/hosts", map[string]any{"name": name, "address": addr})
	}
	if rr, _ := post("a", "host-sem-esquema"); rr.Code != http.StatusBadRequest {
		t.Errorf("endereço inválido = %d", rr.Code)
	}
	rr, out := post("a", "https://a.example.com")
	if rr.Code != 201 {
		t.Fatal(rr.Body)
	}
	id := out["host"].(map[string]any)["id"].(string)
	if rr, _ := post("b", "https://A.example.com/"); rr.Code != http.StatusConflict {
		t.Errorf("mesmo endereço = %d", rr.Code)
	}
	if rr, _ := post("a", "https://b.example.com"); rr.Code != http.StatusConflict {
		t.Errorf("mesmo nome = %d", rr.Code)
	}
	if rr, _ := e.call("PATCH", "/api/v1/platform/hosts/"+id, map[string]any{"memLimitPct": 49}); rr.Code != http.StatusBadRequest {
		t.Errorf("limite 49 = %d", rr.Code)
	}
	if rr, _ := e.call("PATCH", "/api/v1/platform/hosts/"+id, map[string]any{"memLimitPct": 80, "diskLimitPct": 99}); rr.Code != 200 {
		t.Errorf("limites válidos = %d", rr.Code)
	}
	if rr, _ := e.call("PATCH", "/api/v1/platform/hosts/local", map[string]any{"name": "x"}); rr.Code != http.StatusConflict {
		t.Errorf("o nome do local é fixo = %d", rr.Code)
	}
	if rr, _ := e.call("PUT", "/api/v1/platform/hosts/local/state", map[string]any{"state": "draining"}); rr.Code != http.StatusConflict {
		t.Errorf("o local não esvazia = %d", rr.Code)
	}
	if rr, _ := e.call("PUT", "/api/v1/platform/hosts/local/state", map[string]any{"state": "disabled"}); rr.Code != 200 {
		t.Errorf("o local pode ser desativado = %d", rr.Code)
	}
	if rr, _ := e.call("DELETE", "/api/v1/platform/hosts/local", nil); rr.Code != http.StatusConflict {
		t.Errorf("o local não é removível = %d", rr.Code)
	}
	if rr, _ := e.call("DELETE", "/api/v1/platform/hosts/nao-existe", nil); rr.Code != http.StatusNotFound {
		t.Errorf("host inexistente = %d", rr.Code)
	}
	if _, err := e.store.DB.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, placed_at, updated_at) VALUES ('t', 'app00001a', ?, 'x', 'x')`, id); err != nil {
		t.Fatal(err)
	}
	if rr, _ := e.call("DELETE", "/api/v1/platform/hosts/"+id, nil); rr.Code != http.StatusConflict {
		t.Errorf("remover com ambientes = %d", rr.Code)
	}
	_, _ = e.store.DB.Write.Exec(`DELETE FROM host_placements`)
	if rr, _ := e.call("DELETE", "/api/v1/platform/hosts/"+id, nil); rr.Code != http.StatusNoContent {
		t.Errorf("remover sem ambientes = %d", rr.Code)
	}
}

func TestHostsAPIRefusesToActivateAHostThatFailsTheTest(t *testing.T) {
	e := newHostsEnv(t, nil)
	_, out := e.call("POST", "/api/v1/platform/hosts", map[string]any{"name": "vps-1", "address": e.ts.URL})
	id := out["host"].(map[string]any)["id"].(string)
	token := out["install"].(map[string]any)["token"].(string)
	e.tokens = []string{token}
	e.remoteWithToken(token)

	e.remote.Down = true // o Docker do host caiu
	rr, body := e.call("PUT", "/api/v1/platform/hosts/"+id+"/state", map[string]any{"state": "available"})
	if rr.Code != http.StatusConflict {
		t.Fatalf("ativar com o Docker fora = %d %s", rr.Code, rr.Body)
	}
	test := body["test"].(map[string]any)
	if test["ok"] != false {
		t.Fatalf("o corpo deve trazer o teste reprovado: %v", body)
	}
	_, got := e.call("GET", "/api/v1/platform/hosts/"+id, nil)
	if got["state"] != "disabled" {
		t.Fatalf("o host reprovado fica inativo: %v", got["state"])
	}
}

func TestHostsAPIIsClosedToWhoeverTheGuardRefuses(t *testing.T) {
	e := newHostsEnv(t, func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	})
	for _, c := range [][2]string{{"GET", "/api/v1/platform/hosts"}, {"POST", "/api/v1/platform/hosts"}, {"GET", "/api/v1/platform/hosts/local"}, {"DELETE", "/api/v1/platform/hosts/local"}, {"GET", "/api/v1/platform/alerts"}} {
		if rr, _ := e.call(c[0], c[1], nil); rr.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d (admin de tenant não pode ver hosts, FR-010)", c[0], c[1], rr.Code)
		}
	}
}

func TestHostsAPIAlertsListAndRead(t *testing.T) {
	e := newHostsEnv(t, nil)
	alerts := &platform.Alerts{DB: e.store.DB}
	_, _ = alerts.Create(context.Background(), platform.Alert{Kind: "host_unavailable", Severity: "high", MessageKey: "alert.host_unavailable", Params: map[string]any{"host": "vps-1"}})
	_, out := e.call("GET", "/api/v1/platform/alerts?unread=true", nil)
	list := out["alerts"].([]any)
	if len(list) != 1 {
		t.Fatalf("alertas = %v", out)
	}
	id := list[0].(map[string]any)["id"].(string)
	if rr, _ := e.call("POST", "/api/v1/platform/alerts/"+id+"/read", nil); rr.Code != http.StatusNoContent {
		t.Fatalf("ler = %d", rr.Code)
	}
	_, out = e.call("GET", "/api/v1/platform/alerts?unread=true", nil)
	if len(out["alerts"].([]any)) != 0 {
		t.Fatalf("depois de ler: %v", out)
	}
}

func TestHostsAPITenantRulesAreStoredAuditedAndValidated(t *testing.T) {
	e := newHostsEnv(t, nil)
	_, out := e.call("POST", "/api/v1/platform/hosts", map[string]any{"name": "dedicado", "address": "https://d.example.com"})
	id := out["host"].(map[string]any)["id"].(string)

	rr, rules := e.call("PUT", "/api/v1/platform/tenants/t1/hosts", map[string]any{"allow": []string{id}, "exclusive": []string{id}})
	if rr.Code != 200 || len(rules["allow"].([]any)) != 1 || len(rules["exclusive"].([]any)) != 1 {
		t.Fatalf("PUT = %d %s", rr.Code, rr.Body)
	}
	_, rules = e.call("GET", "/api/v1/platform/tenants/t1/hosts", nil)
	if rules["tenantId"] != "t1" || len(rules["allow"].([]any)) != 1 {
		t.Fatalf("GET = %v", rules)
	}
	if rr, _ := e.call("PUT", "/api/v1/platform/tenants/t1/hosts", map[string]any{"allow": []string{"nao-existe"}}); rr.Code != http.StatusNotFound {
		t.Fatalf("host inexistente = %d", rr.Code)
	}
	rows, _ := e.audit.List(context.Background(), platform.AuditQuery{Action: "host.rules", Limit: 10})
	if len(rows) != 1 || rows[0].TenantID != "t1" {
		t.Fatalf("auditoria = %+v", rows)
	}
}

func TestHostsAPIDeclaringAHostLostNeedsTheNameAndAReason(t *testing.T) {
	e := newHostsEnv(t, nil)
	_, out := e.call("POST", "/api/v1/platform/hosts", map[string]any{"name": "vps-1", "address": "https://v.example.com"})
	id := out["host"].(map[string]any)["id"].(string)
	url := "/api/v1/platform/hosts/" + id + "/lost"
	if rr, _ := e.call("POST", url, map[string]any{"confirm": "outro", "reason": "x"}); rr.Code != http.StatusBadRequest {
		t.Errorf("nome errado = %d", rr.Code)
	}
	if rr, _ := e.call("POST", url, map[string]any{"confirm": "vps-1", "reason": "  "}); rr.Code != http.StatusBadRequest {
		t.Errorf("sem motivo = %d", rr.Code)
	}
	if rr, _ := e.call("POST", "/api/v1/platform/hosts/local/lost", map[string]any{"confirm": "Servidor local", "reason": "x"}); rr.Code != http.StatusConflict {
		t.Errorf("o local não pode ser perdido = %d", rr.Code)
	}
	rr, v := e.call("POST", url, map[string]any{"confirm": "vps-1", "reason": "servidor apagado"})
	if rr.Code != 200 || v["state"] != "lost" || v["reason"] != "servidor apagado" {
		t.Fatalf("declarar perdido = %d %s", rr.Code, rr.Body)
	}
	if rr, _ := e.call("PUT", "/api/v1/platform/hosts/"+id+"/state", map[string]any{"state": "available"}); rr.Code != http.StatusConflict {
		t.Errorf("perdido não volta = %d", rr.Code)
	}
	rows, _ := e.audit.List(context.Background(), platform.AuditQuery{Action: "host.lost", Limit: 5})
	if len(rows) != 1 || rows[0].Reason != "servidor apagado" {
		t.Fatalf("auditoria = %+v", rows)
	}
}

func TestHostsAPIMoveIsRefusedWithAReasonAndListsEnvironments(t *testing.T) {
	e := newHostsEnv(t, nil)
	_, out := e.call("POST", "/api/v1/platform/hosts", map[string]any{"name": "vps-1", "address": "https://v.example.com"})
	id := out["host"].(map[string]any)["id"].(string)
	// ambiente sem pasta em nenhum servidor
	rr, body := e.call("POST", "/api/v1/platform/environments/app00001a/move", map[string]any{"toHost": id})
	if rr.Code != http.StatusConflict || body["error"].(map[string]any)["code"] != "host.move_refused" {
		t.Fatalf("mover ambiente sem pasta = %d %s", rr.Code, rr.Body)
	}
	if rr, _ := e.call("GET", "/api/v1/platform/environments/app00001a/move", nil); rr.Code != http.StatusNotFound {
		t.Fatalf("sem movimento = %d", rr.Code)
	}
	if _, err := e.store.DB.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, running, placed_at, updated_at) VALUES ('t', 'app00001a', 'local', 1, 'x', 'x')`); err != nil {
		t.Fatal(err)
	}
	_, list := e.call("GET", "/api/v1/platform/hosts/local/environments", nil)
	envs := list["environments"].([]any)
	if len(envs) != 1 || envs[0].(map[string]any)["appId"] != "app00001a" || envs[0].(map[string]any)["running"] != true {
		t.Fatalf("ambientes = %v", list)
	}
	// ligado: recusado, destino indisponível ainda não ativado também
	if rr, _ := e.call("POST", "/api/v1/platform/environments/app00001a/move", map[string]any{"toHost": id}); rr.Code != http.StatusConflict {
		t.Fatalf("mover ambiente ligado = %d", rr.Code)
	}
}

func TestHostsAPIAllowedOriginsAreValidatedStoredAndShownReadyForTheInstall(t *testing.T) {
	e := newHostsEnv(t, nil)
	rr, out := e.call("POST", "/api/v1/platform/hosts", map[string]any{"name": "vps-1", "address": e.ts.URL, "allowedOrigins": []string{"203.0.113.10", "10.0.0.0/24"}})
	if rr.Code != http.StatusCreated {
		t.Fatalf("cadastro = %d %s", rr.Code, rr.Body)
	}
	env := out["install"].(map[string]any)["env"].(map[string]any)
	if env["AGENT_ALLOW_CIDR"] != "203.0.113.10/32,10.0.0.0/24" {
		t.Fatalf("o ambiente de instalação traz o valor pronto: %v", env)
	}
	id := out["host"].(map[string]any)["id"].(string)
	_, got := e.call("GET", "/api/v1/platform/hosts/"+id, nil)
	if o := got["allowedOrigins"].([]any); len(o) != 2 || o[0] != "203.0.113.10/32" {
		t.Fatalf("origens = %v", got["allowedOrigins"])
	}

	for _, bad := range [][]string{{"abc"}, {"10.0.0.1/40"}, make([]string, 17)} {
		if len(bad) == 17 {
			for i := range bad {
				bad[i] = "10.0.0." + string(rune('1'+i%9))
			}
		}
		rr, body := e.call("POST", "/api/v1/platform/hosts", map[string]any{"name": "outro", "address": "https://h2.example.com", "allowedOrigins": bad})
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "host.bad_origin") {
			t.Fatalf("%v = %d %v", bad, rr.Code, body)
		}
	}
	if rr, _ := e.call("PATCH", "/api/v1/platform/hosts/"+id, map[string]any{"allowedOrigins": []string{"zzz"}}); rr.Code != http.StatusBadRequest {
		t.Fatalf("PATCH inválido = %d", rr.Code)
	}
	rr, patched := e.call("PATCH", "/api/v1/platform/hosts/"+id, map[string]any{"allowedOrigins": []string{}})
	if rr.Code != http.StatusOK || patched["allowedOrigins"] != nil {
		t.Fatalf("vazio remove a restrição: %d %v", rr.Code, patched)
	}
	_, cred := e.call("POST", "/api/v1/platform/hosts/"+id+"/credentials", nil)
	if _, has := cred["install"].(map[string]any)["env"].(map[string]any)["AGENT_ALLOW_CIDR"]; has {
		t.Fatalf("sem origens, o ambiente não leva AGENT_ALLOW_CIDR: %v", cred)
	}
	_, _ = e.call("PATCH", "/api/v1/platform/hosts/"+id, map[string]any{"allowedOrigins": []string{"198.51.100.0/24"}})
	_, cred = e.call("POST", "/api/v1/platform/hosts/"+id+"/credentials", nil)
	if cred["install"].(map[string]any)["env"].(map[string]any)["AGENT_ALLOW_CIDR"] != "198.51.100.0/24" {
		t.Fatalf("a troca de token mantém o AGENT_ALLOW_CIDR: %v", cred)
	}
}
