package gateway

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Server é o gateway: resolve o host, aplica a visibilidade e encaminha ao destino de publicação.
type Server struct {
	Store *Store
	Keys  *Keys
	// ConsoleURL é o endereço público do Averitor (destino do redirecionamento de login).
	ConsoleURL string
	// Secure liga o prefixo __Host- e o atributo Secure do cookie (padrão em produção; só testes sem TLS desligam).
	Secure bool
	// Transport é compartilhado entre os apps (padrão http.DefaultTransport).
	Transport http.RoundTripper
	Log       *slog.Logger
	Now       func() time.Time

	mu      sync.Mutex
	seen    map[string]time.Time // host -> última requisição atendida
	jtis    map[string]time.Time // ticket já usado -> validade
	proxies map[string]*httputil.ReverseProxy
}

const jtiTTL = 2 * time.Minute

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) warn(msg string, args ...any) {
	if s.Log != nil {
		s.Log.Warn(msg, args...)
	}
}

// markSeen registra o host atendido (alimenta o heartbeat).
func (s *Server) markSeen(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]time.Time{}
	}
	s.seen[host] = s.now()
}

// Seen devolve os hosts atendidos desde since.
func (s *Server) Seen(since time.Time) map[string]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]time.Time{}
	for h, t := range s.seen {
		if t.After(since) {
			out[h] = t
		} else {
			delete(s.seen, h)
		}
	}
	return out
}

// useTicket aceita o jti uma só vez em jtiTTL.
func (s *Server) useTicket(jti string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.jtis == nil {
		s.jtis = map[string]time.Time{}
	}
	for k, exp := range s.jtis {
		if now.After(exp) {
			delete(s.jtis, k)
		}
	}
	if _, used := s.jtis[jti]; used {
		return false
	}
	s.jtis[jti] = now.Add(jtiTTL)
	return true
}

func hostOf(r *http.Request) string {
	h := r.Host
	if i := strings.LastIndex(h, ":"); i >= 0 && !strings.Contains(h[i:], "]") {
		if host, _, err := net.SplitHostPort(h); err == nil {
			h = host
		}
	}
	return strings.ToLower(strings.TrimSuffix(h, "."))
}

// ServeHTTP implementa http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := hostOf(r)
	if strings.HasPrefix(r.URL.Path, "/_averitor/") {
		s.reserved(w, r, host)
		return
	}
	if !s.Store.Ready() {
		http.Error(w, "", http.StatusServiceUnavailable)
		return
	}
	route, ok := s.Store.Lookup(host)
	if !ok {
		if portal, isPortal := s.Store.Portal(host); isPortal && portal.Upstream != "" {
			s.forward(w, r, Route{AppID: portal.Kind, Upstream: portal.Upstream}, nil)
			return
		}
		neutral(w)
		return
	}
	if route.Upstream == "" {
		http.Error(w, "", http.StatusNotFound)
		return
	}
	s.markSeen(host)
	if route.Suspended {
		unavailable(w)
		return
	}
	switch route.Visibility {
	case VisibilityPublic:
		s.forward(w, r, route, nil)
	case VisibilityProtected:
		c, err := r.Cookie(CookieName(s.Secure))
		var sess *Session
		if err == nil {
			sess, _ = s.Keys.VerifyCookie(c.Value, host, s.now())
		}
		if sess == nil {
			s.askLogin(w, r, host, route.Console)
			return
		}
		if !s.Store.Allowed(host, sess.Email) {
			s.denied(w, host)
			return
		}
		s.forward(w, r, route, sess)
	default:
		http.Error(w, "", http.StatusNotFound)
	}
}

// identityHeaders são os cabeçalhos de identidade: nenhum valor vindo do cliente chega ao app.
func stripIdentity(h http.Header) {
	for name := range h {
		c := http.CanonicalHeaderKey(name)
		if strings.HasPrefix(c, "X-Averitor-") || strings.HasPrefix(c, "X-Forwarded-User") || strings.HasPrefix(c, "X-Forwarded-Email") ||
			strings.HasPrefix(c, "X-Forwarded-Preferred-Username") || strings.HasPrefix(c, "X-Auth-Request-") {
			delete(h, name)
		}
	}
}

func (s *Server) proxyFor(upstream string) (*httputil.ReverseProxy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.proxies[upstream]; ok {
		return p, nil
	}
	target, err := url.Parse(upstream)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return nil, fmt.Errorf("endereço de destino inválido")
	}
	p := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host // o destino roteia pelo host do app
			stripIdentity(pr.Out.Header)
			dropCookie(pr.Out.Header, CookieName(s.Secure))
			clientIP, _, _ := net.SplitHostPort(pr.In.RemoteAddr)
			xff := append([]string(nil), pr.In.Header.Values("X-Forwarded-For")...)
			if clientIP != "" {
				xff = append(xff, clientIP)
			}
			if len(xff) > 0 {
				pr.Out.Header.Set("X-Forwarded-For", strings.Join(xff, ", "))
			}
			proto := pr.In.Header.Get("X-Forwarded-Proto")
			if proto == "" {
				proto = "http"
				if pr.In.TLS != nil {
					proto = "https"
				}
			}
			pr.Out.Header.Set("X-Forwarded-Proto", proto)
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			if v, ok := pr.In.Context().Value(identityKey{}).(*Session); ok && v != nil {
				pr.Out.Header.Set("X-Averitor-User-Email", headerSafe(v.Email))
				if v.Name != "" {
					pr.Out.Header.Set("X-Averitor-User-Name", headerSafe(v.Name))
				}
				pr.Out.Header.Set("X-Averitor-Gateway", "1")
			}
		},
		Transport: s.Transport,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.warn("falha ao encaminhar ao app", "host", r.Host, "err", err)
			http.Error(w, "", http.StatusBadGateway)
		},
	}
	if s.proxies == nil {
		s.proxies = map[string]*httputil.ReverseProxy{}
	}
	s.proxies[upstream] = p
	return p, nil
}

