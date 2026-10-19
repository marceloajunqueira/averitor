package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/appaccess"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/auth"
)

const appHost = "orcamento.apps.acme.com"

func (e *pubAPIEnv) raw(method, path string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if mutate != nil {
		mutate(req)
	}
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, req)
	return rr
}

func bearer(r *http.Request) { r.Header.Set("Authorization", "Bearer "+gatewayToken) }

// handshake percorre /apps-auth/start e /apps-auth/callback com a identidade que o provedor devolverá.
func (e *pubAPIEnv) handshake(id auth.Identity, rd string) (callback *httptest.ResponseRecorder) {
	e.idp.id = id
	st, err := e.keys.SignState(appHost, rd, time.Now())
	if err != nil {
		panic(err)
	}
	start := e.raw("GET", "/apps-auth/start?host="+appHost+"&rd="+url.QueryEscape(rd)+"&st="+url.QueryEscape(st), nil)
	loc, _ := url.Parse(start.Header().Get("Location"))
	if start.Code != http.StatusFound || loc.Host != "gitea.test" || loc.Query().Get("state") == "" || loc.Query().Get("nonce") == "" {
		panic("start inesperado: " + start.Body.String() + start.Header().Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range start.Result().Cookies() {
		if c.Name == "averitor_apps_auth" {
			cookie = c
		}
	}
	if cookie == nil || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != 600 || cookie.Path != "/apps-auth" {
		panic("cookie de console inesperado")
	}
	return e.raw("GET", "/apps-auth/callback?code=ok&state="+url.QueryEscape(loc.Query().Get("state")), func(r *http.Request) { r.AddCookie(cookie) })
}

func (e *pubAPIEnv) ticketFrom(t *testing.T, rr *httptest.ResponseRecorder) (email, rd string) {
	t.Helper()
	loc, err := url.Parse(rr.Header().Get("Location"))
	if rr.Code != http.StatusFound || err != nil || loc.Host != appHost || loc.Path != "/_averitor/callback" {
		t.Fatalf("esperava volta ao host com ticket: %d %s", rr.Code, rr.Header().Get("Location"))
	}
	tk, err := e.keys.VerifyTicket(loc.Query().Get("ticket"), appHost, time.Now())
	if err != nil {
		t.Fatalf("ticket inválido: %v", err)
	}
	return tk.Email, loc.Query().Get("rd")
}

func TestAppAccessPolicyEndpointsAndRules(t *testing.T) {
	e := newPubAPIEnv(t)
	ctx := context.Background()
	path := e.path("/publication/access")
	area := e.area

	// sem a gestão liberada, só o admin entra; fora da área ninguém além do admin
	if rr := e.call("GET", path, e.maria, ""); rr.Code != http.StatusForbidden {
		t.Fatalf("membro sem liberação = %d", rr.Code)
	}
	_ = e.apps.SetPublicationMgmtEnabled(ctx, e.app.ID, true)
	if rr := e.call("GET", path, e.joao, ""); rr.Code != http.StatusForbidden {
		t.Fatalf("fora da área = %d", rr.Code)
	}

	got := e.call("GET", path, e.admin, "")
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"mode":"areas"`) || !strings.Contains(got.Body.String(), `"canPublic":true`) || !strings.Contains(got.Body.String(), `"members":1`) {
		t.Fatalf("acesso do admin = %d %s", got.Code, got.Body)
	}
	got = e.call("GET", path, e.maria, "")
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"canPublic":false`) {
		t.Fatalf("o membro liberado vê a política, sem poder tornar público = %d %s", got.Code, got.Body)
	}

	// público: só o admin, e com confirmação
	if rr := e.call("PUT", path, e.maria, `{"mode":"public","confirm":true,"areaIds":["`+area+`"]}`); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "access.public_admin_only") {
		t.Fatalf("membro tornando público = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", path, e.admin, `{"mode":"public","areaIds":["`+area+`"]}`); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "access.public_requires_confirm") {
		t.Fatalf("público sem confirmar = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", path, e.admin, `{"mode":"public","confirm":true,"areaIds":["`+area+`"]}`); rr.Code != http.StatusNoContent {
		t.Fatalf("público confirmado = %d %s", rr.Code, rr.Body)
	}
	if a, _ := e.apps.Get(ctx, e.org, e.app.ID); a.Visibility != apps.VisibilityPublic {
		t.Fatalf("visibilidade = %s", a.Visibility)
	}
	if rr := e.call("PUT", path, e.admin, `{"mode":"areas","areaIds":["`+area+`"]}`); rr.Code != http.StatusNoContent {
		t.Fatalf("voltar a áreas = %d %s", rr.Code, rr.Body)
	}
	if a, _ := e.apps.Get(ctx, e.org, e.app.ID); a.Visibility != apps.VisibilityProtected {
		t.Fatalf("visibilidade = %s", a.Visibility)
	}

	// entradas inválidas
	for name, c := range map[string]struct{ body, code string }{
		"modo":             {`{"mode":"x","areaIds":["` + area + `"]}`, ""},
		"sem áreas":        {`{"mode":"areas","areaIds":[]}`, "access.no_areas"},
		"área inexistente": {`{"mode":"areas","areaIds":["nao-existe"]}`, "access.area_invalid"},
		"e-mail inválido":  {`{"mode":"emails","areaIds":["` + area + `"],"emails":["sem-arroba"]}`, "access.email_invalid"},
	} {
		rr := e.call("PUT", path, e.admin, c.body)
		if rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), c.code) {
			t.Fatalf("%s = %d %s", name, rr.Code, rr.Body)
		}
	}
	e.domains = []string{"acme.com"}
	if rr := e.call("PUT", path, e.admin, `{"mode":"emails","areaIds":["`+area+`"],"emails":["fulano@gmail.com"]}`); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "access.domain_not_allowed") {
		t.Fatalf("domínio fora da lista = %d %s", rr.Code, rr.Body)
	}

	// o membro liberado edita e-mails, mas não escolhe área da qual não faz parte
	other, err := e.areas.Create(ctx, e.org, "Outra")
	if err != nil {
		t.Fatal(err)
	}
	if rr := e.call("PUT", path, e.maria, `{"mode":"areas","areaIds":["`+area+`","`+other.ID+`"]}`); rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), "access.area_not_allowed") {
		t.Fatalf("área alheia = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", path, e.maria, `{"mode":"emails","areaIds":["`+area+`"],"emails":[" Ana@Acme.com ","ana@acme.com"]}`); rr.Code != http.StatusNoContent {
		t.Fatalf("e-mails pelo membro = %d %s", rr.Code, rr.Body)
	}
	got = e.call("GET", path, e.admin, "")
	var view struct {
		Mode   string
		Emails []string
	}
	_ = json.Unmarshal(got.Body.Bytes(), &view)
	if view.Mode != "emails" || len(view.Emails) != 1 || view.Emails[0] != "ana@acme.com" {
		t.Fatalf("política = %s", got.Body)
	}

	actions := map[string]int{}
	rows, _ := e.d.Read.Query(`SELECT action FROM audit_log WHERE target_id = ?`, e.app.ID)
	defer rows.Close()
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions[a]++
	}
	for _, a := range []string{"app.visibility", "app.access.policy", "app.access.grant"} {
		if actions[a] == 0 {
			t.Fatalf("auditoria sem %s: %v", a, actions)
		}
	}
	if actions["app.access.grant"] != 1 {
		t.Fatalf("e-mail repetido audita uma concessão: %v", actions)
	}
}

