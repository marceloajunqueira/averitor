package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/providers/repo/github"
)

const (
	manifestStateTTL = 15 * time.Minute
	registerScript   = "document.forms[0].submit()"
)

var githubOrgRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)

// newAppName gera "Averitor-xxxxxxxxx": o nome do GitHub App é único em todo o GitHub, e o sufixo aleatório
// permite registrar várias instâncias sem escolher nomes.
func newAppName() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "Averitor-" + string(b)
}

// GitHubAppAPI registra um GitHub App pelo fluxo de manifesto: o admin é levado ao GitHub, confirma, e o
// Averitor recebe as credenciais do App e cria a integração de origem e o login com GitHub (este desligado).
type GitHubAppAPI struct {
	Conns     *connections.Service
	Audit     *audit.Recorder
	Log       *slog.Logger
	PublicURL string // endereço público, já com o prefixo de proxy, sem barra final
	BasePath  string
	MasterKey []byte
	// PublicURLFor e MasterKeyFor valem no lugar de PublicURL e MasterKey quando cada tenant tem endereço e chave próprios.
	PublicURLFor func(ctx context.Context) string
	MasterKeyFor func(ctx context.Context) []byte
	Client       *http.Client
	Now          func() time.Time
	// AfterConnectionCreated roda depois de cadastrar a conexão (semeia a Receita padrão).
	AfterConnectionCreated func(ctx context.Context, orgID string)
}

// Mount registra as rotas.
func (a *GitHubAppAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/github-app/register", g.Admin(http.HandlerFunc(a.register)))
	mux.Handle("GET /api/v1/github-app/callback", g.Admin(http.HandlerFunc(a.callback)))
	mux.Handle("GET /api/v1/github-app/authorized", g.Admin(http.HandlerFunc(a.authorized)))
}

func (a *GitHubAppAPI) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

type manifestState struct {
	Org   string `json:"o"`
	API   string `json:"a"`
	Actor string `json:"u"`
	Exp   int64  `json:"e"`
}

func (a *GitHubAppAPI) publicURL(ctx context.Context) string {
	if a.PublicURLFor != nil {
		return a.PublicURLFor(ctx)
	}
	return a.PublicURL
}

func (a *GitHubAppAPI) mac(ctx context.Context, payload []byte) []byte {
	key := a.MasterKey
	if a.MasterKeyFor != nil {
		key = a.MasterKeyFor(ctx)
	}
	m := hmac.New(sha256.New, append([]byte("averitor/github-app-manifest/"), key...))
	m.Write(payload)
	return m.Sum(nil)
}

func (a *GitHubAppAPI) sign(ctx context.Context, s manifestState) string {
	raw, _ := json.Marshal(s)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(raw) + "." + enc.EncodeToString(a.mac(ctx, raw))
}

func (a *GitHubAppAPI) verify(ctx context.Context, state, actor string) (manifestState, bool) {
	var s manifestState
	p, sig, ok := strings.Cut(state, ".")
	if !ok {
		return s, false
	}
	enc := base64.RawURLEncoding
	raw, err1 := enc.DecodeString(p)
	mac, err2 := enc.DecodeString(sig)
	if err1 != nil || err2 != nil || !hmac.Equal(mac, a.mac(ctx, raw)) || json.Unmarshal(raw, &s) != nil {
		return s, false
	}
	return s, a.now().Unix() < s.Exp && s.Actor == actor
}

func (a *GitHubAppAPI) fail(w http.ResponseWriter, r *http.Request, why string, err error) {
	if a.Log != nil {
		a.Log.Warn("registro do GitHub App falhou", "why", why, "err", err)
	}
	http.Redirect(w, r, a.BasePath+"/admin/integrations?github_app=error", http.StatusFound)
}

