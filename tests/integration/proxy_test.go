package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/proxy"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
)

type proxyEnv struct {
	*wsEnv
	px       *proxy.Proxy
	upstream *httptest.Server
	seen     *http.Request
}

func newProxyEnv(t *testing.T) *proxyEnv {
	t.Helper()
	e := &proxyEnv{wsEnv: newWSEnv(t)}
	e.upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.seen = r.Clone(context.Background())
		switch r.URL.Path {
		case "/redir":
			http.Redirect(w, r, "/login?folder=/home/averitor/orcamento", http.StatusFound)
		case "/ws":
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "sem hijack", 500)
				return
			}
			conn, buf, _ := hj.Hijack()
			defer conn.Close()
			_, _ = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
			_ = buf.Flush()
			line, _ := bufio.NewReader(conn).ReadString('\n')
			_, _ = conn.Write([]byte("eco:" + line))
		default:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("editor:" + r.URL.Path))
		}
	}))
	t.Cleanup(e.upstream.Close)
	e.px = &proxy.Proxy{
		Apps: e.apps, Areas: areas.NewRepo(e.d), Lock: e.lock, Windows: e.win,
		Addr: func(string) string { return strings.TrimPrefix(e.upstream.URL, "http://") },
	}
	return e
}

func (e *proxyEnv) do(u *users.User, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	ctx := orgctx.With(req.Context(), e.org)
	if u != nil {
		ctx = auth.WithUser(ctx, u)
	}
	req = req.WithContext(ctx)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	e.px.ServeHTTP(rr, req)
	return rr
}

func TestProxyServesOnlyTheLockHolderAndStripsPrefix(t *testing.T) {
	e := newProxyEnv(t)
	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	rr := e.do(e.maria, "GET", "/w/orcamento/static/app.js", "",
		&http.Cookie{Name: auth.CookieName, Value: "segredo-da-sessao"}, &http.Cookie{Name: "outro", Value: "1"})
	if rr.Code != 200 || rr.Body.String() != "editor:/static/app.js" {
		t.Fatalf("holder = %d %q", rr.Code, rr.Body)
	}
	if strings.Contains(e.seen.Header.Get("Cookie"), "segredo-da-sessao") || !strings.Contains(e.seen.Header.Get("Cookie"), "outro=1") {
		t.Fatalf("o cookie de sessão do Averitor não pode chegar ao editor: %q", e.seen.Header.Get("Cookie"))
	}
	if e.seen.Header.Get("X-Forwarded-Prefix") != "/w/orcamento" {
		t.Fatalf("prefixo = %q", e.seen.Header.Get("X-Forwarded-Prefix"))
	}

	if rr := e.do(e.maria, "GET", "/w/orcamento", ""); rr.Code != http.StatusMovedPermanently || rr.Header().Get("Location") != "/w/orcamento/" {
		t.Fatalf("barra final = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	if rr := e.do(e.maria, "GET", "/w/orcamento/redir", ""); rr.Header().Get("Location") != "/w/orcamento/login?folder=/home/averitor/orcamento" {
		t.Fatalf("Location reescrito = %q", rr.Header().Get("Location"))
	}
	if rr := e.do(e.maria, "GET", "/w/orcamento/", ""); rr.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Fatal("o editor só pode ser incorporado pelo próprio Averitor")
	}

	// outra pessoa da área: em uso por Maria
	rr = e.do(e.joao, "GET", "/w/orcamento/", "")
	if rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "workspace.in_use") || !strings.Contains(rr.Body.String(), "Maria Silva") {
		t.Fatalf("João = %d %s", rr.Code, rr.Body)
	}
	// fora da área e anônimo
	if rr := e.do(e.out, "GET", "/w/orcamento/", ""); rr.Code != http.StatusForbidden {
		t.Fatalf("fora da área = %d", rr.Code)
	}
	if rr := e.do(nil, "GET", "/w/orcamento/", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("anônimo = %d", rr.Code)
	}
	if rr := e.do(e.maria, "GET", "/w/naoexiste/", ""); rr.Code != http.StatusNotFound {
		t.Fatalf("app inexistente = %d", rr.Code)
	}
	_ = res
}