func TestAppsAuthHandshakeAuthorizesAdminMemberAndGrantOnly(t *testing.T) {
	e := newPubAPIEnv(t)
	ctx := context.Background()

	// administrador
	email, rd := e.ticketFrom(t, e.handshake(auth.Identity{Email: "Admin@acme.com", Name: "Admin", EmailVerified: true}, "/relatorio?mes=10"))
	if email != "admin@acme.com" || rd != "/relatorio?mes=10" {
		t.Fatalf("ticket do admin = %s %s", email, rd)
	}
	// membro da área
	if email, _ = e.ticketFrom(t, e.handshake(auth.Identity{Email: "maria@acme.com", EmailVerified: true}, "/")); email != "maria@acme.com" {
		t.Fatalf("membro = %s", email)
	}
	// quem não é de lugar nenhum: acesso negado com o nome do app; nada de ticket
	denied := e.handshake(auth.Identity{Email: "visitante@acme.com", EmailVerified: true}, "/")
	loc, _ := url.Parse(denied.Header().Get("Location"))
	if denied.Code != http.StatusFound || loc.Path != "/apps-auth/denied" || loc.Query().Get("app") != "orcamento" || strings.Contains(loc.String(), "ticket") {
		t.Fatalf("negado = %d %s", denied.Code, loc)
	}
	// concessão por e-mail abre; retirar fecha
	e.setEmails(ctx, "visitante@acme.com")
	if email, _ = e.ticketFrom(t, e.handshake(auth.Identity{Email: "visitante@acme.com", EmailVerified: true}, "/")); email != "visitante@acme.com" {
		t.Fatalf("concessão = %s", email)
	}
	e.setEmails(ctx)
	if rr := e.handshake(auth.Identity{Email: "visitante@acme.com", EmailVerified: true}, "/"); !strings.Contains(rr.Header().Get("Location"), "/apps-auth/denied") {
		t.Fatalf("depois de retirar = %s", rr.Header().Get("Location"))
	}
	// e-mail não verificado nunca entra, mesmo sendo admin
	rr := e.handshake(auth.Identity{Email: "admin@acme.com", EmailVerified: false}, "/")
	if loc, _ := url.Parse(rr.Header().Get("Location")); loc.Path != "/apps-auth/denied" || loc.Query().Get("reason") != "email_unverified" {
		t.Fatalf("não verificado = %s", rr.Header().Get("Location"))
	}
	// domínio fora dos autorizados do login dos apps
	e.domains = []string{"acme.com"}
	rr = e.handshake(auth.Identity{Email: "admin@outra.com", EmailVerified: true}, "/")
	if loc, _ := url.Parse(rr.Header().Get("Location")); loc.Query().Get("reason") != "domain" {
		t.Fatalf("domínio = %s", rr.Header().Get("Location"))
	}
}

