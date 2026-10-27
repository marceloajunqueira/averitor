// Package agentwire define o contrato de rede entre a central e o agente de host (specs/005-workspace-hosts/contracts/agent-api.md):
// os tipos trocados, os nomes de cabeçalho e os códigos de erro. Servidor (internal/agent) e cliente (internal/agentclient) o compartilham.
package agentwire

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// Version é a versão do contrato que este binário fala; o agente a informa em /v1/status.
const Version = 1

// Cabeçalhos.
const (
	// HeaderToken leva o token do host nas rotas /web, para não colidir com o Authorization do próprio app do ambiente.
	HeaderToken = "X-Averitor-Token"

	// QueryKind é o parâmetro das rotas de cópia: "data" (padrão) ou "backups".
	QueryKind = "kind"
	// FeatureCopyKind é a capacidade de copiar a pasta de backups (kind=backups); a central a exige para mover um tenant.
	FeatureCopyKind = "copy-kind"
)

// Códigos de erro devolvidos em ErrorBody.Code.
const (
	CodeBadRequest        = "bad_request"
	CodeUnauthorized      = "unauthorized"
	CodeNotFound          = "not_found"
	CodeDockerUnavailable = "docker_unavailable"
	CodeStartFailed       = "start_failed"
	CodeTooManyAttempts   = "too_many_attempts"
	CodeInternal          = "internal"
	CodeConflict          = "conflict"
	CodeImageUnavailable  = "image_unavailable"
	CodeCommandFailed     = "command_failed"
)

// ErrorBody é o corpo de toda resposta de erro.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// ExitCode e Log acompanham CodeStartFailed (o ambiente encerrou logo ao iniciar).
	ExitCode int    `json:"exitCode,omitempty"`
	Log      string `json:"log,omitempty"`
}

// Status é GET /v1/status.
type Status struct {
	AgentVersion  string   `json:"agentVersion"`
	APIVersion    int      `json:"apiVersion"`
	DockerVersion string   `json:"dockerVersion"`
	DockerID      string   `json:"dockerId"`
	Arch          string   `json:"arch"`
	MemTotal      int64    `json:"memTotal"`
	MemAvailable  int64    `json:"memAvailable"`
	DiskTotal     int64    `json:"diskTotal"`
	DiskFree      int64    `json:"diskFree"`
	EnvMemUsed    int64    `json:"envMemUsed"`
	CPUs          int      `json:"cpus"`       // 0 = agente antigo ou leitura indisponível
	CPUPercent    float64  `json:"cpuPercent"` // uso médio da CPU do servidor desde a verificação anterior
	ImageRef      string   `json:"imageRef"`
	ImageDigest   string   `json:"imageDigest"`
	DockerOK      bool     `json:"dockerOk"`
	AIForward     bool     `json:"aiForward"` // o agente tem AI_UPSTREAM e atende o proxy de IA dentro das redes dos ambientes
	Features      []string `json:"features"`
}

// File é um arquivo entregue ao ambiente (Data viaja em base64 pelo JSON).
type File struct {
	Name          string `json:"name"`
	Data          []byte `json:"data"`
	Mode          uint32 `json:"mode"`
	ContainerPath string `json:"containerPath"`
}

// Cache pede uma pasta de cache do host.
type Cache struct {
	Kind          string `json:"kind"`
	Key           string `json:"key"`
	ContainerPath string `json:"containerPath"`
	EnvVar        string `json:"envVar,omitempty"`
}

// StartRequest é POST /v1/apps/{id}/start.
type StartRequest struct {
	OrgID    string   `json:"orgId"`
	Image    string   `json:"image"`
	Env      []string `json:"env"`
	Files    []File   `json:"files"`
	Caches   []Cache  `json:"caches"`
	MemoryB  int64    `json:"memoryB"`
	NanoCPUs int64    `json:"nanoCpus"`
	Cmd      []string `json:"cmd,omitempty"`
}

