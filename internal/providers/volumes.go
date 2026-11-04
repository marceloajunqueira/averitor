package providers

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// Capacidades opcionais do destino de publicação para o backup e o monitoramento dos apps publicados (spec 007,
// specs/007-published-app-backup/contracts/volume-source.md). O serviço de backup não conhece o Coolify: checa p.(VolumeSource) e
// p.(UsageSource) e, sem elas, o app fica só com as variáveis.

// ErrNotDirectory indica uma montagem que não é pasta (arquivo único montado no app): não entra no backup dos dados.
var ErrNotDirectory = errors.New("a montagem não é uma pasta")

// ErrNotLocal indica que o app não está no servidor onde este Averitor roda (destino remoto ou ainda não publicado).
var ErrNotLocal = errors.New("o app não está neste servidor")

// Tipos de montagem.
const (
	MountVolume = "volume"
	MountBind   = "bind"
)

// Mount é uma montagem persistente do app publicado. Destination (caminho no contêiner) é a chave estável entre recriações do app.
type Mount struct {
	Destination string
	Type        string // MountVolume ou MountBind
	Name        string // nome do volume, quando Type == MountVolume
	Source      string // caminho no servidor, quando Type == MountBind
	ReadOnly    bool
}

// VolumeSource diz onde ficam os dados persistentes de um app no servidor onde este Averitor roda.
type VolumeSource interface {
	// Mounts devolve as montagens persistentes do app; ErrNotLocal quando o app não está neste servidor.
	Mounts(ctx context.Context, app RemoteApp) ([]Mount, error)
}

// Estados de um app publicado vistos pelo monitoramento.
const (
	UsageRunning = "running"
	UsageStopped = "stopped"
	UsageUnknown = "unknown"
)

// UsageSource diz o consumo atual do app publicado neste servidor.
type UsageSource interface {
	// Usage soma os contêineres do app: state é UsageRunning, UsageStopped ou UsageUnknown; memBytes não conta cache e cpuNanos é o
	// uso acumulado de CPU (quem chama calcula a diferença entre amostras). ErrNotLocal quando o app não está neste servidor.
	Usage(ctx context.Context, app RemoteApp) (state string, memBytes, cpuNanos uint64, err error)
}

// ContainerInfo é um contêiner do Docker do servidor onde este Averitor roda.
type ContainerInfo struct {
	ID      string
	Name    string // sem a barra inicial
	Labels  map[string]string
	Running bool
	Mounts  []Mount
}

// ContainerSource é o acesso ao Docker local que os adaptadores usam para achar os contêineres e os volumes de um app publicado
// (docker.Client a implementa, pelo docker-socket-proxy). Nenhum adaptador fala com o Docker por conta própria.
type ContainerSource interface {
	// Containers lista os contêineres (inclusive parados) que têm o rótulo "chave=valor".
	Containers(ctx context.Context, label string) ([]ContainerInfo, error)
	// ContainerStats devolve a memória em uso (sem cache) e a CPU acumulada (ns) de um contêiner em execução.
	ContainerStats(ctx context.Context, id string) (memBytes, cpuNanos uint64, err error)
}

var (
	mountNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
)

// ValidVolumeName confere o nome de um volume: [A-Za-z0-9][A-Za-z0-9._-]{0,127}.
func ValidVolumeName(name string) bool { return mountNameRe.MatchString(name) }

// ValidMountPath confere um caminho de montagem: absoluto, sem ".." nem NUL, no máximo 255 caracteres.
func ValidMountPath(p string) bool {
	if len(p) == 0 || len(p) > 255 || p[0] != '/' || strings.ContainsRune(p, 0) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}
