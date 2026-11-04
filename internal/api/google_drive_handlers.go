package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/connections"
)

const (
	googleStateTTL  = 15 * time.Minute
	googleDriveAuth = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL  = "https://oauth2.googleapis.com/token"
	googleAboutURL  = "https://www.googleapis.com/drive/v3/about?fields=user(emailAddress)"
	googleScope     = "https://www.googleapis.com/auth/drive"
)

// GoogleDriveAPI liga a conexão de backup do Google Drive à conta Google do admin: ele entra com o Google e o Averitor guarda o
// refresh token, sem copiar nada à mão. O cliente OAuth (ID e chave secreta) é o que a pessoa cadastrou na conexão.
type GoogleDriveAPI struct {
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
	// AuthURL, TokenURL e AboutURL trocam os endereços do Google (testes).
	AuthURL, TokenURL, AboutURL string
	// OrgFn, ActorFn, CallbackPath e ReturnPath adaptam o fluxo à central (conexões da plataforma, super admin, outra rota de retorno
	// e outra tela); os padrões são os do portal do tenant.
	OrgFn        func(r *http.Request) string
	ActorFn      func(r *http.Request) string
	CallbackPath string
	ReturnPath   string
}

// Mount registra as rotas do portal do tenant.
func (a *GoogleDriveAPI) Mount(mux *http.ServeMux, g Guards) {
	a.MountWith(mux, g.Admin, "/api/v1/connections/{id}/google/authorize", a.callbackPath())
}

// MountWith registra as rotas atrás do guarda dado (o da central usa o seu).
func (a *GoogleDriveAPI) MountWith(mux *http.ServeMux, guard func(http.Handler) http.Handler, authorizePath, callbackPath string) {
	mux.Handle("GET "+authorizePath, guard(http.HandlerFunc(a.authorize)))
	mux.Handle("GET "+callbackPath, guard(http.HandlerFunc(a.callback)))
}

func (a *GoogleDriveAPI) org(r *http.Request) string {
	if a.OrgFn != nil {
		return a.OrgFn(r)
	}
	return orgOf(r)
}

func (a *GoogleDriveAPI) actor(r *http.Request) string {
	if a.ActorFn != nil {
		return a.ActorFn(r)
	}
	return actorOf(r)
}

func (a *GoogleDriveAPI) callbackPath() string {
	return a.or(a.CallbackPath, "/api/v1/google-drive/callback")
}

func (a *GoogleDriveAPI) returnPath() string { return a.or(a.ReturnPath, "/admin/integrations") }