// Started é a resposta do start.
type Started struct {
	ContainerID string `json:"containerId"`
	Network     string `json:"network"`
	Addr        string `json:"addr"`
}

// NameBody leva um nome simples (pasta do app, backup).
type NameBody struct {
	Name string `json:"name"`
}

// ExecRequest é POST /v1/apps/{id}/exec.
type ExecRequest struct {
	User  string   `json:"user"`
	Cmd   []string `json:"cmd"`
	Stdin []byte   `json:"stdin,omitempty"`
}

// ExecResponse devolve a saída mesmo quando o comando falha (Error preenchido).
type ExecResponse struct {
	Output string `json:"output"`
	Error  string `json:"error,omitempty"`
	// NotRunning diz que o ambiente não está ligado (exec impossível).
	NotRunning bool `json:"notRunning,omitempty"`
}

// StatsResponse é GET /v1/apps/{id}/stats.
type StatsResponse struct {
	MemBytes uint64 `json:"memBytes"`
	CPUNanos uint64 `json:"cpuNanos"`
}

// DiskResponse é GET /v1/apps/{id}/disk.
type DiskResponse struct {
	Bytes int64 `json:"bytes"`
}

// Container é um item de GET /v1/containers.
type Container struct {
	AppID       string `json:"appId"`
	ContainerID string `json:"containerId"`
	Running     bool   `json:"running"`
}

// ImageRequest é POST /v1/images/refresh e /v1/images/check.
type ImageRequest struct {
	Ref string `json:"ref"`
}

// ImageResponse é a resposta de refresh.
type ImageResponse struct {
	Updated bool `json:"updated"`
	Present bool `json:"present"`
}

// Backup é um arquivo da pasta de backups do app.
type Backup struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// ResizeBody é o quadro de texto do terminal: {"type":"resize","cols":N,"rows":N}.
type ResizeBody struct {
	Type string `json:"type"`
	Cols uint   `json:"cols"`
	Rows uint   `json:"rows"`
}

// Manifest é a resposta de PUT /v1/apps/{id}/import: o que de fato foi extraído e conferido no destino.
type Manifest struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

// CodeOriginForbidden é o código do 403 que o agente devolve a uma origem fora de AGENT_ALLOW_CIDR (antes de olhar o token).
const CodeOriginForbidden = "origin_forbidden"

// ErrOriginForbidden: o agente recusou a origem da central; é erro de configuração (AGENT_ALLOW_CIDR), não de token.
var ErrOriginForbidden = errors.New("o agente recusou a origem da central (confira AGENT_ALLOW_CIDR no agente)")

// MaxAllowedOrigins é quantos itens cabem em AGENT_ALLOW_CIDR.
const MaxAllowedOrigins = 16

// ParseAllow lê a lista de origens autorizadas (IPs ou CIDRs separados por vírgula, sem espaços internos). Vazio = sem restrição.
func ParseAllow(s string) ([]netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	items := strings.Split(s, ",")
	if len(items) > MaxAllowedOrigins {
		return nil, fmt.Errorf("no máximo %d origens", MaxAllowedOrigins)
	}
	out := make([]netip.Prefix, 0, len(items))
	for _, raw := range items {
		it := strings.TrimSpace(raw)
		if it == "" || strings.ContainsAny(it, " \t") {
			return nil, fmt.Errorf("origem inválida %q", raw)
		}
		if p, err := netip.ParsePrefix(it); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(it)
		if err != nil {
			return nil, fmt.Errorf("origem inválida %q: use um IP ou um CIDR", raw)
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

// NormalizeAllow valida e devolve a forma canônica (itens separados por vírgula, sem espaços).
func NormalizeAllow(s string) (string, error) {
	ps, err := ParseAllow(s)
	if err != nil {
		return "", err
	}
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = p.String()
	}
	return strings.Join(parts, ","), nil
}
