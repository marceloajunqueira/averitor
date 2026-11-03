package wshosts

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/runtime/docker"
)

// TTY é o terminal dentro de um ambiente (docker.TTY no local, WebSocket pelo agente no remoto).
type TTY interface {
	io.ReadWriteCloser
	Resize(ctx context.Context, cols, rows uint) error
}

// HostRuntime são as operações de runtime de um host. docker.Client (pelo adaptador Local) e agentclient.Client as implementam.
type HostRuntime interface {
	Ping(ctx context.Context) error
	Status(ctx context.Context) (*docker.Status, error)

	Start(ctx context.Context, spec docker.StartSpec) (*docker.Started, error)
	Stop(ctx context.Context, appID string) error
	Attach(ctx context.Context, appID string) error
	Reconcile(ctx context.Context) ([]docker.Running, error)

	EnsureDataDir(ctx context.Context, appID string) error
	PrepareWorkdir(ctx context.Context, appID, name string) error
	RemoveDataDir(ctx context.Context, appID string) error

	ExecOutput(ctx context.Context, appID, user string, cmd []string, stdin []byte) (string, error)
	OpenTTY(ctx context.Context, appID string, cmd []string, cols, rows uint) (TTY, error)
	Stats(ctx context.Context, appID string) (*docker.Stats, error)
	DiskUsage(ctx context.Context, appID string) (int64, error)

	CheckImage(ctx context.Context, ref string) error
	RefreshImage(ctx context.Context, ref string) (updated, present bool, err error)

	BackupDataDir(ctx context.Context, appID, name string) error
	RestoreDataDir(ctx context.Context, appID, name string) error
	ListBackups(ctx context.Context, appID string) ([]docker.BackupFile, error)
	StatBackup(ctx context.Context, appID, name string) (docker.BackupFile, error)
	RemoveBackup(ctx context.Context, appID, name string) error
	// OpenBackup e WriteBackup levam o arquivo do backup entre o host e a central (backup externo).
	OpenBackup(ctx context.Context, appID, name string) (io.ReadCloser, error)
	WriteBackup(ctx context.Context, appID, name string, r io.Reader) error
	RemoveAllBackups(ctx context.Context, appID string) error
}

// Transporter é implementado pelo runtime de um host remoto: o transporte HTTP que alcança o editor e a prévia do
// ambiente pelo agente. O local não o implementa (o proxy fala direto pela rede do ambiente).
type Transporter interface {
	Transport(appID string) http.RoundTripper
}

// Mover é implementado pelo runtime que sabe exportar e importar a pasta de um ambiente (docker.Client, pelo agente e local).
type Mover interface {
	ExportData(ctx context.Context, appID string, kind docker.Kind, w io.Writer) error
	// ImportData extrai o fluxo numa pasta de preparo e devolve o que foi extraído; CommitImport a troca pela pasta do app e
	// DiscardImport a apaga. A pasta do app só muda no CommitImport, depois de a central conferir o resultado.
	ImportData(ctx context.Context, appID string, kind docker.Kind, r io.Reader) (*docker.Manifest, error)
	CommitImport(ctx context.Context, appID string, kind docker.Kind) error
	DiscardImport(ctx context.Context, appID string, kind docker.Kind) error
	RemoveDataDir(ctx context.Context, appID string) error
}

// Manifest descreve o conteúdo copiado: arquivos comuns, bytes e o sha256 do fluxo tar.
type Manifest = docker.Manifest

// Erros de host.
var (
	ErrHostUnavailable = errors.New("host.unavailable")
	ErrHostLost        = errors.New("host.lost")
	ErrNoCapacity      = errors.New("host.no_capacity")
)

// HostUnavailableError indica que o host não respondeu: o ambiente aparece como indisponível, nunca como parado.
type HostUnavailableError struct {
	HostID string
	Err    error
}

func (e *HostUnavailableError) Error() string {
	if e.Err != nil {
		return "host de ambientes indisponível: " + e.Err.Error()
	}
	return "host de ambientes indisponível"
}
func (e *HostUnavailableError) Unwrap() error { return e.Err }
func (e *HostUnavailableError) Is(t error) bool {
	return t == ErrHostUnavailable
}

// HostDown diz ao serviço de ambientes que a falha é do host (o ambiente só continua desligado, sem virar erro).
func (e *HostUnavailableError) HostDown() bool { return true }

// DockerUnavailable faz o provisionamento tratar isto como "o servidor de ambientes está fora do ar".
func (e *HostUnavailableError) DockerUnavailable() bool { return true }

func (e *HostUnavailableError) APIError() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, "host.unavailable", nil)
}

// LostError indica que o ambiente está num host declarado perdido.
type LostError struct{ HostID string }

func (e *LostError) Error() string   { return "o host deste ambiente foi declarado perdido" }
func (e *LostError) Is(t error) bool { return t == ErrHostLost }

// HostDown: o host está perdido; o ambiente só continua desligado.
func (e *LostError) HostDown() bool { return true }

// HostLost distingue o host perdido do indisponível (o ambiente aparece como "perdido").
func (e *LostError) HostLost() bool { return true }
func (e *LostError) APIError() *apierr.Error {
	return apierr.New(http.StatusConflict, "host.lost", nil)
}

// NoCapacityError indica que nenhum host serve para colocar o ambiente; o texto para a pessoa é o do limite de ambientes.
type NoCapacityError struct{ Reason string }

func (e *NoCapacityError) Error() string {
	if e.Reason == "" {
		return "nenhum host de ambientes tem capacidade"
	}
	return "nenhum host de ambientes tem capacidade: " + e.Reason
}
func (e *NoCapacityError) Is(t error) bool { return t == ErrNoCapacity }

// NoCapacity permite ao serviço de ambientes reconhecer o erro sem importar este pacote.
func (e *NoCapacityError) NoCapacity() bool { return true }
func (e *NoCapacityError) APIError() *apierr.Error {
	return apierr.New(http.StatusServiceUnavailable, apierr.CodeCapacityFull, nil)
}

// Local adapta o docker.Client do servidor local a HostRuntime (só o terminal muda de tipo de retorno).
type Local struct{ *docker.Client }

// OpenTTY abre o terminal no contêiner local.
func (l Local) OpenTTY(ctx context.Context, appID string, cmd []string, cols, rows uint) (TTY, error) {
	t, err := l.Client.OpenTTY(ctx, appID, cmd, cols, rows)
	if err != nil {
		return nil, err
	}
	return t, nil
}

var _ HostRuntime = Local{}

func transportOf(rt HostRuntime, appID string) http.RoundTripper {
	if t, ok := rt.(Transporter); ok {
		return t.Transport(appID)
	}
	return nil
}
