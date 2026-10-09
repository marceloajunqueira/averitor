package integration

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/auth"
	"github.com/craftero/craftero/internal/orgctx"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/users"
)

// newPreviewEnv liga o ambiente da Maria e aponta o proxy para um app de prévia de teste.
func newPreviewEnv(t *testing.T, handler http.HandlerFunc) *proxyEnv {
	t.Helper()
	e := newProxyEnv(t)
	app := httptest.NewServer(handler)
	t.Cleanup(app.Close)
	u, _ := url.Parse(app.URL)
	port, _ := strconv.Atoi(u.Port())
	e.px.Recipes = recipes.NewRepo(e.d)
	e.px.Addr = func(string) string { return "127.0.0.1:13337" } // a porta da prévia vem da Receita
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET start_command='streamlit run app.py', preview_port=? WHERE id=?`, port, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestPreviewRouteIsolatesTheApp(t *testing.T) {
	var mu sync.Mutex
	var seen *http.Request
	e := newPreviewEnv(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = r.Clone(r.Context())
		mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "app", Value: "1", Domain: "acme.com", Path: "/"})
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("app:" + r.URL.Path))
	})
	req := func(path string) *httptest.ResponseRecorder {
		return e.do(e.maria, "POST", path, "x=1", &http.Cookie{Name: auth.CookieName, Value: "segredo-da-sessao"}, &http.Cookie{Name: "outro", Value: "1"})
	}
	rr := e.do(e.maria, "GET", "/w/orcamento/preview/dados/x", "")
	if rr.Code != 200 || rr.Body.String() != "app:/dados/x" {
		t.Fatalf("prévia = %d %q", rr.Code, rr.Body)
	}
	h := rr.Header()
	if h.Get("Content-Security-Policy") != "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads" ||
		h.Get("Referrer-Policy") != "no-referrer" || h.Get("Cross-Origin-Opener-Policy") != "same-origin" ||
		h.Get("Access-Control-Allow-Origin") != "*" || h.Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("cabeçalhos de isolamento = %v", h)
	}
	if strings.Contains(h.Get("Content-Security-Policy"), "allow-same-origin") {
		t.Fatal("allow-same-origin anularia o isolamento")
	}
	cookie := h.Get("Set-Cookie")
	if !strings.Contains(cookie, "Path=/w/orcamento/preview/") || strings.Contains(cookie, "Domain") {
		t.Fatalf("cookie do app = %q", cookie)
	}

	rr = req("/w/orcamento/preview/api")
	mu.Lock()
	got := seen
	mu.Unlock()
	if rr.Code != 200 || strings.Contains(got.Header.Get("Cookie"), "segredo-da-sessao") || !strings.Contains(got.Header.Get("Cookie"), "outro=1") {
		t.Fatalf("o cookie de sessão não pode chegar ao app: %q", got.Header.Get("Cookie"))
	}
	// Origin: null vem da página em sandbox
	r := httptest.NewRequest("POST", "/w/orcamento/preview/api", strings.NewReader("x"))
	r.Header.Set("Origin", "null")
	rec := httptest.NewRecorder()
	e.px.ServeHTTP(rec, asMaria(e, r))
	mu.Lock()
	got = seen
	mu.Unlock()
	if got.Header.Get("Origin") != "http://example.com" {
		t.Fatalf("Origin = %q (null deve virar o Host público)", got.Header.Get("Origin"))
	}
	if rr := e.do(e.maria, "GET", "/w/orcamento/preview", ""); rr.Code != http.StatusMovedPermanently || rr.Header().Get("Location") != "/w/orcamento/preview/" {
		t.Fatalf("barra final = %d %s", rr.Code, rr.Header().Get("Location"))
	}
}

func asMaria(e *proxyEnv, r *http.Request) *http.Request {
	return r.WithContext(auth.WithUser(orgctx.With(r.Context(), e.org), e.maria))
}

func TestPreviewRouteChecksAccessLikeTheEditor(t *testing.T) {
	e := newPreviewEnv(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("app")) })
	for _, tc := range []struct {
		name string
		u    *users.User
		code int
	}{{"sem sessão", nil, http.StatusUnauthorized}, {"fora da área", e.out, http.StatusForbidden}, {"outra pessoa da área", e.joao, http.StatusConflict}, {"quem edita", e.maria, http.StatusOK}} {
		if rr := e.do(tc.u, "GET", "/w/orcamento/preview/", ""); rr.Code != tc.code {
			t.Errorf("%s = %d %s", tc.name, rr.Code, rr.Body)
		}
	}
	_ = e.svc.Stop(e.ctx, e.org, "", e.app.ID, "teste")
	if rr := e.do(e.maria, "GET", "/w/orcamento/preview/", ""); rr.Code != http.StatusServiceUnavailable {
		t.Errorf("ambiente parado = %d", rr.Code)
	}
}

func TestPreviewCountsAsActivityEvenForStaticFiles(t *testing.T) {
	e := newPreviewEnv(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("app")) })
	e.px.Now = e.clock
	lastActivity := func() string {
		var s string
		if err := e.d.Read.QueryRow(`SELECT last_activity_at FROM window_sessions WHERE closed_at IS NULL ORDER BY opened_at DESC LIMIT 1`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	wid, err := e.win.Open(e.ctx, e.ws.ID, e.maria.ID, "editor")
	if err != nil || wid == "" {
		t.Fatal(err)
	}
	e.advance(10 * time.Minute)
	if rr := e.do(e.maria, "GET", "/w/orcamento/preview/static/app.js", ""); rr.Code != 200 {
		t.Fatalf("estático = %d", rr.Code)
	}
	want := e.clock().UTC().Format(time.RFC3339Nano)
	if got := lastActivity(); got != want {
		t.Fatalf("atividade = %q, esperava %q (o arquivo estático da prévia conta)", got, want)
	}
}

func TestPreviewWithoutPortIsNotFound(t *testing.T) {
	e := newPreviewEnv(t, func(w http.ResponseWriter, r *http.Request) {})
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET start_command='', preview_port=0 WHERE id=?`, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
	if rr := e.do(e.maria, "GET", "/w/orcamento/preview/", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("sem prévia = %d", rr.Code)
	}
}

