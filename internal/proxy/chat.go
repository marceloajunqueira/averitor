package proxy

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/recipes"
)

// A interface dos agentes de conversa (OpenCode) assume a raiz do domínio: o HTML aponta para /assets/..., o CSS para
// url(/...) e o script chama a API por caminhos absolutos. Sob /w/{slug}/ o proxy reescreve o HTML e o CSS e injeta o
// script que prefixa as chamadas (decisão do portão G1, research.md). Sem subdomínio por ambiente, o proxy único continua.

//go:embed chatshim.js
var chatShim string

const maxRewriteBody = 8 << 20

var (
	htmlAbsAttr = regexp.MustCompile(`(\s(?:src|href))="/([^/"])`)
	cssAbsURL   = regexp.MustCompile(`url\((['"]?)/([^/'")])`)
	headOpen    = regexp.MustCompile(`(?i)<head[^>]*>`)
)

// isChatAgent diz se o app abre só a interface de conversa de um agente (e não o code-server).
func (p *Proxy) isChatAgent(ctx context.Context, app *apps.App) bool {
	if p.Recipes == nil {
		return false
	}
	ver, err := p.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return false
	}
	cfg, err := recipes.ParseEditorConfig(ver.EditorConfig)
	if err != nil {
		return false
	}
	a, ok := recipes.Agent(cfg.Agent)
	return ok && a.IsChat()
}

func wantsRewrite(accept string) bool {
	return strings.Contains(accept, "text/html") || strings.Contains(accept, "text/css")
}

// readCapped lê a resposta inteira se ela couber em maxRewriteBody; se for maior, devolve whole=false e deixa o corpo
// pronto para seguir sem alteração (o que já foi lido volta para o começo).
func readCapped(resp *http.Response) (raw []byte, whole bool, err error) {
	raw, err = io.ReadAll(io.LimitReader(resp.Body, maxRewriteBody+1))
	if err != nil {
		_ = resp.Body.Close()
		return nil, false, err
	}
	if len(raw) > maxRewriteBody {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), resp.Body), resp.Body}
		return nil, false, nil
	}
	_ = resp.Body.Close()
	return raw, true, nil
}

// rewriteChat ajusta a resposta do agente de conversa para viver sob prefix (por exemplo, /w/orcamento). appID separa o
// armazenamento do navegador (localStorage, sessionStorage, IndexedDB) de cada app, já que todos dividem a origem.
func rewriteChat(resp *http.Response, prefix, appID string) error {
	if resp.Header.Get("Content-Encoding") != "" || resp.StatusCode != http.StatusOK {
		return nil
	}
	ct := resp.Header.Get("Content-Type")
	html, css := strings.HasPrefix(ct, "text/html"), strings.HasPrefix(ct, "text/css")
	if !html && !css {
		return nil
	}
	raw, whole, err := readCapped(resp)
	if err != nil || !whole {
		return err
	}
	body := string(raw)
	switch {
	case html:
		body = htmlAbsAttr.ReplaceAllString(body, `$1="`+prefix+`/$2`)
		ns, err := json.Marshal(appID) // json.Marshal escapa <, > e &: o ID não fecha o <script>
		if err != nil {
			return err
		}
		shim := strings.ReplaceAll(chatShim, "__PREFIX__", prefix)
		shim = "<script>" + strings.ReplaceAll(shim, `"__APP__"`, string(ns)) + "</script>"
		if loc := headOpen.FindStringIndex(body); loc != nil {
			body = body[:loc[1]] + shim + body[loc[1]:]
		} else {
			body = shim + body
		}
		// a política de conteúdo do agente bloqueia o script injetado
		resp.Header.Del("Content-Security-Policy")
	case css:
		body = cssAbsURL.ReplaceAllString(body, `url($1`+prefix+`/$2`)
	}
	resp.Header.Del("Etag")
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	resp.ContentLength = int64(len(body))
	resp.Body = io.NopCloser(strings.NewReader(body))
	return nil
}
