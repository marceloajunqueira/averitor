// Package config lê e valida a configuração de instalação (variáveis de ambiente).
package config

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultWorkspaceImage é a imagem do ambiente de edição quando WORKSPACE_IMAGE não é definida
// (publicada por .github/workflows/workspace-image.yml).
const DefaultWorkspaceImage = "ghcr.io/marceloajunqueira/averitor-workspace:latest"

// Sufixos do nome da imagem dos agentes de conversa (recipes.AgentSpec.ImageSuffix).
const (
	ImageSuffixOpenCode = "-opencode"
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
	// DataHostPathAuto é verdadeiro quando DATA_HOST_PATH não foi definida: o caminho é descoberto pelo
	// próprio contêiner (serve a volumes nomeados, cujo caminho no host não se conhece de antemão).
	DataHostPathAuto    bool
	PublicURL           string
	BasePath            string // caminho de PublicURL, sem barra final; vazio na raiz
	SecretKey           []byte // 32 bytes
	BootstrapAdminEmail string
	WorkspaceUID        int
	DockerHost          string
	WorkspaceImage      string // imagem do ambiente de edição; também usada no contêiner auxiliar do diretório
	// WorkspaceImageOpenCode é a imagem do agente de conversa: a variável de ambiente, se definida,
	// ou a imagem padrão com o sufixo do agente.
	WorkspaceImageOpenCode string
	// EnabledAgents lista (ENABLE_AGENTS, separados por vírgula) os agentes de código ainda em validação que o admin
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

	// Mode é o modo pedido na instalação (AVERITOR_MODE: "standalone", "multi-tenant" ou vazio); o modo gravado em
	// platform.db vale depois da primeira subida (internal/platform.ResolveMode).
	Mode string
	// SuperAdminEmails são os super admins fixos (SUPER_ADMIN_EMAILS, separados por vírgula, em minúsculas).
	SuperAdminEmails []string
	// TenantDomain é o sufixo dos subdomínios dos tenants (TENANT_DOMAIN; padrão: o host de PUBLIC_URL).
	TenantDomain string
	// TenantDBOpen é o máximo de bancos de tenant abertos ao mesmo tempo.
	TenantDBOpen int
	// AIProxyAddr é o endereço de escuta do proxy de IA dos ambientes.
	AIProxyAddr string
	// AIProxyPublicURL é o endereço HTTPS do proxy de IA visto de fora da central; os hosts remotos de ambientes o usam.
	AIProxyPublicURL string
	// Hosts reúne os ajustes dos hosts de ambientes (spec 005); todos têm padrão.
	Hosts HostsConfig
	// AIProxy liga o proxy de IA (AI_PROXY=1): os ambientes que ligam depois recebem uma credencial do proxy no lugar da chave
	// real, e o consumo de IA passa a ser medido. Desligado por padrão: nada muda para quem não o liga.
	AIProxy bool
	// PortalUpstream é o endereço, visto do gateway, do próprio Averitor (PORTAL_UPSTREAM, por exemplo http://averitor:8080). Com ele
	// o snapshot do gateway inclui os hosts da central e dos tenants, e o gateway passa a encaminhá-los; sem ele o proxy do
	// servidor (Traefik/Coolify) deve apontar esses domínios direto para o Averitor.
	PortalUpstream string
	// ServerProtectPercent é o valor inicial do limiar de proteção do servidor, em porcentagem de memória ou disco.
	ServerProtectPercent int
	// PublishedBackupConcurrency é quantos backups de apps publicados (de tenants diferentes) rodam ao mesmo tempo (spec 007).
	PublishedBackupConcurrency int
}

// Modos de instalação.
const (
	ModeStandalone  = "standalone"
	ModeMultiTenant = "multi-tenant"
)

// HostsConfig são os ajustes da verificação de saúde e da reconciliação dos hosts de ambientes.
type HostsConfig struct {
	HealthInterval    time.Duration
	FailThreshold     int
	ReconcileInterval time.Duration
	Workers           int
}