type identityKey struct{}

// dropCookie tira o cookie de sessão do gateway da requisição ao app: ele só vale para o gateway.
func dropCookie(h http.Header, name string) {
	req := http.Request{Header: h}
	cookies := req.Cookies()
	h.Del("Cookie")
	for _, c := range cookies {
		if c.Name != name {
			req.AddCookie(c)
		}
	}
}

// headerSafe tira quebras de linha e caracteres de controle de um valor de cabeçalho.
func headerSafe(v string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, v)
}

func (s *Server) forward(w http.ResponseWriter, r *http.Request, route Route, sess *Session) {
	p, err := s.proxyFor(route.Upstream)
	if err != nil {
		s.warn("destino do app inválido", "app", route.AppID, "err", err)
		http.Error(w, "", http.StatusBadGateway)
		return
	}
	if sess != nil {
		r = r.WithContext(context.WithValue(r.Context(), identityKey{}, sess))
	}
	p.ServeHTTP(w, r)
}

func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "application/json") || r.Header.Get("X-Requested-With") != ""
}

// loginURL monta o endereço de login do Averitor para o host e o caminho pedidos.
func (s *Server) loginURL(host, rd, console string) (string, error) {
	st, err := s.Keys.SignState(host, rd, s.now())
	if err != nil {
		return "", err
	}
	q := url.Values{"host": {host}, "rd": {SafeRD(rd)}, "st": {st}}
	if console == "" {
		console = s.ConsoleURL
	}
	return strings.TrimRight(console, "/") + "/apps-auth/start?" + q.Encode(), nil
}

func (s *Server) askLogin(w http.ResponseWriter, r *http.Request, host, console string) {
	login, err := s.loginURL(host, r.URL.RequestURI(), console)
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || wantsJSON(r) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"loginUrl": login})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, login, http.StatusFound)
}

// neutral é a resposta de host desconhecido: igual para qualquer host e sem pistas sobre o que existe.
func neutral(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprint(w, `<!doctype html><html lang="pt-BR"><meta charset="utf-8"><title>Endereço não encontrado</title>
<body style="font-family:system-ui,sans-serif;max-width:32rem;margin:15vh auto;padding:0 1rem"><p>Endereço não encontrado.</p></body></html>`)
}

// unavailable é a resposta de app de tenant suspenso.
func unavailable(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
	fmt.Fprint(w, `<!doctype html><html lang="pt-BR"><meta charset="utf-8"><title>Aplicativo indisponível</title>
<body style="font-family:system-ui,sans-serif;max-width:32rem;margin:15vh auto;padding:0 1rem"><h1>Aplicativo indisponível</h1>
<p>Este aplicativo está temporariamente indisponível.</p></body></html>`)
}

func (s *Server) denied(w http.ResponseWriter, host string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, `<!doctype html><html lang="pt-BR"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Acesso negado</title>
<body style="font-family:system-ui,sans-serif;max-width:32rem;margin:15vh auto;padding:0 1rem"><h1>Acesso negado</h1>
<p>Você entrou, mas não tem acesso a <strong>%s</strong>. Peça acesso ao responsável pelo app.</p>
<p><a href="/_averitor/logout">Entrar com outra conta</a></p></body></html>`, html.EscapeString(host))
}

// ---- rotas reservadas ----

func (s *Server) reserved(w http.ResponseWriter, r *http.Request, host string) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case "/_averitor/health":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "version": s.Store.Version()})
	case "/_averitor/logout":
		http.SetCookie(w, s.cookie(host, "", -1))
		w.WriteHeader(http.StatusNoContent)
	case "/_averitor/callback":
		s.callback(w, r, host)
	default:
		http.Error(w, "", http.StatusNotFound)
	}
}

func (s *Server) cookie(host, value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: CookieName(s.Secure), Value: value, Path: "/", HttpOnly: true, Secure: s.Secure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge}
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request, host string) {
	if !s.Store.Ready() {
		http.Error(w, "", http.StatusServiceUnavailable)
		return
	}
	route, ok := s.Store.Lookup(host)
	if !ok || route.Visibility != VisibilityProtected {
		http.Error(w, "", http.StatusNotFound)
		return
	}
	tk, err := s.Keys.VerifyTicket(r.URL.Query().Get("ticket"), host, s.now())
	if err != nil || !s.useTicket(tk.ID) {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	if !s.Store.Allowed(host, tk.Email) {
		s.denied(w, host)
		return
	}
	now := s.now()
	hours := time.Duration(s.Store.SessionHours()) * time.Hour
	value, err := s.Keys.SignCookie(Session{Host: host, Email: tk.Email, Name: tk.Name, IAt: now, Exp: now.Add(hours)})
	if err != nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, s.cookie(host, value, int(hours.Seconds())))
	http.Redirect(w, r, SafeRD(r.URL.Query().Get("rd")), http.StatusFound)
}

// NewJTI gera o identificador de uso único de um ticket.
func NewJTI() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