// register devolve uma página que envia o manifesto ao GitHub. O envio é feito por esta página, e não pela SPA,
// porque a política de conteúdo da SPA só permite formulários para o próprio Averitor.
func (a *GitHubAppAPI) register(w http.ResponseWriter, r *http.Request) {
	org := r.URL.Query().Get("org")
	api := strings.TrimRight(r.URL.Query().Get("baseUrl"), "/")
	if org != "" && !githubOrgRe.MatchString(org) { // vazio = conta pessoal
		writeErr(w, connections.ErrInvalid)
		return
	}
	if u, err := url.Parse(api); api != "" && (err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "") {
		writeErr(w, connections.ErrInvalid)
		return
	}
	state := a.sign(r.Context(), manifestState{Org: org, API: api, Actor: actorOf(r), Exp: a.now().Add(manifestStateTTL).Unix()})
	base := a.publicURL(r.Context())
	manifest, _ := json.Marshal(github.Manifest(newAppName(), github.ManifestURLs{
		Home:       base,
		Redirect:   base + "/api/v1/github-app/callback",
		Login:      base + "/auth/callback",
		AppsLogin:  base + "/apps-auth/callback",
		Setup:      base + "/admin/integrations?github_installed=1",
		Authorized: base + "/api/v1/github-app/authorized",
	}, org == ""))
	web := github.WebBase(api)
	sum := sha256.Sum256([]byte(registerScript))
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", fmt.Sprintf("default-src 'none'; script-src 'sha256-%s'; form-action %s",
		base64.StdEncoding.EncodeToString(sum[:]), web))
	_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><form method="post" action="%s"><input type="hidden" name="manifest" value="%s"><noscript><button type="submit">GitHub</button></noscript></form><script>%s</script>`,
		html.EscapeString(github.RegistrationURL(web, org, state)), html.EscapeString(string(manifest)), registerScript)
}

func (a *GitHubAppAPI) callback(w http.ResponseWriter, r *http.Request) {
	st, ok := a.verify(r.Context(), r.URL.Query().Get("state"), actorOf(r))
	code := r.URL.Query().Get("code")
	if !ok || code == "" {
		a.fail(w, r, "estado inválido ou vencido", nil)
		return
	}
	creds, err := github.ConvertManifest(r.Context(), a.Client, st.API, code)
	if err != nil {
		a.fail(w, r, "conversão do manifesto", err)
		return
	}
	orgID := orgOf(r)
	appCfg := map[string]any{"authMode": "app", "appId": strconv.FormatInt(creds.ID, 10), "appSlug": creds.Slug}
	secret := creds.PEM
	label := st.Org
	if st.Org != "" {
		appCfg["org"] = st.Org
	} else { // conta pessoal: o servidor ainda precisa da autorização do dono, que chega em /authorized
		secret = github.AppSecret{PEM: creds.PEM, ClientID: creds.ClientID, ClientSecret: creds.ClientSecret}.Encode()
		label = "conta pessoal"
	}
	loginCfg := map[string]any{"clientId": creds.ClientID, "preset": "github", "enabled": false, "allowedEmailDomains": []string{}}
	if st.API != "" {
		appCfg["baseUrl"], loginCfg["baseUrl"] = st.API, st.API
	}
	repo, err := a.create(r.Context(), orgID, connections.KindRepo, "GitHub App ("+label+")", appCfg, secret)
	if err != nil {
		a.fail(w, r, "criar a integração", err)
		return
	}
	a.record(r, repo.ID, map[string]any{"kind": repo.Kind, "provider": repo.Provider, "name": repo.Name, "viaManifest": true})
	if login, err := a.create(r.Context(), orgID, connections.KindIdentity, "Login com GitHub ("+label+")", loginCfg, creds.ClientSecret); err != nil {
		a.fail(w, r, "criar o login com GitHub", err)
		return
	} else {
		a.record(r, login.ID, map[string]any{"kind": login.Kind, "provider": login.Provider, "name": login.Name, "viaManifest": true})
	}
	if a.AfterConnectionCreated != nil {
		a.AfterConnectionCreated(r.Context(), orgID)
	}
	// o App ainda precisa ser instalado na organização
	http.Redirect(w, r, github.InstallURL(github.WebBase(st.API), creds.Slug), http.StatusFound)
}

func (a *GitHubAppAPI) create(ctx context.Context, orgID, kind, name string, cfg map[string]any, secret string) (*connections.Connection, error) {
	raw, _ := json.Marshal(cfg)
	provider := "github"
	taken := map[string]bool{}
	if list, err := a.Conns.List(ctx, orgID, ""); err == nil {
		for _, c := range list {
			taken[c.Name] = true
		}
	}
	unique := name
	for i := 2; taken[unique]; i++ {
		unique = fmt.Sprintf("%s %d", name, i)
	}
	return a.Conns.Create(ctx, orgID, connections.Input{Kind: kind, Provider: provider, Name: unique, Config: raw, Credentials: secret})
}

func (a *GitHubAppAPI) record(r *http.Request, id string, details map[string]any) {
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgOf(r), ActorID: actorOf(r), Action: "connection.create", TargetType: "connection", TargetID: id, Details: details})
	}
}

// authorized fecha o registro em conta pessoal: o GitHub volta aqui, depois da instalação, com o código de
// autorização do dono. O token de usuário obtido é o que cria os repositórios (o de instalação não pode).
func (a *GitHubAppAPI) authorized(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	orgID := orgOf(r)
	list, err := a.Conns.List(r.Context(), orgID, connections.KindRepo)
	if err != nil || code == "" {
		a.fail(w, r, "autorização sem código ou sem integrações", err)
		return
	}
	for _, c := range list {
		var cfg map[string]any
		if json.Unmarshal(c.Config, &cfg) != nil || c.Provider != "github" || cfg["authMode"] != "app" || cfg["org"] != nil || cfg["login"] != nil {
			continue
		}
		raw, err := a.Conns.Credentials(r.Context(), orgID, c.ID)
		if err != nil {
			a.fail(w, r, "ler a credencial", err)
			return
		}
		api, _ := cfg["baseUrl"].(string)
		secret, err := github.AuthorizeUser(r.Context(), a.Client, api, github.ParseSecret(raw), code, a.now())
		if err != nil {
			a.fail(w, r, "trocar o código de autorização", err)
			return
		}
		login, err := github.FetchLogin(r.Context(), a.Client, api, secret.AccessToken)
		if err != nil {
			a.fail(w, r, "ler o dono da conta", err)
			return
		}
		cfg["login"] = login
		if id := r.URL.Query().Get("installation_id"); id != "" {
			cfg["installationId"] = id
		}
		newCfg, _ := json.Marshal(cfg)
		if _, err := a.Conns.Update(r.Context(), orgID, c.ID, connections.Input{Config: newCfg, Credentials: secret.Encode()}); err != nil {
			a.fail(w, r, "gravar a integração", err)
			return
		}
		a.record(r, c.ID, map[string]any{"authorized": true, "login": login})
		http.Redirect(w, r, a.BasePath+"/admin/integrations?github_installed=1", http.StatusFound)
		return
	}
	a.fail(w, r, "nenhuma integração de conta pessoal esperando autorização", nil)
}