func TestProxyRequiresOpenEditorAndRunningWorkspace(t *testing.T) {
	e := newProxyEnv(t)
	if rr := e.do(e.maria, "GET", "/w/orcamento/", ""); rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), "workspace.not_running") {
		t.Fatalf("em pausa = %d %s", rr.Code, rr.Body)
	}
	_ = e.apps.SetWorkspaceRuntime(e.ctx, e.ws.ID, apps.StateRunning, "c", "n")
	if rr := e.do(e.maria, "GET", "/w/orcamento/", ""); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "workspace.not_open") {
		t.Fatalf("ligado sem bloqueio = %d %s", rr.Code, rr.Body)
	}
}

func TestProxyHeartbeatReportsReleaseAndCloseStartsGrace(t *testing.T) {
	e := newProxyEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	body, _ := json.Marshal(map[string]any{"windowId": res.WindowID, "active": true})

	rr := e.do(e.maria, "POST", "/w/orcamento/_heartbeat", string(body))
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"open":true`) {
		t.Fatalf("heartbeat = %d %s", rr.Code, rr.Body)
	}
	if rr := e.do(e.joao, "POST", "/w/orcamento/_heartbeat", string(body)); rr.Code != http.StatusNotFound {
		t.Fatalf("heartbeat de outra pessoa = %d", rr.Code)
	}
	if rr := e.do(e.maria, "GET", "/w/orcamento/_heartbeat", ""); rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET no heartbeat = %d", rr.Code)
	}

	if err := e.svc.ReleaseLock(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}
	rr = e.do(e.maria, "POST", "/w/orcamento/_heartbeat", string(body))
	if !strings.Contains(rr.Body.String(), `"open":false`) || !strings.Contains(rr.Body.String(), workspaces.ReasonTakeover) {
		t.Fatalf("aviso de liberação = %s", rr.Body)
	}

	// fechar a janela pelo _close (beacon) inicia a carência de quem abriu
	res2, _ := e.svc.Open(e.ctx, e.admin, e.app.ID)
	cb, _ := json.Marshal(map[string]any{"windowId": res2.WindowID})
	if rr := e.do(e.admin, "POST", "/w/orcamento/_close", string(cb)); rr.Code != http.StatusNoContent {
		t.Fatalf("close = %d %s", rr.Code, rr.Body)
	}
}

func TestProxyHeartbeatSeesLockReleasedByAdmin(t *testing.T) {
	e := newProxyEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	_ = e.lock.Release(e.ctx, e.ws.ID) // liberação sem passar pelo serviço: a janela ainda está marcada como aberta
	body, _ := json.Marshal(map[string]any{"windowId": res.WindowID})
	rr := e.do(e.maria, "POST", "/w/orcamento/_heartbeat", string(body))
	if !strings.Contains(rr.Body.String(), `"open":false`) {
		t.Fatalf("heartbeat após liberação = %s", rr.Body)
	}
}

// Atualização de protocolo (WebSocket do editor): o proxy repassa os bytes nos dois sentidos.
func TestProxyPassesWebSocketUpgrade(t *testing.T) {
	e := newProxyEnv(t)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := auth.WithUser(orgctx.With(r.Context(), e.org), e.maria)
		e.px.ServeHTTP(w, r.WithContext(ctx))
	}))
	defer front.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("GET /w/orcamento/ws HTTP/1.1\r\nHost: averitor.test\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"))
	br := bufio.NewReader(conn)
	status, _ := br.ReadString('\n')
	if !strings.Contains(status, "101") {
		t.Fatalf("status = %q", status)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	_, _ = conn.Write([]byte("oi\n"))
	got, _ := io.ReadAll(io.LimitReader(br, 7))
	if string(got) != "eco:oi\n" {
		t.Fatalf("eco = %q", got)
	}
}