func TestPreviewAppDownRedirectsNavigationToThePreviewPage(t *testing.T) {
	e := newPreviewEnv(t, func(w http.ResponseWriter, r *http.Request) {})
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET preview_port=1 WHERE id=?`, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/w/orcamento/preview/", nil)
	r.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()
	e.px.ServeHTTP(rec, asMaria(e, r))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/preview/"+e.app.ID {
		t.Fatalf("app fora do ar = %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestChatAgentInterfaceIsRewrittenUnderThePrefix(t *testing.T) {
	var mu sync.Mutex
	var accepts []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		accepts = append(accepts, r.URL.Path+" "+r.Header.Get("Accept-Encoding"))
		mu.Unlock()
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Security-Policy", "default-src 'self'")
			_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><link rel="icon" href="/favicon.svg"><script type="module" src="/assets/index.js"></script><link rel="stylesheet" href="/assets/index.css"><a href="//cdn.exemplo.com/x">x</a></head><body></body></html>`))
		case "/assets/index.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write([]byte(`@font-face{src:url(/assets/Inter.ttf)} .a{background:url("/img/a.png")} .b{background:url(//cdn/x.png)}`))
		case "/assets/index.js":
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(`fetch("/global/health")`))
		}
	}))
	defer upstream.Close()
	e := newProxyEnv(t)
	e.px.Recipes = recipes.NewRepo(e.d)
	e.px.Addr = func(string) string { return strings.TrimPrefix(upstream.URL, "http://") }
	e.useAgent(t, recipes.AgentOpenCode)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	get := func(path, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept", accept)
		r.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		e.px.ServeHTTP(rec, asMaria(e, r))
		return rec
	}
	page := get("/w/orcamento/", "text/html")
	body := page.Body.String()
	for _, want := range []string{`href="/w/orcamento/favicon.svg"`, `src="/w/orcamento/assets/index.js"`, `href="/w/orcamento/assets/index.css"`, `var P = '/w/orcamento'`, `href="//cdn.exemplo.com/x"`} {
		if !strings.Contains(body, want) {
			t.Errorf("HTML sem %q:\n%s", want, body)
		}
	}
	if strings.Index(body, "<script>") > strings.Index(body, `type="module"`) {
		t.Error("o script injetado precisa vir antes do script do agente")
	}
	if page.Header().Get("Content-Security-Policy") != "" {
		t.Error("a CSP do agente bloquearia o script injetado")
	}
	if got, _ := strconv.Atoi(page.Header().Get("Content-Length")); got != len(body) {
		t.Errorf("Content-Length = %d, corpo = %d", got, len(body))
	}
	css := get("/w/orcamento/assets/index.css", "text/css,*/*").Body.String()
	if !strings.Contains(css, "url(/w/orcamento/assets/Inter.ttf)") || !strings.Contains(css, `url("/w/orcamento/img/a.png")`) || !strings.Contains(css, "url(//cdn/x.png)") {
		t.Errorf("CSS = %s", css)
	}
	if js := get("/w/orcamento/assets/index.js", "*/*").Body.String(); js != `fetch("/global/health")` {
		t.Errorf("o JS passa sem alteração: %s", js)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(accepts) < 2 || !strings.HasSuffix(accepts[0], "identity") || !strings.HasSuffix(accepts[1], "identity") {
		t.Errorf("HTML e CSS precisam ser pedidos sem compressão: %v", accepts)
	}
}

