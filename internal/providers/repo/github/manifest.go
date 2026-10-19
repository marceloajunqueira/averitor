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
	"time"
)

const defaultAPI = "https://api.github.com"

// WebBase devolve o endereço do site (github.com ou um GitHub Enterprise) a partir do endereço da API.
func WebBase(apiBase string) string {
	u, err := url.Parse(strings.TrimSpace(apiBase))
	if err != nil || u.Host == "" || strings.EqualFold(u.Host, "api.github.com") {
		return "https://github.com"
	}
	return u.Scheme + "://" + u.Host
}

// APIBase devolve o endereço da API, com o padrão do github.com.
func APIBase(apiBase string) string {
	if b := strings.TrimRight(strings.TrimSpace(apiBase), "/"); b != "" {
		return b
	}
	return defaultAPI
}

// ManifestURLs reúne os endereços do Averitor que o GitHub usa depois do registro do App.
type ManifestURLs struct {
	Home      string // página inicial do App (endereço público do Averitor)
	Redirect  string // para onde o GitHub volta com o código de conversão
	Login     string // retorno do login (/auth/callback)
	AppsLogin string // retorno do login dos apps publicados (/apps-auth/callback)
	Setup     string // para onde o GitHub volta depois de instalar o App (organização)
	// Authorized recebe o código de autorização quando o App é instalado em conta pessoal.
	Authorized string
}

// Manifest monta o manifesto do GitHub App: permissões mínimas e sem webhook próprio. O App é público porque o login com
// o GitHub precisa que qualquer pessoa possa autorizá-lo (num App privado só o dono consegue; os demais recebem 404).
func Manifest(name string, u ManifestURLs, personal bool) map[string]any {
	if len(name) > 34 {
		name = name[:34]
	}
	m := map[string]any{
		"name":            name,
		"url":             u.Home,
		"redirect_url":    u.Redirect,
		"callback_urls":   []string{u.Login, u.AppsLogin},
		"setup_url":       u.Setup,
		"public":          true,
		"hook_attributes": map[string]any{"url": u.Home, "active": false},
		"default_permissions": map[string]string{
			"metadata": "read", "administration": "write", "contents": "write", "repository_hooks": "write", "emails": "read",
		},
		"default_events": []string{},
	}
	if personal {
		// em conta pessoal o token de instalação não cria repositórios: ao instalar, o GitHub pede a autorização do
		// dono e volta ao Authorized com o código; o setup_url é ignorado nesse modo
		m["request_oauth_on_install"] = true
		m["callback_urls"] = []string{u.Authorized, u.Login, u.AppsLogin}
		delete(m, "setup_url")
	}
	return m
}

// RegistrationURL é o endereço que recebe o manifesto (POST) para a organização; state volta no redirecionamento.
func RegistrationURL(web, org, state string) string {
	if org == "" {
		return web + "/settings/apps/new?state=" + url.QueryEscape(state)
	}
	return web + "/organizations/" + url.PathEscape(org) + "/settings/apps/new?state=" + url.QueryEscape(state)
}

// InstallURL abre a instalação do App, que o GitHub exige depois do registro.
func InstallURL(web, slug string) string {
	return web + "/apps/" + url.PathEscape(slug) + "/installations/new"
}

// AppCredentials é o que o GitHub devolve ao converter o manifesto; o segredo e a chave só aparecem desta vez.
type AppCredentials struct {
	ID            int64  `json:"id"`
	Slug          string `json:"slug"`
	Name          string `json:"name"`
	ClientID      string `json:"client_id"`
	ClientSecret  string `json:"client_secret"`
	PEM           string `json:"pem"`
	WebhookSecret string `json:"webhook_secret"`
}

// ConvertManifest troca o código temporário (válido por 1 hora, uma vez) pelas credenciais do App recém-criado.
func ConvertManifest(ctx context.Context, client *http.Client, apiBase, code string) (*AppCredentials, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, APIBase(apiBase)+"/app-manifests/"+url.PathEscape(code)+"/conversions", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("o GitHub não respondeu")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("o GitHub recusou o código do App (status %d)", resp.StatusCode)
	}
	var out AppCredentials
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, errors.New("resposta inesperada do GitHub")
	}
	if out.ID == 0 || out.PEM == "" || out.Slug == "" {
		return nil, errors.New("resposta do GitHub sem os dados do App")
	}
	return &out, nil
}
