package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/providers"
)

// AppSecret é a credencial de uma conexão GitHub App. Em organizações basta a chave privada (texto PEM puro).
// Em conta pessoal o GitHub não deixa o token de instalação criar repositórios; por isso a credencial é um JSON
// que também guarda o segredo do cliente e o token de usuário do App (expira em 8 horas e é renovado sozinho).
type AppSecret struct {
	PEM          string    `json:"pem"`
	ClientID     string    `json:"clientId,omitempty"`
	ClientSecret string    `json:"clientSecret,omitempty"`
	AccessToken  string    `json:"accessToken,omitempty"`
	ExpiresAt    time.Time `json:"expiresAt,omitempty"`
	RefreshToken string    `json:"refreshToken,omitempty"`
}

// ParseSecret lê a credencial: JSON (conta pessoal) ou a chave privada em PEM (organização).
func ParseSecret(raw string) AppSecret {
	raw = strings.TrimSpace(raw)
	var s AppSecret
	if strings.HasPrefix(raw, "{") && json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	return AppSecret{PEM: raw}
}

// Encode devolve a credencial como o servidor a grava.
func (s AppSecret) Encode() string {
	if s.ClientID == "" && s.RefreshToken == "" && s.AccessToken == "" {
		return s.PEM
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// userTokens é a resposta do GitHub ao trocar o código de autorização ou o token de renovação.
type userTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Error        string `json:"error"`
}

func requestUserTokens(ctx context.Context, client *http.Client, web string, form url.Values) (*userTokens, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, web+"/login/oauth/access_token", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, &providers.Error{Code: providers.CodeUnreachable, Provider: name, Op: "user_token"}
	}
	defer resp.Body.Close()
	var out userTokens
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
		return nil, &providers.Error{Code: providers.CodeCredentialsInvalid, Provider: name, Op: "user_token"}
	}
	if out.Error != "" || out.AccessToken == "" {
		return nil, &providers.Error{Code: providers.CodeCredentialsInvalid, Provider: name, Op: "user_token", Err: errors.New(out.Error)}
	}
	return &out, nil
}

// AuthorizeUser troca o código do retorno da instalação do App pelo primeiro token de usuário (com o de renovação).
func AuthorizeUser(ctx context.Context, client *http.Client, apiBase string, s AppSecret, code string, now time.Time) (AppSecret, error) {
	tok, err := requestUserTokens(ctx, client, WebBase(apiBase), url.Values{
		"client_id": {s.ClientID}, "client_secret": {s.ClientSecret}, "code": {code},
	})
	if err != nil {
		return s, err
	}
	return s.withTokens(tok, now), nil
}

func (s AppSecret) withTokens(t *userTokens, now time.Time) AppSecret {
	s.AccessToken, s.RefreshToken = t.AccessToken, t.RefreshToken
	if t.ExpiresIn > 0 {
		s.ExpiresAt = now.Add(time.Duration(t.ExpiresIn) * time.Second)
	} else {
		s.ExpiresAt = time.Time{}
	}
	return s
}

// refreshLocks serializa a renovação por conexão: o token de renovação vale uma vez só, e cada chamada ao registro
// cria um adaptador novo.
var refreshLocks sync.Map

// userAuth entrega o token de usuário do App, renovando-o e gravando o par novo quando está para vencer.
type userAuth struct {
	id      string
	api     string
	secret  AppSecret
	reload  func(ctx context.Context) (string, error)
	persist func(ctx context.Context, credentials string) error
	client  *http.Client
	now     func() time.Time
}

func (u *userAuth) Token(ctx context.Context) (string, error) {
	mu, _ := refreshLocks.LoadOrStore(u.id, &sync.Mutex{})
	m := mu.(*sync.Mutex)
	m.Lock()
	defer m.Unlock()
	if u.reload != nil { // outro adaptador pode ter renovado enquanto este esperava
		if raw, err := u.reload(ctx); err == nil {
			u.secret = ParseSecret(raw)
		}
	}
	s := u.secret
	if s.AccessToken != "" && (s.ExpiresAt.IsZero() || u.now().Add(tokenMargin).Before(s.ExpiresAt)) {
		return s.AccessToken, nil
	}
	if s.RefreshToken == "" {
		return "", &providers.Error{Code: providers.CodeCredentialsInvalid, Provider: name, Op: "user_token", Err: errors.New("o App ainda não foi autorizado")}
	}
	tok, err := requestUserTokens(ctx, u.client, WebBase(u.api), url.Values{
		"client_id": {s.ClientID}, "client_secret": {s.ClientSecret}, "grant_type": {"refresh_token"}, "refresh_token": {s.RefreshToken},
	})
	if err != nil {
		return "", err
	}
	u.secret = s.withTokens(tok, u.now())
	if u.persist != nil {
		if err := u.persist(ctx, u.secret.Encode()); err != nil {
			return "", fmt.Errorf("gravar o token renovado do GitHub: %w", err)
		}
	}
	return u.secret.AccessToken, nil
}

func (u *userAuth) authorization(ctx context.Context) (string, error) {
	t, err := u.Token(ctx)
	if err != nil {
		return "", err
	}
	return "Bearer " + t, nil
}

// FetchLogin devolve o login do dono de um token de usuário.
func FetchLogin(ctx context.Context, client *http.Client, apiBase, token string) (string, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, APIBase(apiBase)+"/user", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("o GitHub não respondeu")
	}
	defer resp.Body.Close()
	var me struct {
		Login string `json:"login"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&me) != nil || me.Login == "" {
		return "", fmt.Errorf("o GitHub recusou o token de usuário (status %d)", resp.StatusCode)
	}
	return me.Login, nil
}