// MinGatewayKeyBytes é o tamanho mínimo de GATEWAY_KEY.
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
		ListenAddr:     get("LISTEN_ADDR", ":8080"),
		DataDir:        get("DATA_DIR", "/data"),
		DockerHost:     get("DOCKER_HOST", "unix:///var/run/docker.sock"),
		WorkspaceImage: get("WORKSPACE_IMAGE", DefaultWorkspaceImage),
	}
	c.DataHostPath = get("DATA_HOST_PATH", c.DataDir)
	c.WorkspaceImageOpenCode = get("WORKSPACE_IMAGE_OPENCODE", AgentImage(c.WorkspaceImage, ImageSuffixOpenCode))
	c.DataHostPathAuto = strings.TrimSpace(getenv("DATA_HOST_PATH")) == ""
	for _, id := range strings.Split(getenv("ENABLE_AGENTS"), ",") {
		if id = strings.TrimSpace(id); id != "" {
			c.EnabledAgents = append(c.EnabledAgents, id)
		}
	}

	c.PublicURL = strings.TrimRight(required("PUBLIC_URL"), "/")
	if u, err := url.Parse(c.PublicURL); err == nil {
		c.BasePath = u.Path // atrás de um proxy que serve o Averitor sob um prefixo (ex.: /proxy/8081)
	}
	if c.PublicURL != "" {
		if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, errors.New("PUBLIC_URL deve ser uma URL http(s) válida"))
		}
	}

	c.BootstrapAdminEmail = strings.ToLower(required("BOOTSTRAP_ADMIN_EMAIL"))
	if c.BootstrapAdminEmail != "" && !strings.Contains(c.BootstrapAdminEmail, "@") {
		errs = append(errs, errors.New("BOOTSTRAP_ADMIN_EMAIL deve ser um e-mail"))
	}

	if raw := required("SECRET_KEY"); raw != "" {
		key, err := decodeKey(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("SECRET_KEY: %w", err))
		}
		c.SecretKey = key
	}

	uid, err := strconv.Atoi(get("WORKSPACE_UID", "1000"))
	if err != nil || uid < 1 {
		errs = append(errs, errors.New("WORKSPACE_UID deve ser um inteiro maior que zero"))
	}
	c.WorkspaceUID = uid

	for k, dst := range map[string]*int{
		"PROVISION_CONCURRENCY": &c.ProvisionConcurrency, "START_CONCURRENCY": &c.StartConcurrency, "STOP_CONCURRENCY": &c.StopConcurrency,
		"DELETE_CONCURRENCY": &c.DeleteConcurrency,
	} {
		def := "4"
		if k == "PROVISION_CONCURRENCY" || k == "DELETE_CONCURRENCY" {
			def = "2"
		}
		n, err := strconv.Atoi(get(k, def))
		if err != nil || n < 1 {
			errs = append(errs, fmt.Errorf("%s deve ser um inteiro maior que zero", k))
		}
		*dst = n
	}

	c.OIDC = OIDC{
		Issuer:       get("OIDC_ISSUER", ""),
		ClientID:     get("OIDC_CLIENT_ID", ""),
		ClientSecret: get("OIDC_CLIENT_SECRET", ""),
	}
	c.BootstrapToken = get("BOOTSTRAP_TOKEN", "")
	switch anyOIDC := c.OIDC.Issuer != "" || c.OIDC.ClientID != "" || c.OIDC.ClientSecret != ""; {
	case anyOIDC:
		for k, v := range map[string]string{
			"OIDC_ISSUER": c.OIDC.Issuer, "OIDC_CLIENT_ID": c.OIDC.ClientID, "OIDC_CLIENT_SECRET": c.OIDC.ClientSecret,
		} {
			if v == "" {
				errs = append(errs, fmt.Errorf("%s é obrigatória quando o login OIDC é configurado", k))
			}
		}
	case c.BootstrapToken == "":
		errs = append(errs, errors.New("defina OIDC_ISSUER, OIDC_CLIENT_ID e OIDC_CLIENT_SECRET, ou BOOTSTRAP_TOKEN para cadastrar o login pela interface"))
	}
	if c.BootstrapToken != "" && len(c.BootstrapToken) < 16 {
		errs = append(errs, errors.New("BOOTSTRAP_TOKEN deve ter ao menos 16 caracteres"))
	}

	c.GatewayToken = get("GATEWAY_TOKEN", "")
	if k := get("GATEWAY_KEY", ""); k != "" {
		c.GatewayKey = []byte(k)
	}
	if c.GatewayToken != "" || len(c.GatewayKey) > 0 {
		if len(c.GatewayToken) < 16 {
			errs = append(errs, errors.New("GATEWAY_TOKEN deve ter ao menos 16 caracteres quando o gateway é configurado"))
		}
		if len(c.GatewayKey) < MinGatewayKeyBytes {
			errs = append(errs, fmt.Errorf("GATEWAY_KEY deve ter ao menos %d bytes quando o gateway é configurado", MinGatewayKeyBytes))
		}
	}

	c.loadPlatform(get, &errs)

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// loadPlatform lê as variáveis da spec 004 (modo, super admins, domínio dos tenants, bancos abertos, proxy de IA).
func (c *Config) loadPlatform(get func(k, def string) string, errs *[]error) {
	switch m := strings.ToLower(get("AVERITOR_MODE", "")); m {
	case "auto": // o compose do Coolify usa "auto" no lugar de em branco (variável em branco o Coolify trata como obrigatória)
	case "", ModeStandalone, ModeMultiTenant:
		c.Mode = m
	default:
		*errs = append(*errs, fmt.Errorf("AVERITOR_MODE deve ser %q ou %q", ModeStandalone, ModeMultiTenant))
	}

	for _, e := range strings.Split(get("SUPER_ADMIN_EMAILS", ""), ",") {
		e = strings.ToLower(strings.TrimSpace(e))
		if e == "" {
			continue
		}
		if !strings.Contains(e, "@") || strings.ContainsAny(e, " \t") {
			*errs = append(*errs, fmt.Errorf("SUPER_ADMIN_EMAILS tem um item que não é e-mail: %q", e))
			continue
		}
		c.SuperAdminEmails = append(c.SuperAdminEmails, e)
	}
	if c.BootstrapAdminEmail != "" {
		c.SuperAdminEmails = prependUnique(c.SuperAdminEmails, c.BootstrapAdminEmail)
	}

	c.TenantDomain = strings.ToLower(strings.TrimPrefix(get("TENANT_DOMAIN", ""), "."))
	if c.TenantDomain == "auto" {
		c.TenantDomain = ""
	}
	if c.TenantDomain == "" {
		if u, err := url.Parse(c.PublicURL); err == nil {
			c.TenantDomain = strings.ToLower(u.Hostname())
		}
	}
	if c.TenantDomain != "" && (strings.ContainsAny(c.TenantDomain, " /:@") || !strings.Contains(c.TenantDomain, ".") && c.TenantDomain != "localhost") {
		*errs = append(*errs, errors.New("TENANT_DOMAIN deve ser um nome de domínio, sem esquema, porta ou caminho"))
	}

	if n, err := strconv.Atoi(get("TENANT_DB_OPEN", "16")); err != nil || n < 2 {
		*errs = append(*errs, errors.New("TENANT_DB_OPEN deve ser um inteiro de pelo menos 2"))
	} else {
		c.TenantDBOpen = n
	}

	if u := strings.TrimRight(get("PORTAL_UPSTREAM", ""), "/"); u != "" {
		if pu, err := url.Parse(u); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
			*errs = append(*errs, errors.New("PORTAL_UPSTREAM deve ser um endereço http:// ou https://"))
		} else {
			c.PortalUpstream = u
		}
	}

	if p, err := strconv.Atoi(get("SERVER_PROTECT_PERCENT", "90")); err != nil || p < 50 || p > 99 {
		*errs = append(*errs, errors.New("SERVER_PROTECT_PERCENT deve ser um inteiro de 50 a 99"))
	} else {
		c.ServerProtectPercent = p
	}

	if n, err := strconv.Atoi(get("PUBLISHED_BACKUP_CONCURRENCY", "1")); err != nil || n < 1 || n > 4 {
		*errs = append(*errs, errors.New("PUBLISHED_BACKUP_CONCURRENCY deve ser um inteiro de 1 a 4"))
	} else {
		c.PublishedBackupConcurrency = n
	}

	switch strings.ToLower(strings.TrimSpace(get("AI_PROXY", ""))) {
	case "", "0", "false", "off", "no", "não":
	case "1", "true", "on", "yes", "sim":
		c.AIProxy = true
	default:
		*errs = append(*errs, errors.New("AI_PROXY deve ser 1 ou 0"))
	}
	c.loadHosts(get, errs)
	c.AIProxyAddr = get("AI_PROXY_ADDR", ":8090")
	if _, port, err := net.SplitHostPort(c.AIProxyAddr); err != nil {
		*errs = append(*errs, errors.New("AI_PROXY_ADDR deve ter o formato host:porta (por exemplo :8090)"))
	} else if _, lport, err := net.SplitHostPort(c.ListenAddr); err == nil && lport == port {
		*errs = append(*errs, errors.New("AI_PROXY_ADDR não pode usar a mesma porta de LISTEN_ADDR"))
	}
}

