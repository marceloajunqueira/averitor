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

// DefaultWorkspaceImage é a imagem do ambiente de edição quando AVERITOR_WORKSPACE_IMAGE não é definida
// (publicada por .github/workflows/workspace-image.yml).
const DefaultWorkspaceImage = "ghcr.io/marceloajunqueira/averitor-workspace:latest"

// Sufixos do nome da imagem dos agentes de conversa (recipes.AgentSpec.ImageSuffix).
const (
	ImageSuffixOpenCode  = "-opencode"
	ImageSuffixOpenHands = "-openhands"
)

// AgentImage deriva o nome da imagem de um agente inserindo o sufixo no nome, antes da etiqueta ou do digest:
// ghcr.io/dono/averitor-workspace:latest + -opencode = ghcr.io/dono/averitor-workspace-opencode:latest.
func AgentImage(base, suffix string) string {
	if suffix == "" {
		return base
	}
	start := strings.LastIndex(base, "/") + 1
	if i := strings.IndexAny(base[start:], ":@"); i >= 0 {
		cut := start + i
		return base[:cut] + suffix + base[cut:]
	}
	return base + suffix
}

// Config reúne tudo que é definido na instalação; o restante fica em org_settings.
type Config struct {
	ListenAddr   string
	DataDir      string // caminho do /data visto pelo processo do Averitor
	DataHostPath string // caminho do mesmo /data no host, usado nos bind mounts dos ambientes
	// DataHostPathAuto é verdadeiro quando AVERITOR_DATA_HOST_PATH não foi definida: o caminho é descoberto pelo
	// próprio contêiner (serve a volumes nomeados, cujo caminho no host não se conhece de antemão).
	DataHostPathAuto    bool
	PublicURL           string
	BasePath            string // caminho de PublicURL, sem barra final; vazio na raiz
	SecretKey           []byte // 32 bytes
	BootstrapAdminEmail string
	WorkspaceUID        int
	DockerHost          string
	WorkspaceImage      string // imagem do ambiente de edição; também usada no contêiner auxiliar do diretório
	// WorkspaceImageOpenCode e WorkspaceImageOpenHands são as imagens dos agentes de conversa: a variável de ambiente, se definida,
	// ou a imagem padrão com o sufixo do agente.
	WorkspaceImageOpenCode  string
	WorkspaceImageOpenHands string
	// EnabledAgents lista (AVERITOR_ENABLE_AGENTS, separados por vírgula) os agentes de código ainda em validação que o admin
	// pode escolher nesta instalação, por exemplo "opencode".
	EnabledAgents []string
	OIDC          OIDC
	// Limites de processos pesados ao mesmo tempo; o excedente espera na fila.
	ProvisionConcurrency int // criação de apps (repositório, publicação, imagem)
	StartConcurrency     int // ligar ambientes
	StopConcurrency      int // desligar ambientes
	DeleteConcurrency    int // excluir apps
	// BootstrapToken abre o "primeiro acesso" enquanto não existe nenhum provedor de login: quem o conhece entra como o
	// admin da instalação para cadastrar o login em Integrações. Deixa de valer quando um provedor fica ativo.
	BootstrapToken string
	// GatewayToken (bearer das rotas /internal/gateway/*) e GatewayKey (segredo de ao menos 32 bytes das assinaturas de ticket
	// e cookie) ligam o acesso aos apps publicados; sem eles o fluxo /apps-auth/* e as rotas internas ficam desligados.
	GatewayToken string
	GatewayKey   []byte
}

// MinGatewayKeyBytes é o tamanho mínimo de AVERITOR_GATEWAY_KEY.
const MinGatewayKeyBytes = 32

// GatewayEnabled diz se o acesso aos apps publicados (gateway) está configurado.
func (c *Config) GatewayEnabled() bool {
	return c.GatewayToken != "" && len(c.GatewayKey) >= MinGatewayKeyBytes
}

// ImageForSuffix devolve a imagem padrão do ambiente do agente com o sufixo de imagem informado (vazio = agentes com code-server).
func (c *Config) ImageForSuffix(suffix string) string {
	switch suffix {
	case ImageSuffixOpenCode:
		return c.WorkspaceImageOpenCode
	case ImageSuffixOpenHands:
		return c.WorkspaceImageOpenHands
	}
	return AgentImage(c.WorkspaceImage, suffix)
}

// OIDC é o provedor de login inicial (Conexões `identity` cadastradas depois são adicionais).
type OIDC struct {
	Issuer       string
	ClientID     string
	ClientSecret string
}

