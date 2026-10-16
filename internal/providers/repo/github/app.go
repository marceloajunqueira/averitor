package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/providers"
)

const tokenMargin = time.Minute // renova o token de instalação um pouco antes de vencer

// appAuth autentica como GitHub App: assina um JWT com a chave privada do App e o troca por um token de instalação
// (válido por 1 hora), que fica em cache. Não há token pessoal de ninguém na conexão.
type appAuth struct {
	base           string
	appID          string
	installationID string
	owner          string // organização ou, em conta pessoal, o login do dono
	personal       bool
	key            *rsa.PrivateKey
	now            func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

// parsePrivateKey lê a chave privada do App (PEM em PKCS#1 ou PKCS#8), aceitando quebras de linha escapadas.
func parsePrivateKey(raw string) (*rsa.PrivateKey, error) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), `\n`, "\n")
	block, _ := pem.Decode([]byte(raw))
	if block == nil {
		return nil, errors.New("a chave privada do App não está em formato PEM")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("a chave privada do App não é válida")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("a chave privada do App precisa ser RSA")
	}
	return rk, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// jwt assina o token de 10 minutos que identifica o App perante o GitHub.
func (a *appAuth) jwt() (string, error) {
	now := a.now()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": a.appID})
	signing := b64(header) + "." + b64(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, a.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signing + "." + b64(sig), nil
}

func (a *appAuth) appHTTP() (*providers.HTTP, error) {
	tok, err := a.jwt()
	if err != nil {
		return nil, err
	}
	return providers.NewHTTP(name, a.base, http.Header{
		"Authorization":        []string{"Bearer " + tok},
		"Accept":               []string{"application/vnd.github+json"},
		"X-GitHub-Api-Version": []string{"2022-11-28"},
	}), nil
}

// discoverInstallation acha a instalação do App na organização quando o id não foi informado.
func (a *appAuth) discoverInstallation(ctx context.Context) (string, error) {
	if a.personal && a.owner == "" {
		return "", &providers.Error{Code: providers.CodeCredentialsInvalid, Provider: name, Op: "app_installation", Err: errors.New("o App ainda não foi instalado")}
	}
	h, err := a.appHTTP()
	if err != nil {
		return "", &providers.Error{Code: providers.CodeCredentialsInvalid, Provider: name, Op: "app_installation", Err: err}
	}
	var out struct {
		ID int64 `json:"id"`
	}
	path := "/orgs/" + url.PathEscape(a.owner) + "/installation"
	if a.personal {
		path = "/users/" + url.PathEscape(a.owner) + "/installation"
	}
	if err := h.Expect(ctx, "app_installation", http.MethodGet, path, nil, &out); err != nil {
		return "", err
	}
	return fmt.Sprint(out.ID), nil
}

// ensureInstallation devolve o id da instalação, descobrindo-o na primeira vez; quem chama segura a.mu.
func (a *appAuth) ensureInstallation(ctx context.Context) (string, error) {
	if a.installationID == "" {
		id, err := a.discoverInstallation(ctx)
		if err != nil {
			return "", err
		}
		a.installationID = id
	}
	return a.installationID, nil
}

// installation é ensureInstallation para quem não segura a.mu.
func (a *appAuth) installation(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ensureInstallation(ctx)
}

// Token devolve um token de instalação válido, pedindo um novo quando o atual está para vencer.
func (a *appAuth) Token(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.token != "" && a.now().Add(tokenMargin).Before(a.expires) {
		return a.token, nil
	}
	if _, err := a.ensureInstallation(ctx); err != nil {
		return "", err
	}
	h, err := a.appHTTP()
	if err != nil {
		return "", &providers.Error{Code: providers.CodeCredentialsInvalid, Provider: name, Op: "app_token", Err: err}
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := h.Expect(ctx, "app_token", http.MethodPost, "/app/installations/"+url.PathEscape(a.installationID)+"/access_tokens", nil, &out, http.StatusCreated); err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", &providers.Error{Code: providers.CodeConflict, Provider: name, Op: "app_token", Err: errors.New("resposta sem token")}
	}
	a.token, a.expires = out.Token, out.ExpiresAt
	return a.token, nil
}

// authorization é o valor do cabeçalho Authorization para as chamadas do adaptador.
func (a *appAuth) authorization(ctx context.Context) (string, error) {
	t, err := a.Token(ctx)
	if err != nil {
		return "", err
	}
	return "Bearer " + t, nil
}
