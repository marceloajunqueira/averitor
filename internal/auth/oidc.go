// Package auth cuida do login OIDC, das sessões por cookie assinado e dos middlewares de perfil.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/craftero/craftero/internal/config"
)

// Identity é o que o Craftero usa do provedor de login.
type Identity struct {
	Subject string
	Email   string
	Name    string
	// EmailVerified diz se o provedor garante que a pessoa controla o e-mail (claim email_verified verdadeiro, ou provedor
	// que não envia a claim mas gerencia os e-mails, como o Microsoft 365 de um tenant).
	EmailVerified bool
	// Token é o token OAuth do login; só vem preenchido quando o provedor foi montado com KeepToken (uso no git por HTTPS).
	Token *oauth2.Token
}

// IdentityProvider isola o provedor de login (Gitea via OIDC na v1; outros depois).
type IdentityProvider interface {
	AuthCodeURL(state, nonce string) string
	Exchange(ctx context.Context, code, nonce string) (Identity, error)
}

// OIDC implementa IdentityProvider com um emissor OIDC padrão.
type OIDC struct {
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	// AssumeVerified trata um e-mail sem a claim email_verified como verificado (Microsoft 365); com a claim, vale o que ela diz.
	AssumeVerified bool
	// KeepToken devolve o token OAuth em Identity.Token (o ambiente de edição o usa no git, em nome da pessoa).
	KeepToken bool
}

// TokenRefresher renova o token OAuth guardado de um login.
type TokenRefresher interface {
	Refresh(ctx context.Context, tok *oauth2.Token) (*oauth2.Token, error)
}

// Refresh troca o refresh token por um access token novo.
func (o *OIDC) Refresh(ctx context.Context, tok *oauth2.Token) (*oauth2.Token, error) {
	return o.oauth.TokenSource(ctx, &oauth2.Token{RefreshToken: tok.RefreshToken}).Token()
}

// NewOIDC descobre o emissor e monta o cliente OAuth2; redirectURL é a URL de callback do Craftero.
func NewOIDC(ctx context.Context, cfg config.OIDC, redirectURL string) (*OIDC, error) {
	provider, err := oidc.NewProvider(ctx, cfg.Issuer)
	if err != nil {
		return nil, fmt.Errorf("descobrir emissor OIDC: %w", err)
	}
	return &OIDC{
		oauth: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Endpoint:     provider.Endpoint(),
			RedirectURL:  redirectURL,
			Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
		},
		verifier: provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}),
	}, nil
}

func (o *OIDC) AuthCodeURL(state, nonce string) string {
	return o.oauth.AuthCodeURL(state, oidc.Nonce(nonce))
}

func (o *OIDC) Exchange(ctx context.Context, code, nonce string) (Identity, error) {
	tok, err := o.oauth.Exchange(ctx, code)
	if err != nil {
		return Identity{}, fmt.Errorf("trocar o código de login: %w", err)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return Identity{}, errors.New("resposta de login sem id_token")
	}
	idt, err := o.verifier.Verify(ctx, raw)
	if err != nil {
		return Identity{}, fmt.Errorf("verificar id_token: %w", err)
	}
	if idt.Nonce != nonce {
		return Identity{}, errors.New("nonce do login não confere")
	}
	var claims struct {
		Email             string `json:"email"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
		EmailVerified     *bool  `json:"email_verified"`
	}
	if err := idt.Claims(&claims); err != nil {
		return Identity{}, err
	}
	if claims.Email == "" {
		return Identity{}, errors.New("o provedor de login não informou o e-mail")
	}
	name := claims.Name
	if name == "" {
		name = claims.PreferredUsername
	}
	verified := claims.EmailVerified != nil && *claims.EmailVerified
	if claims.EmailVerified == nil {
		verified = o.AssumeVerified
	}
	id := Identity{Subject: idt.Subject, Email: claims.Email, Name: name, EmailVerified: verified}
	if o.KeepToken {
		id.Token = tok
	}
	return id, nil
}

// RandomToken gera um valor aleatório seguro em base64 sem padding (para state e nonce).
func RandomToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