func TestAppsAuthRejectsForgedStartAndCallback(t *testing.T) {
	e := newPubAPIEnv(t)
	e.idp.id = auth.Identity{Email: "admin@acme.com", EmailVerified: true}
	good, _ := e.keys.SignState(appHost, "/", time.Now())
	for name, q := range map[string]string{
		"sem estado":        "host=" + appHost + "&rd=/",
		"estado adulterado": "host=" + appHost + "&rd=/&st=" + url.QueryEscape(good+"x"),
		"host diferente":    "host=outro.apps.acme.com&rd=/&st=" + url.QueryEscape(good),
	} {
		if rr := e.raw("GET", "/apps-auth/start?"+q, nil); rr.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d", name, rr.Code)
		}
	}
	expired, _ := e.keys.SignState(appHost, "/", time.Now().Add(-time.Hour))
	if rr := e.raw("GET", "/apps-auth/start?host="+appHost+"&st="+url.QueryEscape(expired), nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("expirado = %d", rr.Code)
	}
	// host que não é de nenhum app: 404 (assinado, mas desconhecido)
	other, _ := e.keys.SignState("nada.apps.acme.com", "/", time.Now())
	if rr := e.raw("GET", "/apps-auth/start?host=nada.apps.acme.com&st="+url.QueryEscape(other), nil); rr.Code != http.StatusNotFound {
		t.Fatalf("host desconhecido = %d", rr.Code)
	}
	// callback sem cookie, com state errado, com cookie adulterado
	if rr := e.raw("GET", "/apps-auth/callback?code=ok&state=x", nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("sem cookie = %d", rr.Code)
	}
	start := e.raw("GET", "/apps-auth/start?host="+appHost+"&rd=/&st="+url.QueryEscape(good), nil)
	var ck *http.Cookie
	for _, c := range start.Result().Cookies() {
		ck = c
	}
	if rr := e.raw("GET", "/apps-auth/callback?code=ok&state=errado", func(r *http.Request) { r.AddCookie(ck) }); rr.Code != http.StatusBadRequest {
		t.Fatalf("state errado = %d", rr.Code)
	}
	if rr := e.raw("GET", "/apps-auth/callback?code=ok&state=x", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value + "x"}) }); rr.Code != http.StatusBadRequest {
		t.Fatalf("cookie adulterado = %d", rr.Code)
	}
	// app público não passa por login
	_ = e.apps.SetVisibility(context.Background(), e.app.ID, apps.VisibilityPublic)
	if rr := e.raw("GET", "/apps-auth/start?host="+appHost+"&st="+url.QueryEscape(good), nil); rr.Code != http.StatusNotFound {
		t.Fatalf("app público = %d", rr.Code)
	}
}