// Configured diz se o login inicial foi definido pelas variáveis de ambiente.
func (o OIDC) Configured() bool { return o.Issuer != "" }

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
		ListenAddr:     get("AVERITOR_LISTEN_ADDR", ":8080"),
		DataDir:        get("AVERITOR_DATA_DIR", "/data"),
		DockerHost:     get("AVERITOR_DOCKER_HOST", "unix:///var/run/docker.sock"),
		WorkspaceImage: get("AVERITOR_WORKSPACE_IMAGE", DefaultWorkspaceImage),
	}
	c.DataHostPath = get("AVERITOR_DATA_HOST_PATH", c.DataDir)
	c.WorkspaceImageOpenCode = get("AVERITOR_WORKSPACE_IMAGE_OPENCODE", AgentImage(c.WorkspaceImage, ImageSuffixOpenCode))
	c.WorkspaceImageOpenHands = get("AVERITOR_WORKSPACE_IMAGE_OPENHANDS", AgentImage(c.WorkspaceImage, ImageSuffixOpenHands))
	c.DataHostPathAuto = strings.TrimSpace(getenv("AVERITOR_DATA_HOST_PATH")) == ""
	for _, id := range strings.Split(getenv("AVERITOR_ENABLE_AGENTS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			c.EnabledAgents = append(c.EnabledAgents, id)
		}
	}

	c.PublicURL = strings.TrimRight(required("AVERITOR_PUBLIC_URL"), "/")
	if u, err := url.Parse(c.PublicURL); err == nil {
		c.BasePath = u.Path // atrás de um proxy que serve o Averitor sob um prefixo (ex.: /proxy/8081)
	}
	if c.PublicURL != "" {
		if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, errors.New("AVERITOR_PUBLIC_URL deve ser uma URL http(s) válida"))
		}
	}

	c.BootstrapAdminEmail = strings.ToLower(required("AVERITOR_BOOTSTRAP_ADMIN_EMAIL"))
	if c.BootstrapAdminEmail != "" && !strings.Contains(c.BootstrapAdminEmail, "@") {
		errs = append(errs, errors.New("AVERITOR_BOOTSTRAP_ADMIN_EMAIL deve ser um e-mail"))
	}

	if raw := required("AVERITOR_SECRET_KEY"); raw != "" {
		key, err := decodeKey(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("AVERITOR_SECRET_KEY: %w", err))
		}
		c.SecretKey = key
	}

	uid, err := strconv.Atoi(get("AVERITOR_WORKSPACE_UID", "1000"))
	if err != nil || uid < 1 {
		errs = append(errs, errors.New("AVERITOR_WORKSPACE_UID deve ser um inteiro maior que zero"))
	}
	c.WorkspaceUID = uid

	for k, dst := range map[string]*int{
		"AVERITOR_PROVISION_CONCURRENCY": &c.ProvisionConcurrency, "AVERITOR_START_CONCURRENCY": &c.StartConcurrency, "AVERITOR_STOP_CONCURRENCY": &c.StopConcurrency,
		"AVERITOR_DELETE_CONCURRENCY": &c.DeleteConcurrency,
	} {
		def := "4"
		if k == "AVERITOR_PROVISION_CONCURRENCY" || k == "AVERITOR_DELETE_CONCURRENCY" {
			def = "2"
		}
		n, err := strconv.Atoi(get(k, def))
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("%s deve ser um inteiro maior que zero", k))
		}
		*dst = n
	}

	c.OIDC = OIDC{
		Issuer:       get("AVERITOR_OIDC_ISSUER", ""),
		ClientID:     get("AVERITOR_OIDC_CLIENT_ID", ""),
		ClientSecret: get("AVERITOR_OIDC_CLIENT_SECRET", ""),
	}
	c.BootstrapToken = get("AVERITOR_BOOTSTRAP_TOKEN", "")
	switch anyOIDC := c.OIDC.Issuer != "" || c.OIDC.ClientID != "" || c.OIDC.ClientSecret != ""; {
	case anyOIDC:
		for k, v := range map[string]string{
			"AVERITOR_OIDC_ISSUER": c.OIDC.Issuer, "AVERITOR_OIDC_CLIENT_ID": c.OIDC.ClientID, "AVERITOR_OIDC_CLIENT_SECRET": c.OIDC.ClientSecret,
		} {
			if v == "" {
				errs = append(errs, fmt.Errorf("%s é obrigatória quando o login OIDC é configurado", k))
			}
		}
	case c.BootstrapToken == "":
		errs = append(errs, errors.New("defina AVERITOR_OIDC_ISSUER, AVERITOR_OIDC_CLIENT_ID e AVERITOR_OIDC_CLIENT_SECRET, ou AVERITOR_BOOTSTRAP_TOKEN para cadastrar o login pela interface"))
	}
	if c.BootstrapToken != "" && len(c.BootstrapToken) < 16 {
		errs = append(errs, errors.New("AVERITOR_BOOTSTRAP_TOKEN deve ter ao menos 16 caracteres"))
	}

	c.GatewayToken = get("AVERITOR_GATEWAY_TOKEN", "")
	if k := get("AVERITOR_GATEWAY_KEY", ""); k != "" {
		c.GatewayKey = []byte(k)
	}
	if c.GatewayToken != "" || len(c.GatewayKey) > 0 {
		if len(c.GatewayToken) < 16 {
			errs = append(errs, errors.New("AVERITOR_GATEWAY_TOKEN deve ter ao menos 16 caracteres quando o gateway é configurado"))
		}
		if len(c.GatewayKey) < MinGatewayKeyBytes {
			errs = append(errs, fmt.Errorf("AVERITOR_GATEWAY_KEY deve ter ao menos %d bytes quando o gateway é configurado", MinGatewayKeyBytes))
		}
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