func (a *GoogleDriveAPI) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *GoogleDriveAPI) or(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

func (a *GoogleDriveAPI) client() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (a *GoogleDriveAPI) publicURL(ctx context.Context) string {
	if a.PublicURLFor != nil {
		return a.PublicURLFor(ctx)
	}
	return a.PublicURL
}

func (a *GoogleDriveAPI) redirectURI(ctx context.Context) string {
	return a.publicURL(ctx) + a.callbackPath()
}

type googleState struct {
	Conn  string `json:"c"`
	Org   string `json:"o"`
	Actor string `json:"u"`
	Exp   int64  `json:"e"`
}

func (a *GoogleDriveAPI) mac(ctx context.Context, payload []byte) []byte {
	key := a.MasterKey
	if a.MasterKeyFor != nil {
		key = a.MasterKeyFor(ctx)
	}
	m := hmac.New(sha256.New, append([]byte("averitor/google-drive-oauth/"), key...))
	m.Write(payload)
	return m.Sum(nil)
}

func (a *GoogleDriveAPI) sign(ctx context.Context, s googleState) string {
	raw, _ := json.Marshal(s)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(raw) + "." + enc.EncodeToString(a.mac(ctx, raw))
}

func (a *GoogleDriveAPI) verify(ctx context.Context, state, actor, org string) (googleState, bool) {
	var s googleState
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
	return s, a.now().Unix() < s.Exp && s.Actor == actor && s.Org == org
}

func (a *GoogleDriveAPI) fail(w http.ResponseWriter, r *http.Request, why string, err error) {
	if a.Log != nil {
		a.Log.Warn("login com o Google (backup) falhou", "why", why, "err", err)
	}
	http.Redirect(w, r, a.BasePath+a.returnPath()+"?google_drive=error", http.StatusFound)
}

// clientOf lê o cliente OAuth da conexão: o ID na configuração e a chave secreta nas credenciais (texto puro antes do primeiro login;
// depois, o JSON com client_id, client_secret e refresh_token).
func (a *GoogleDriveAPI) clientOf(ctx context.Context, orgID string, c *connections.Connection) (clientID, secret string, err error) {
	var cfg struct {
		ClientID string `json:"clientId"`
	}
	_ = json.Unmarshal(c.Config, &cfg)
	clientID = strings.TrimSpace(cfg.ClientID)
	creds, err := a.Conns.Credentials(ctx, orgID, c.ID)
	if err != nil {
		return "", "", err
	}
	creds = strings.TrimSpace(creds)
	var j struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if strings.HasPrefix(creds, "{") && json.Unmarshal([]byte(creds), &j) == nil {
		if j.ClientID != "" {
			clientID = j.ClientID
		}
		return clientID, j.ClientSecret, nil
	}
	return clientID, creds, nil
}

func (a *GoogleDriveAPI) driveConn(r *http.Request, id string) (*connections.Connection, error) {
	c, err := a.Conns.Get(r.Context(), a.org(r), id)
	if err != nil {
		return nil, err
	}
	if c.Kind != connections.KindBackup || c.Provider != "gdrive" {
		return nil, connections.ErrNotFound
	}
	return c, nil
}

// authorize leva o admin à tela de autorização do Google.
func (a *GoogleDriveAPI) authorize(w http.ResponseWriter, r *http.Request) {
	c, err := a.driveConn(r, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	clientID, secret, err := a.clientOf(r.Context(), a.org(r), c)
	if err != nil {
		writeErr(w, err)
		return
	}
	if clientID == "" || secret == "" {
		writeErr(w, &connections.FieldError{Field: "clientId"})
		return
	}
	state := a.sign(r.Context(), googleState{Conn: c.ID, Org: a.org(r), Actor: a.actor(r), Exp: a.now().Add(googleStateTTL).Unix()})
	q := url.Values{
		"client_id": {clientID}, "redirect_uri": {a.redirectURI(r.Context())}, "response_type": {"code"}, "scope": {googleScope},
		// offline + consent: o Google só devolve refresh token na primeira autorização ou quando a tela de consentimento é mostrada de novo
		"access_type": {"offline"}, "prompt": {"consent"}, "state": {state},
	}
	http.Redirect(w, r, a.or(a.AuthURL, googleDriveAuth)+"?"+q.Encode(), http.StatusFound)
}

type googleToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

func (a *GoogleDriveAPI) exchange(ctx context.Context, clientID, secret, code string) (*googleToken, error) {
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID}, "client_secret": {secret},
		"redirect_uri": {a.redirectURI(ctx)},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.or(a.TokenURL, googleTokenURL), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client().Do(req)
	if err != nil {
		return nil, errors.New("o Google não respondeu")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var t googleToken
	_ = json.Unmarshal(raw, &t)
	if resp.StatusCode != http.StatusOK || t.AccessToken == "" {
		why := t.Description
		if why == "" {
			why = t.Error
		}
		return nil, fmt.Errorf("o Google recusou o código (HTTP %d): %s", resp.StatusCode, why)
	}
	return &t, nil
}

// account devolve o e-mail da conta autorizada (só para mostrar na tela); vazio se não der para ler.
func (a *GoogleDriveAPI) account(ctx context.Context, accessToken string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.or(a.AboutURL, googleAboutURL), nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := a.client().Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var out struct {
		User struct {
			Email string `json:"emailAddress"`
		} `json:"user"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	return out.User.Email
}

// callback recebe o código do Google, troca por tokens e grava o refresh token na conexão.
func (a *GoogleDriveAPI) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		a.fail(w, r, "autorização negada", errors.New(e))
		return
	}
	orgID := a.org(r)
	st, ok := a.verify(r.Context(), q.Get("state"), a.actor(r), orgID)
	code := q.Get("code")
	if !ok || code == "" {
		a.fail(w, r, "estado inválido ou vencido", nil)
		return
	}
	c, err := a.driveConn(r, st.Conn)
	if err != nil {
		a.fail(w, r, "conexão não encontrada", err)
		return
	}
	clientID, secret, err := a.clientOf(r.Context(), orgID, c)
	if err != nil || clientID == "" || secret == "" {
		a.fail(w, r, "cliente OAuth ausente", err)
		return
	}
	tok, err := a.exchange(r.Context(), clientID, secret, code)
	if err != nil {
		a.fail(w, r, "trocar o código", err)
		return
	}
	if tok.RefreshToken == "" {
		a.fail(w, r, "o Google não devolveu refresh token (revogue o acesso do app na conta Google e tente de novo)", nil)
		return
	}
	creds, _ := json.Marshal(map[string]string{"client_id": clientID, "client_secret": secret, "refresh_token": tok.RefreshToken})
	if err := a.Conns.SetCredentials(r.Context(), orgID, c.ID, string(creds)); err != nil {
		a.fail(w, r, "gravar as credenciais", err)
		return
	}
	cfg := map[string]any{}
	_ = json.Unmarshal(c.Config, &cfg)
	cfg["connected"] = true
	cfg["account"] = a.account(r.Context(), tok.AccessToken)
	raw, _ := json.Marshal(cfg)
	if _, err := a.Conns.Update(r.Context(), orgID, c.ID, connections.Input{Config: raw}); err != nil {
		a.fail(w, r, "gravar a configuração", err)
		return
	}
	if a.Audit != nil {
		_ = a.Audit.Record(r.Context(), audit.Entry{OrgID: orgID, ActorID: a.actor(r), Action: "connection.update", TargetType: "connection", TargetID: c.ID, Details: map[string]any{"name": c.Name, "googleLogin": true}})
	}
	http.Redirect(w, r, a.BasePath+a.returnPath()+"?google_drive=connected", http.StatusFound)
}