func TestIDEAgentInterfaceIsNotRewritten(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head><script src="/static/a.js"></script></head></html>`))
	}))
	defer upstream.Close()
	e := newProxyEnv(t)
	e.px.Recipes = recipes.NewRepo(e.d)
	e.px.Addr = func(string) string { return strings.TrimPrefix(upstream.URL, "http://") }
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/w/orcamento/", nil)
	r.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	e.px.ServeHTTP(rec, asMaria(e, r))
	if rec.Body.String() != `<html><head><script src="/static/a.js"></script></head></html>` {
		t.Fatalf("o code-server não pode ser reescrito: %s", rec.Body)
	}
}

func TestPreviewHTMLGetsTheSandboxCompatibilityScriptAndNothingElseChanges(t *testing.T) {
	big := strings.Repeat("x", (8<<20)+1024)
	e := newPreviewEnv(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>app</title></head><body>oi</body></html>`))
		case "/grande":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><head></head><body>" + big + "</body></html>"))
		case "/dados":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"a":1}`))
		}
	})
	page := e.do(e.maria, "GET", "/w/orcamento/preview/", "")
	body := page.Body.String()
	if !strings.Contains(body, "Object.defineProperty(Document.prototype, 'cookie'") || strings.Index(body, "<script>") > strings.Index(body, "<title>") {
		t.Fatalf("o script de compatibilidade precisa vir no início do <head>:\n%.300s", body)
	}
	if got, _ := strconv.Atoi(page.Header().Get("Content-Length")); got != len(body) {
		t.Errorf("Content-Length = %d, corpo = %d", got, len(body))
	}
	if json := e.do(e.maria, "GET", "/w/orcamento/preview/dados", ""); json.Body.String() != `{"a":1}` {
		t.Errorf("só o HTML é alterado: %s", json.Body)
	}
	if huge := e.do(e.maria, "GET", "/w/orcamento/preview/grande", ""); huge.Body.Len() != len("<html><head></head><body>")+len(big)+len("</body></html>") || strings.Contains(huge.Body.String()[:200], "defineProperty") {
		t.Errorf("resposta grande precisa passar inteira e sem alteração: %d bytes", huge.Body.Len())
	}
}