func TestAppsAuthWithoutGatewayConfigurationIsOff(t *testing.T) {
	e := newPubAPIEnv(t)
	e.access.Token = ""
	good, _ := e.keys.SignState(appHost, "/", time.Now())
	rr := e.raw("GET", "/apps-auth/start?host="+appHost+"&st="+url.QueryEscape(good), nil)
	if rr.Code != http.StatusFound || !strings.Contains(rr.Header().Get("Location"), "/apps-auth/denied?reason=unavailable") {
		t.Fatalf("start sem gateway = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	if rr := e.raw("GET", "/internal/gateway/snapshot", bearer); rr.Code != http.StatusNotFound {
		t.Fatalf("snapshot sem gateway = %d", rr.Code)
	}
}

func TestInternalGatewaySnapshotAndHeartbeat(t *testing.T) {
	e := newPubAPIEnv(t)
	ctx := context.Background()
	if rr := e.raw("GET", "/internal/gateway/snapshot", nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("sem bearer = %d", rr.Code)
	}
	if rr := e.raw("GET", "/internal/gateway/snapshot", func(r *http.Request) { r.Header.Set("Authorization", "Bearer errado") }); rr.Code != http.StatusUnauthorized {
		t.Fatalf("bearer errado = %d", rr.Code)
	}
	rr := e.raw("GET", "/internal/gateway/snapshot", bearer)
	var snap struct {
		Version           int64
		SessionHours      int
		RevocationMinutes int
		Routes            map[string]struct {
			AppID, Visibility, Upstream string
			Emails                      []string
		}
	}
	if rr.Code != 200 || json.Unmarshal(rr.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot = %d %s", rr.Code, rr.Body)
	}
	route, ok := snap.Routes[appHost]
	if !ok || route.Visibility != "protected" || route.Upstream != "http://coolify-proxy:80" || snap.SessionHours != 8 || snap.RevocationMinutes != 5 {
		t.Fatalf("rota = %+v snapshot=%+v", route, snap)
	}
	if got := strings.Join(route.Emails, ","); got != "admin@acme.com,maria@acme.com" {
		t.Fatalf("e-mails = %s (admin e membros da área, em minúsculas e ordenados)", got)
	}
	tag := rr.Header().Get("ETag")
	if tag == "" {
		t.Fatal("snapshot tem ETag")
	}
	if again := e.raw("GET", "/internal/gateway/snapshot?wait=1", func(r *http.Request) { bearer(r); r.Header.Set("If-None-Match", tag) }); again.Code != http.StatusNotModified {
		t.Fatalf("igual = %d", again.Code)
	}
	// trocar para e-mails específicos muda o snapshot na hora
	e.setEmails(ctx, "ana@acme.com")
	changed := e.raw("GET", "/internal/gateway/snapshot?wait=1", func(r *http.Request) { bearer(r); r.Header.Set("If-None-Match", tag) })
	if changed.Code != 200 || !strings.Contains(changed.Body.String(), "ana@acme.com") || strings.Contains(changed.Body.String(), "maria@acme.com") || changed.Header().Get("ETag") == tag {
		t.Fatalf("depois de trocar = %d %s", changed.Code, changed.Body)
	}
	// público: sem e-mails; unmanaged: fora das rotas
	_ = e.apps.SetVisibility(ctx, e.app.ID, apps.VisibilityPublic)
	pub := e.raw("GET", "/internal/gateway/snapshot", bearer)
	if !strings.Contains(pub.Body.String(), `"visibility":"public"`) || strings.Contains(pub.Body.String(), `"emails"`) {
		t.Fatalf("público = %s", pub.Body)
	}
	_ = e.apps.SetVisibility(ctx, e.app.ID, apps.VisibilityUnmanaged)
	if un := e.raw("GET", "/internal/gateway/snapshot", bearer); strings.Contains(un.Body.String(), appHost) {
		t.Fatalf("unmanaged fora das rotas = %s", un.Body)
	}

	// heartbeat alimenta "recebendo tráfego"
	_ = e.apps.SetVisibility(ctx, e.app.ID, apps.VisibilityProtected)
	_ = e.apps.SetPublicationMgmtEnabled(ctx, e.app.ID, true)
	sum := func() string { return e.call("GET", e.path("/publication"), e.admin, "").Body.String() }
	if !strings.Contains(sum(), `"receivingTraffic":false`) {
		t.Fatalf("antes do heartbeat = %s", sum())
	}
	hb := `{"version":3,"hosts":[{"host":"` + appHost + `","lastSeen":"` + time.Now().UTC().Format(time.RFC3339) + `"}]}`
	post := e.raw("POST", "/internal/gateway/heartbeat", func(r *http.Request) { bearer(r); r.Body = http.NoBody })
	if post.Code != http.StatusBadRequest {
		t.Fatalf("heartbeat vazio = %d", post.Code)
	}
	req := httptest.NewRequest("POST", "/internal/gateway/heartbeat", strings.NewReader(hb))
	bearer(req)
	rr = httptest.NewRecorder()
	e.h.ServeHTTP(rr, req)
	if rr.Code != http.StatusNoContent || !strings.Contains(sum(), `"receivingTraffic":true`) {
		t.Fatalf("heartbeat = %d %s", rr.Code, sum())
	}
}

// setEmails põe o app no modo de e-mails específicos com os e-mails dados (sem eles, volta ao modo de áreas).
func (e *pubAPIEnv) setEmails(ctx context.Context, emails ...string) {
	in := appaccess.PolicyInput{Mode: appaccess.ModeAreas, AreaIDs: []string{e.area}}
	if len(emails) > 0 {
		in.Mode, in.Emails = appaccess.ModeEmails, emails
	}
	if err := e.accessSvc.SetPolicy(ctx, e.org, e.adminU, e.app, in); err != nil {
		panic(err)
	}
}

func TestExternalAccessModeTurnsTheGatewayOff(t *testing.T) {
	e := newPubAPIEnv(t)
	e.external = true
	path := e.path("/publication/access")

	got := e.call("GET", path, e.admin, "")
	if got.Code != 200 || !strings.Contains(got.Body.String(), `"external":true`) {
		t.Fatalf("acesso = %d %s", got.Code, got.Body)
	}
	for name, rr := range map[string]*httptest.ResponseRecorder{
		"público": e.call("PUT", path, e.admin, `{"mode":"public","confirm":true,"areaIds":["`+e.area+`"]}`),
		"e-mails": e.call("PUT", path, e.admin, `{"mode":"emails","areaIds":["`+e.area+`"],"emails":["ana@acme.com"]}`),
	} {
		if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "access.external") {
			t.Fatalf("%s = %d %s", name, rr.Code, rr.Body)
		}
	}
	// o app aparece sem gestão de acesso, e não "protegido" por algo que não está no caminho
	_ = e.apps.SetPublicationMgmtEnabled(context.Background(), e.app.ID, true)
	if sum := e.call("GET", e.path("/publication"), e.admin, ""); !strings.Contains(sum.Body.String(), `"visibility":"unmanaged"`) || strings.Contains(sum.Body.String(), `"gateway"`) {
		t.Fatalf("resumo = %s", sum.Body)
	}
	// o gateway (se alguém o subir) não recebe nenhuma rota
	snap := e.raw("GET", "/internal/gateway/snapshot", bearer)
	if snap.Code != 200 || strings.Contains(snap.Body.String(), appHost) {
		t.Fatalf("snapshot = %d %s", snap.Code, snap.Body)
	}
	// o login dos apps não é oferecido a ninguém
	e.external = false
	if rr := e.call("PUT", path, e.admin, `{"mode":"areas","areaIds":["`+e.area+`"]}`); rr.Code != http.StatusNoContent {
		t.Fatalf("voltando ao gateway = %d %s", rr.Code, rr.Body)
	}
}

