package api

import (
	"net/http"
	"net/url"
	"strings"
)

// crossOriginWrite diz se o pedido muda estado (ou abre um WebSocket) a partir de outra origem. A prévia do app roda em
// uma janela com origem opaca (CSP sandbox) no mesmo site do Craftero: o navegador envia o cookie de sessão dela, mas
// sempre com "Origin: null". Recusar essa origem nas rotas autenticadas impede que o app aja como a pessoa (FR-022).
// Sem cabeçalho Origin (clientes que não são navegadores) o pedido segue; leituras (GET) não mudam estado.
func crossOriginWrite(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || !guardedPath(r.URL.Path) {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			return false
		}
	}
	u, err := url.Parse(origin)
	return err != nil || !strings.EqualFold(u.Host, r.Host)
}

// guardedPath são as rotas que usam o cookie de sessão. A prévia (/w/{slug}/preview/) recebe os pedidos do próprio app
// com Origin: null e fica de fora; webhooks e o retorno do login não vêm do navegador do Craftero.
func guardedPath(p string) bool {
	switch {
	case strings.HasPrefix(p, "/api/"), strings.HasPrefix(p, "/t/"):
		return true
	case p == "/auth/logout", p == "/auth/setup":
		return true
	case strings.HasPrefix(p, "/w/"):
		_, rest, _ := strings.Cut(strings.TrimPrefix(p, "/w/"), "/")
		return rest != "preview" && !strings.HasPrefix(rest, "preview/")
	}
	return false
}
