package api

import (
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/averitor/averitor/internal/platform"
)

// HostDispatch escolhe o roteador pela classe do host (spec 004, FR-015): a central responde só no host da central, o tenant
// só nos hosts dele, e qualquer outro host recebe uma página neutra que não revela quais tenants existem. Só é montado no
// modo multi-tenant; o standalone usa o roteador do tenant direto.
type HostDispatch struct {
	Index   *platform.HostIndex
	Central http.Handler
	Tenant  http.Handler
	// Neutral responde hosts desconhecidos e tenants removidos; vazio usa a página padrão.
	Neutral http.Handler
	Log     *slog.Logger
	// Scheme ("https" ou "http") é o esquema público das instalações; atrás de um túnel ou balanceador o Averitor recebe HTTP
	// puro, então o redirecionamento do endereço antigo usa este valor quando o cabeçalho X-Forwarded-Proto não vem.
	Scheme string
}

func (d HostDispatch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
		return
	}
	// o gateway busca o snapshot e envia o heartbeat pelo endereço interno do Averitor (o Host não é o da central); as rotas
	// exigem o bearer do gateway e só existem no roteador da central
	if strings.HasPrefix(r.URL.Path, "/internal/gateway/") && d.Central != nil {
		d.Central.ServeHTTP(w, r)
		return
	}
	class, ref := d.Index.Classify(r.Host)
	switch class {
	case platform.ClassCentral:
		d.Central.ServeHTTP(w, r)
		return
	case platform.ClassTenant:
		switch {
		case ref.State == "removed":
		case ref.Alias && ref.Primary != "" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
			redirectToPrimary(w, r, ref.Primary, d.Scheme)
			return
		case ref.Alias:
			// webhooks e outras chamadas com corpo não seguem redirecionamento: valem no alias, para o mesmo tenant
			if d.Log != nil {
				d.Log.Warn("requisição recebida pelo endereço antigo do tenant; atualize o webhook", "tenant", ref.ID, "path", r.URL.Path)
			}
			d.Tenant.ServeHTTP(w, r)
			return
		default:
			d.Tenant.ServeHTTP(w, r)
			return
		}
	}
	if d.Neutral != nil {
		d.Neutral.ServeHTTP(w, r)
		return
	}
	NeutralPage(w, r)
}

func redirectToPrimary(w http.ResponseWriter, r *http.Request, primary, configured string) {
	scheme := "http"
	if configured == "https" || r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	u := url.URL{Scheme: scheme, Host: primary, Path: r.URL.Path, RawQuery: r.URL.RawQuery}
	http.Redirect(w, r, u.String(), http.StatusPermanentRedirect)
}

// NeutralPage é a resposta de host desconhecido: 404 igual para qualquer host, sem nomes nem pistas.
func NeutralPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte("<!doctype html><meta charset=utf-8><title>" + html.EscapeString("Endereço não encontrado") +
		"</title><p style=\"font:16px sans-serif;margin:3rem auto;max-width:28rem\">Endereço não encontrado.</p>"))
}
