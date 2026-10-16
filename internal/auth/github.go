package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/averitor/averitor/internal/providers/repo/github"
)

// GitHubOAuth é o login com o GitHub (OAuth 2.0, não OIDC) usando o mesmo GitHub App das integrações.
// O e-mail vem de /user/emails e só vale o verificado.
type GitHubOAuth struct {
	oauth  oauth2.Config
	api    string
	client *http.Client
}

// NewGitHubOAuth monta o cliente; apiBase vazio usa o github.com.
func NewGitHubOAuth(clientID, clientSecret, apiBase, redirectURL string) *GitHubOAuth {
	web := github.WebBase(apiBase)
	return &GitHubOAuth{
		oauth: oauth2.Config{
			ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL,
			Endpoint: oauth2.Endpoint{AuthURL: web + "/login/oauth/authorize", TokenURL: web + "/login/oauth/access_token"},
			Scopes:   []string{"user:email"},
		},
		api:    github.APIBase(apiBase),
		client: &http.Client{Timeout: 15 * time.Second},
	}
}

func (g *GitHubOAuth) AuthCodeURL(state, _ string) string { return g.oauth.AuthCodeURL(state) }

func (g *GitHubOAuth) get(ctx context.Context, token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.api+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := g.client.Do(req)
	if err != nil {
		return errors.New("o GitHub não respondeu")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("o GitHub recusou %s (status %d)", path, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

func (g *GitHubOAuth) Exchange(ctx context.Context, code, _ string) (Identity, error) {
	tok, err := g.oauth.Exchange(context.WithValue(ctx, oauth2.HTTPClient, g.client), code)
	if err != nil {
		return Identity{}, fmt.Errorf("trocar o código de login: %w", err)
	}
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := g.get(ctx, tok.AccessToken, "/user", &user); err != nil {
		return Identity{}, err
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := g.get(ctx, tok.AccessToken, "/user/emails", &emails); err != nil {
		return Identity{}, err
	}
	email := ""
	for _, e := range emails {
		if e.Verified && (e.Primary || email == "") {
			email = e.Email
		}
	}
	if email == "" {
		return Identity{}, errors.New("o GitHub não informou um e-mail verificado")
	}
	name := user.Name
	if name == "" {
		name = user.Login
	}
	return Identity{Subject: fmt.Sprint(user.ID), Email: strings.TrimSpace(email), Name: name, EmailVerified: true}, nil
}
