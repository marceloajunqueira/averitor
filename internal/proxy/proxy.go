// Package proxy entrega o editor de cada app por caminho (/w/{slug}/), com verificação de sessão, de acesso
// à área e do bloqueio do editor. Só o Averitor alcança o contêiner: ele está em uma rede própria por app.
package proxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
)

const activityThrottle = 5 * time.Second

// readyTimeout limita a sonda de prontidão do agente.
const readyTimeout = 2 * time.Second

// defaultReadyPath é o caminho de prontidão do code-server, usado quando o agente do app não é conhecido.
const defaultReadyPath = "/healthz"

// Proxy implementa http.Handler para /w/.
type Proxy struct {
	Apps    *apps.Repo
	Areas   *areas.Repo
	Lock    *workspaces.Lock
	Windows *workspaces.Windows
	// Recipes (opcional) permite achar o agente do app para sondar o caminho de prontidão dele; sem ele vale o do code-server.
	Recipes *recipes.Repo
	// Git, se definido, renova no ambiente o token de git de quem detém o editor (a cada batida da janela).
	Git interface {
		SyncGit(ctx context.Context, orgID string, app *apps.App, u *users.User)
	}
	// Addr devolve host:porta do editor do app na rede do ambiente (docker.Addr).
	Addr func(appID string) string
	// Transport (opcional) devolve o transporte HTTP que alcança o ambiente de um host remoto, pelo agente dele; nil para o servidor local.
	Transport func(appID string) http.RoundTripper
	Now       func() time.Time
	// Base é o prefixo público do Averitor (vazio na raiz); entra nos redirecionamentos para o navegador.
	Base string
	// Secret (a chave mestra) assina os tokens da prévia; vazio gera uma chave aleatória por processo.
	Secret []byte
	// PreviewPort (opcional) acha a porta do app da prévia no ambiente; sem ela (ou com 0), vale a porta da Receita.
	PreviewPort func(ctx context.Context, app *apps.App) int

	mu       sync.Mutex
	lastSeen map[string]time.Time
	keyOnce  sync.Once
	key      []byte
}

func (p *Proxy) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// noteActivity registra atividade do editor no máximo a cada 5 s por pessoa e ambiente.
func (p *Proxy) noteActivity(r *http.Request, wsID, userID string) {
	key := wsID + "/" + userID
	p.mu.Lock()
	if p.lastSeen == nil {
		p.lastSeen = map[string]time.Time{}
	}
	last := p.lastSeen[key]
	ok := p.now().Sub(last) >= activityThrottle
	if ok {
		p.lastSeen[key] = p.now()
	}
	p.mu.Unlock()
	if ok {
		_ = p.Windows.Activity(r.Context(), wsID, userID)
	}
}

func deny(w http.ResponseWriter, status int, code string, params map[string]any) {
	apierr.Write(w, apierr.New(status, code, params))
}