func TestGatewayStatusFollowsTheEnvironmentConfiguration(t *testing.T) {
	e := newPubAPIEnv(t)
	if rr := e.call("GET", "/api/v1/gateway/status", e.admin, ""); rr.Code != 200 || !strings.Contains(rr.Body.String(), `"enabled":true`) {
		t.Fatalf("com token e chave = %d %s", rr.Code, rr.Body)
	}
	e.access.Token = ""
	if rr := e.call("GET", "/api/v1/gateway/status", e.admin, ""); !strings.Contains(rr.Body.String(), `"enabled":false`) {
		t.Fatalf("sem token = %s", rr.Body)
	}
	if rr := e.call("GET", "/api/v1/gateway/status", e.maria, ""); rr.Code != http.StatusForbidden {
		t.Fatalf("só o admin vê = %d", rr.Code)
	}
}

// "Aberto para o domínio": qualquer pessoa dos domínios do login dos apps entra; quem gere o acesso escolhe, e só com domínios definidos.
func TestAppAccessOpenToTheDomain(t *testing.T) {
	e := newPubAPIEnv(t)
	ctx := context.Background()
	path := e.path("/publication/access")
	area := e.area
	_ = e.apps.SetPublicationMgmtEnabled(ctx, e.app.ID, true)
	body := `{"mode":"domain","areaIds":["` + area + `"]}`

	// sem domínios no login a opção não existe
	if got := e.call("GET", path, e.admin, ""); !strings.Contains(got.Body.String(), `"canDomain":false`) || !strings.Contains(got.Body.String(), `"domains":[]`) {
		t.Fatalf("sem domínios = %d %s", got.Code, got.Body)
	}
	if rr := e.call("PUT", path, e.admin, body); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "access.no_domains") {
		t.Fatalf("domínio sem domínios definidos = %d %s", rr.Code, rr.Body)
	}

	e.domains = []string{"acme.com"}
	if got := e.call("GET", path, e.maria, ""); !strings.Contains(got.Body.String(), `"canDomain":true`) || !strings.Contains(got.Body.String(), `"canPublic":false`) {
		t.Fatalf("o membro liberado escolhe o domínio, mas não o público = %s", got.Body)
	}
	if rr := e.call("PUT", path, e.maria, body); rr.Code != http.StatusNoContent {
		t.Fatalf("membro abrindo para o domínio = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", path, e.maria, `{"mode":"domain","areaIds":["`+area+`","nao-existe"]}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("as regras de área continuam valendo no modo domínio = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", path, e.admin, body); rr.Code != http.StatusNoContent {
		t.Fatalf("admin abrindo para o domínio = %d %s", rr.Code, rr.Body)
	}
	got := e.call("GET", path, e.admin, "")
	if !strings.Contains(got.Body.String(), `"mode":"domain"`) || !strings.Contains(got.Body.String(), `"canDomain":true`) || !strings.Contains(got.Body.String(), `"domains":["acme.com"]`) {
		t.Fatalf("política = %s", got.Body)
	}
	if a, _ := e.apps.Get(ctx, e.org, e.app.ID); a.AccessMode != apps.AccessDomain || a.Visibility != apps.VisibilityProtected {
		t.Fatalf("app = %s/%s", a.AccessMode, a.Visibility)
	}

	// quem é do domínio entra sem estar em área nem na lista; outro domínio e subdomínio não
	if email, _ := e.ticketFrom(t, e.handshake(auth.Identity{Email: "visitante@acme.com", EmailVerified: true}, "/")); email != "visitante@acme.com" {
		t.Fatalf("pessoa do domínio = %s", email)
	}
	e.domains = []string{"acme.com", "filial.com"}
	if rr := e.handshake(auth.Identity{Email: "ana@sub.acme.com", EmailVerified: true}, "/"); !strings.Contains(rr.Header().Get("Location"), "reason=domain") {
		t.Fatalf("subdomínio não vale = %s", rr.Header().Get("Location"))
	}
	e.domains = []string{"acme.com"}

	// o gateway recebe os domínios, além dos admins
	snap := e.raw("GET", "/internal/gateway/snapshot", bearer)
	var s struct {
		Routes map[string]struct {
			Emails, Domains []string
		}
	}
	if snap.Code != 200 || json.Unmarshal(snap.Body.Bytes(), &s) != nil {
		t.Fatalf("snapshot = %d %s", snap.Code, snap.Body)
	}
	if r := s.Routes[appHost]; strings.Join(r.Domains, ",") != "acme.com" || strings.Join(r.Emails, ",") != "admin@acme.com" {
		t.Fatalf("rota = %+v", r)
	}

	// sem domínios no login (apagados depois), o app fica só para o admin
	e.domains = nil
	if rr := e.handshake(auth.Identity{Email: "visitante@acme.com", EmailVerified: true}, "/"); !strings.Contains(rr.Header().Get("Location"), "/apps-auth/denied") {
		t.Fatalf("sem domínios deveria negar = %s", rr.Header().Get("Location"))
	}
	e.domains = []string{"acme.com"}

	// voltar às áreas fecha para quem só era do domínio
	if rr := e.call("PUT", path, e.admin, `{"mode":"areas","areaIds":["`+area+`"]}`); rr.Code != http.StatusNoContent {
		t.Fatalf("voltar a áreas = %d %s", rr.Code, rr.Body)
	}
	if rr := e.handshake(auth.Identity{Email: "visitante@acme.com", EmailVerified: true}, "/"); !strings.Contains(rr.Header().Get("Location"), "/apps-auth/denied") {
		t.Fatalf("depois de voltar a áreas = %s", rr.Header().Get("Location"))
	}
}