func prependUnique(list []string, first string) []string {
	out := []string{first}
	seen := map[string]bool{first: true}
	for _, e := range list {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}

// DecodeKey aceita 32 bytes em base64 (padrão) ou 64 caracteres hexadecimais (formato do SECRET_KEY).
func DecodeKey(raw string) ([]byte, error) { return decodeKey(raw) }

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

// loadHosts lê AI_PROXY_PUBLIC_URL e as variáveis HOSTS_* (spec 005), todas opcionais.
func (c *Config) loadHosts(get func(k, def string) string, errs *[]error) {
	if u := strings.TrimRight(get("AI_PROXY_PUBLIC_URL", ""), "/"); u != "" {
		if pu, err := url.Parse(u); err != nil || pu.Scheme != "https" || pu.Host == "" {
			*errs = append(*errs, errors.New("AI_PROXY_PUBLIC_URL deve ser um endereço https://"))
		} else {
			c.AIProxyPublicURL = u
		}
	}
	dur := func(key, def string, min time.Duration) time.Duration {
		d, err := time.ParseDuration(get(key, def))
		if err != nil || d < min {
			*errs = append(*errs, fmt.Errorf("%s deve ser uma duração de pelo menos %s (por exemplo %s)", key, min, def))
			d, _ = time.ParseDuration(def)
		}
		return d
	}
	num := func(key, def string, min int) int {
		n, err := strconv.Atoi(get(key, def))
		if err != nil || n < min {
			*errs = append(*errs, fmt.Errorf("%s deve ser um inteiro de pelo menos %d", key, min))
			n, _ = strconv.Atoi(def)
		}
		return n
	}
	c.Hosts = HostsConfig{
		HealthInterval:    dur("HOSTS_HEALTH_INTERVAL", "30s", 5*time.Second),
		FailThreshold:     num("HOSTS_FAIL_THRESHOLD", "3", 1),
		ReconcileInterval: dur("HOSTS_RECONCILE_INTERVAL", "5m", 30*time.Second),
		Workers:           num("HOSTS_WORKERS", "8", 1),
	}
}
