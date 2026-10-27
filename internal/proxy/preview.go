package proxy

import (
	_ "embed"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
)

// previewCSP isola o app da prévia: sem allow-same-origin a página tem origem opaca e não alcança a API do Averitor
// com a sessão da pessoa nem o armazenamento da SPA (FR-022).
const previewCSP = "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads"

// previewShim dá cookie e armazenamento em memória à página da prévia: sem origem (sandbox), ler document.cookie ou
// localStorage lança SecurityError, e apps como o Streamlit deixam de abrir (portão G3, research.md).
//
//go:embed previewshim.js
var previewShim string

// injectHTMLScript põe script no início do <head> de uma resposta HTML sem compressão; as demais passam sem alteração.
func injectHTMLScript(resp *http.Response, script string) error {
	if resp.Header.Get("Content-Encoding") != "" || resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		return nil
	}
	raw, whole, err := readCapped(resp)
	if err != nil || !whole {
		return err
	}
	tag := "<script>" + script + "</script>"
	body := string(raw)
	if loc := headOpen.FindStringIndex(body); loc != nil {
		body = body[:loc[1]] + tag + body[loc[1]:]
	} else {
		body = tag + body
	}
	resp.Header.Del("Etag")
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	resp.ContentLength = int64(len(body))
	resp.Body = io.NopCloser(strings.NewReader(body))
	return nil
}

// preview encaminha /w/{slug}/preview/... para a porta de prévia do app, na rede do ambiente. Com token, o caminho
// público é /w/{slug}/preview/~/{token}/..., e o prefixo inteiro é removido antes de chegar ao app.
func (p *Proxy) preview(w http.ResponseWriter, r *http.Request, app *apps.App, slug, token string) {
	port := 0
	if p.Recipes != nil {
		if ver, err := p.Recipes.GetVersion(r.Context(), app.RecipeVersionID); err == nil {
			port = ver.PreviewPort
		}
	}
	if p.PreviewPort != nil { // a porta do app vence a da Receita (ver workspaces.PreviewPortFor)
		if found := p.PreviewPort(r.Context(), app); found != 0 {
			port = found
		}
	}
	if port == 0 {
		apierr.Write(w, apierr.NotFound())
		return
	}
	prefix := "/w/" + slug + "/preview"
	if token != "" {
		prefix += "/" + previewTokenMark + "/" + token
	}
	host := p.Addr(app.ID)
	if i := strings.LastIndex(host, ":"); i > 0 {
		host = host[:i]
	}
	target := &url.URL{Scheme: "http", Host: host + ":" + strconv.Itoa(port)}
	publicBase := p.Base + prefix
	rp := &httputil.ReverseProxy{
		Transport: p.transportOf(app.ID),
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, prefix)
			if pr.In.URL.RawPath != "" {
				pr.Out.URL.RawPath = strings.TrimPrefix(pr.In.URL.RawPath, prefix)
			}
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
			pr.Out.Header.Set("X-Forwarded-Prefix", publicBase)
			if strings.Contains(pr.In.Header.Get("Accept"), "text/html") {
				pr.Out.Header.Set("Accept-Encoding", "identity") // o HTML precisa chegar sem compressão para receber o script
			}
			stripCookie(pr.Out, auth.CookieName)
			// a página em sandbox envia Origin: null; os apps comparam Origin com Host
			if pr.In.Header.Get("Origin") == "null" {
				scheme := "http"
				if pr.In.TLS != nil || pr.In.Header.Get("X-Forwarded-Proto") == "https" {
					scheme = "https"
				}
				pr.Out.Header.Set("Origin", scheme+"://"+pr.In.Host)
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			h := resp.Header
			h.Set("Content-Security-Policy", previewCSP)
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Access-Control-Allow-Origin", "*")
			h.Del("Access-Control-Allow-Credentials")
			if loc := h.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
				h.Set("Location", publicBase+loc)
			}
			// cookies do app valem só dentro do prefixo da prévia e nunca para o domínio todo
			if set := h.Values("Set-Cookie"); len(set) > 0 {
				h.Del("Set-Cookie")
				for _, raw := range set {
					c, err := http.ParseSetCookie(raw)
					if err != nil {
						continue
					}
					c.Domain = ""
					c.Path = publicBase + "/" + strings.TrimPrefix(c.Path, "/")
					h.Add("Set-Cookie", c.String())
				}
			}
			return injectHTMLScript(resp, previewShim)
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, _ error) {
			// app fora do ar: quem navega volta para a página que explica; failed=1 evita voltar para a prévia em ciclo
			if strings.Contains(req.Header.Get("Accept"), "text/html") {
				http.Redirect(w, req, p.Base+"/preview/"+app.ID+"?failed=1", http.StatusFound)
				return
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r)
}

// redirectToPreviewToken troca a navegação autenticada pelo cookie por um endereço com token (ver previewtoken.go).
func (p *Proxy) redirectToPreviewToken(w http.ResponseWriter, r *http.Request, app *apps.App, userID, tail string) {
	loc := p.Base + "/w/" + app.Name + "/preview/" + previewTokenMark + "/" + p.signPreview(app.ID, userID) + tail
	if r.URL.RawQuery != "" {
		loc += "?" + r.URL.RawQuery
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, loc, http.StatusFound)
}

// previewByToken atende os pedidos da página da prévia, que não levam o cookie de sessão: o token vale só para o app
// dele e enquanto a pessoa que o recebeu ainda segura o editor.
func (p *Proxy) previewByToken(w http.ResponseWriter, r *http.Request, slug, token, tail string) {
	if tail == "/" && !strings.HasSuffix(r.URL.Path, "/") { // os endereços relativos do app precisam da barra final
		http.Redirect(w, r, p.Base+r.URL.Path+"/", http.StatusMovedPermanently)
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
	appID, userID, ok := p.verifyPreview(token)
	if !ok || appID != app.ID {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	ws, err := p.Apps.WorkspaceByApp(r.Context(), app.ID)
	if err != nil {
		apierr.Write(w, apierr.NotFound())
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
	if holder == nil || holder.UserID != userID {
		apierr.Write(w, apierr.Forbidden())
		return
	}
	p.noteActivity(r, ws.ID, userID)
	p.preview(w, r, app, slug, token)
}