// ServeHTTP trata /w/{slug}[/...].
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/w/")
	slug, sub, hasSlash := strings.Cut(rest, "/")
	if slug == "" {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if token, tail, ok := previewTokenPath(sub); ok {
		p.previewByToken(w, r, slug, token, tail)
		return
	}
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	app, err := p.Apps.GetByName(r.Context(), orgID, slug)
	if err != nil {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if !p.allowed(r, u, app) {
		apierr.Write(w, apierr.Forbidden())
		return
	}
	if !hasSlash { // o editor usa URLs relativas: precisa da barra final
		http.Redirect(w, r, p.Base+"/w/"+slug+"/", http.StatusMovedPermanently)
		return
	}
	ws, err := p.Apps.WorkspaceByApp(r.Context(), app.ID)
	if err != nil {
		apierr.Write(w, apierr.NotFound())
		return
	}

	switch sub {
	case "_heartbeat":
		p.heartbeat(w, r, u, app, ws)
		return
	case "_close":
		p.closeWindow(w, r, u)
		return
	}

	if ws.State != apps.StateRunning {
		deny(w, http.StatusServiceUnavailable, "workspace.not_running", nil)
		return
	}
	holder, err := p.Lock.Current(r.Context(), ws.ID)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	switch {
	case holder == nil:
		deny(w, http.StatusConflict, "workspace.not_open", nil)
		return
	case holder.UserID != u.ID:
		apierr.Write(w, &workspaces.ErrInUse{Holder: *holder})
		return
	}
	if sub == "_ready" {
		p.ready(w, r, app)
		return
	}
	if sub == "preview" {
		http.Redirect(w, r, p.Base+"/w/"+slug+"/preview/", http.StatusMovedPermanently)
		return
	}
	if strings.HasPrefix(sub, "preview/") {
		if isNavigation(r) {
			p.redirectToPreviewToken(w, r, app, u.ID, strings.TrimPrefix(sub, "preview"))
			return
		}
		p.noteActivity(r, ws.ID, u.ID) // toda requisição da prévia conta como atividade, até os arquivos estáticos
		p.preview(w, r, app, slug, "")
		return
	}
	if r.Method != http.MethodGet || sub == "" || !strings.Contains(sub, ".") {
		p.noteActivity(r, ws.ID, u.ID)
	}
	p.forward(app, slug, p.isChatAgent(r.Context(), app)).ServeHTTP(w, r)
}

func (p *Proxy) allowed(r *http.Request, u *users.User, app *apps.App) bool {
	if u.Role == users.RoleAdmin {
		return true
	}
	ok, err := p.Areas.IsMember(r.Context(), app.AreaID, u.ID)
	return err == nil && ok
}

type windowBody struct {
	WindowID string `json:"windowId"`
	Active   bool   `json:"active"`
}

func (p *Proxy) heartbeat(w http.ResponseWriter, r *http.Request, u *users.User, app *apps.App, ws *apps.Workspace) {
	if r.Method != http.MethodPost {
		deny(w, http.StatusMethodNotAllowed, apierr.CodeBadRequest, nil)
		return
	}
	var in windowBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		apierr.Write(w, apierr.BadRequest("", nil))
		return
	}
	st, err := p.Windows.Heartbeat(r.Context(), in.WindowID, u.ID, in.Active)
	if err == workspaces.ErrWindowNotFound {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if err != nil {
		apierr.Write(w, err)
		return
	}
	// além da janela, confere se o bloqueio ainda é da pessoa (por exemplo, liberado pelo admin)
	if st.Open {
		if h, err := p.Lock.Current(r.Context(), ws.ID); err == nil && (h == nil || h.UserID != u.ID) {
			st = workspaces.HeartbeatState{Open: false, Reason: workspaces.ReasonTakeover}
		} else if err == nil && p.Git != nil && ws.State == apps.StateRunning {
			p.Git.SyncGit(r.Context(), u.OrgID, app, u)
		}
	}
	apierr.WriteJSON(w, http.StatusOK, st)
}

func (p *Proxy) closeWindow(w http.ResponseWriter, r *http.Request, u *users.User) {
	var in windowBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil {
		apierr.Write(w, apierr.BadRequest("", nil))
		return
	}
	if err := p.Windows.Close(r.Context(), in.WindowID, u.ID, workspaces.ReasonUser); err != nil && err != workspaces.ErrWindowNotFound {
		apierr.Write(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// forward monta o proxy reverso do app: remove o prefixo, esconde o cookie de sessão do Averitor do editor e
// reescreve redirecionamentos absolutos do editor para dentro do prefixo.
func (p *Proxy) forward(app *apps.App, slug string, chat bool) http.Handler {
	prefix := "/w/" + slug
	target := &url.URL{Scheme: "http", Host: p.Addr(app.ID)}
	rp := &httputil.ReverseProxy{
		Transport: p.transportOf(app.ID),
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, prefix)
			if pr.In.URL.RawPath != "" {
				pr.Out.URL.RawPath = strings.TrimPrefix(pr.In.URL.RawPath, prefix)
			}
			pr.Out.Host = pr.In.Host // o editor compara Origin com Host nos WebSockets
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Prefix", p.Base+prefix)
			stripCookie(pr.Out, auth.CookieName)
			if chat && wantsRewrite(pr.In.Header.Get("Accept")) {
				pr.Out.Header.Set("Accept-Encoding", "identity") // HTML e CSS precisam chegar sem compressão para a reescrita
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
				resp.Header.Set("Location", p.Base+prefix+loc)
			}
			resp.Header.Set("X-Frame-Options", "SAMEORIGIN")
			if chat {
				return rewriteChat(resp, p.Base+prefix, app.ID)
			}
			return nil
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			deny(w, http.StatusBadGateway, "workspace.unreachable", nil)
		},
	}
	return rp
}

// transportOf devolve o transporte do ambiente ou nil (o transporte padrão) quando ele está no servidor local.
func (p *Proxy) transportOf(appID string) http.RoundTripper {
	if p.Transport == nil {
		return nil
	}
	return p.Transport(appID)
}

func stripCookie(r *http.Request, name string) {
	cookies := r.Cookies()
	r.Header.Del("Cookie")
	for _, c := range cookies {
		if c.Name != name {
			r.AddCookie(c)
		}
	}
}

// readyPath diz qual caminho do contêiner mostra que a interface do agente do app está de pé.
func (p *Proxy) readyPath(ctx context.Context, app *apps.App) string {
	if p.Recipes == nil {
		return defaultReadyPath
	}
	ver, err := p.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return defaultReadyPath
	}
	cfg, err := recipes.ParseEditorConfig(ver.EditorConfig)
	if err != nil {
		return defaultReadyPath
	}
	if a, ok := recipes.Agent(cfg.Agent); ok && a.ReadyPath != "" {
		return a.ReadyPath
	}
	return defaultReadyPath
}

// ready responde 200 quando a interface do agente já atende e 503 enquanto não; não conta como atividade da pessoa.
func (p *Proxy) ready(w http.ResponseWriter, r *http.Request, app *apps.App) {
	if r.Method != http.MethodGet {
		deny(w, http.StatusMethodNotAllowed, apierr.CodeBadRequest, nil)
		return
	}
	probe := &http.Client{
		Transport:     p.transportOf(app.ID),
		Timeout:       readyTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, "http://"+p.Addr(app.ID)+p.readyPath(r.Context(), app), nil)
	if err != nil {
		apierr.WriteJSON(w, http.StatusServiceUnavailable, map[string]bool{"ready": false})
		return
	}
	ok := false
	if resp, err := probe.Do(req); err == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
		_ = resp.Body.Close()
		ok = resp.StatusCode >= 200 && resp.StatusCode < 400
	}
	if !ok {
		apierr.WriteJSON(w, http.StatusServiceUnavailable, map[string]bool{"ready": false})
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]bool{"ready": true})
}
