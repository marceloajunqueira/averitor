// Package config lê e valida a configuração de instalação (variáveis de ambiente).
package config

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// DefaultWorkspaceImage é a imagem do ambiente de edição quando CRAFTERO_WORKSPACE_IMAGE não é definida
// (publicada por .github/workflows/workspace-image.yml).
const DefaultWorkspaceImage = "ghcr.io/marceloajunqueira/craftero-workspace:latest"

// Config reúne tudo que é definido na instalação; o restante fica em org_settings.
type Config struct {
	ListenAddr   string
	DataDir      string // caminho do /data visto pelo processo do Craftero
	DataHostPath string // caminho do mesmo /data no host, usado nos bind mounts dos ambientes
	// DataHostPathAuto é verdadeiro quando CRAFTERO_DATA_HOST_PATH não foi definida: o caminho é descoberto pelo
	// próprio contêiner (serve a volumes nomeados, cujo caminho no host não se conhece de antemão).
	DataHostPathAuto    bool
	PublicURL           string
	BasePath            string // caminho de PublicURL, sem barra final; vazio na raiz
	SecretKey           []byte // 32 bytes
	BootstrapAdminEmail string
	WorkspaceUID        int
	DockerHost          string
	WorkspaceImage      string // imagem do ambiente de edição; também usada no contêiner auxiliar do diretório
	OIDC                OIDC
}

// OIDC é o provedor de login inicial (Conexões `identity` cadastradas depois são adicionais).
type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
}

// Load lê a configuração usando getenv (os.Getenv em produção).
func Load(getenv func(string) string) (*Config, error) {
	var errs []error
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	required := func(k string) string {
		v := get(k, "")
		if v == "" {
			errs = append(errs, fmt.Errorf("%s é obrigatória", k))
		}
		return v
	}

	c := &Config{
		ListenAddr:     get("CRAFTERO_LISTEN_ADDR", ":8080"),
		DataDir:        get("CRAFTERO_DATA_DIR", "/data"),
		DockerHost:     get("CRAFTERO_DOCKER_HOST", "unix:///var/run/docker.sock"),
		WorkspaceImage: get("CRAFTERO_WORKSPACE_IMAGE", DefaultWorkspaceImage),
	}
	c.DataHostPath = get("CRAFTERO_DATA_HOST_PATH", c.DataDir)
	c.DataHostPathAuto = strings.TrimSpace(getenv("CRAFTERO_DATA_HOST_PATH")) == ""

	c.PublicURL = strings.TrimRight(required("CRAFTERO_PUBLIC_URL"), "/")
	if u, err := url.Parse(c.PublicURL); err == nil {
		c.BasePath = u.Path // atrás de um proxy que serve o Craftero sob um prefixo (ex.: /proxy/8081)
	}
	if c.PublicURL != "" {
		if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, errors.New("CRAFTERO_PUBLIC_URL deve ser uma URL http(s) válida"))
		}
	}

	c.BootstrapAdminEmail = strings.ToLower(required("CRAFTERO_BOOTSTRAP_ADMIN_EMAIL"))
	if c.BootstrapAdminEmail != "" && !strings.Contains(c.BootstrapAdminEmail, "@") {
		errs = append(errs, errors.New("CRAFTERO_BOOTSTRAP_ADMIN_EMAIL deve ser um e-mail"))
	}

	if raw := required("CRAFTERO_SECRET_KEY"); raw != "" {
		key, err := decodeKey(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("CRAFTERO_SECRET_KEY: %w", err))
		}
		c.SecretKey = key
	}

	uid, err := strconv.Atoi(get("CRAFTERO_WORKSPACE_UID", "1000"))
	if err != nil || uid < 1 {
		errs = append(errs, errors.New("CRAFTERO_WORKSPACE_UID deve ser um inteiro maior que zero"))
	}
	c.WorkspaceUID = uid

	c.OIDC = OIDC{
		Issuer:       required("CRAFTERO_OIDC_ISSUER"),
		ClientID:     required("CRAFTERO_OIDC_CLIENT_ID"),
		ClientSecret: required("CRAFTERO_OIDC_CLIENT_SECRET"),
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// decodeKey aceita 32 bytes em base64 (padrão) ou 64 caracteres hexadecimais.
func decodeKey(raw string) ([]byte, error) {
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, errors.New("deve ter 32 bytes, em base64 ou hexadecimal")
}
