package offsite

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/averitor/averitor/internal/connections"
)

// Source é o que o resolvedor precisa do serviço de conexões.
type Source interface {
	Get(ctx context.Context, orgID, id string) (*connections.Connection, error)
	Credentials(ctx context.Context, orgID, id string) (string, error)
}

// Resolver monta o destino externo a partir de uma conexão de backup.
type Resolver struct{ Conns Source }

// Store devolve o destino da conexão (do tipo backup) da organização.
func (r *Resolver) Store(ctx context.Context, orgID, connID string) (Store, error) {
	c, err := r.Conns.Get(ctx, orgID, connID)
	if err != nil {
		return nil, err
	}
	creds, err := r.Conns.Credentials(ctx, orgID, connID)
	if err != nil {
		return nil, err
	}
	return New(*c, creds)
}

// Name devolve o nome da conexão (para mostrar na tela); vazio se ela não existe mais.
func (r *Resolver) Name(ctx context.Context, orgID, connID string) string {
	if c, err := r.Conns.Get(ctx, orgID, connID); err == nil {
		return c.Name
	}
	return ""
}

// New cria o destino de uma conexão já carregada.
func New(c connections.Connection, credentials string) (Store, error) {
	if c.Kind != connections.KindBackup {
		return nil, fmt.Errorf("a conexão %q não é de backup", c.Name)
	}
	switch c.Provider {
	case "gdrive":
		var cfg struct {
			FolderID string `json:"folderId"`
		}
		_ = json.Unmarshal(c.Config, &cfg)
		if strings.TrimSpace(credentials) == "" {
			return nil, fmt.Errorf("%w: a conexão %q não tem credenciais", ErrCredentials, c.Name)
		}
		return NewDrive(credentials, cfg.FolderID)
	case "s3":
		var cfg struct {
			Endpoint    string `json:"endpoint"`
			Region      string `json:"region"`
			Bucket      string `json:"bucket"`
			Prefix      string `json:"prefix"`
			AccessKeyID string `json:"accessKeyId"`
		}
		_ = json.Unmarshal(c.Config, &cfg)
		return NewS3(cfg.Endpoint, cfg.Region, cfg.Bucket, cfg.Prefix, cfg.AccessKeyID, credentials)
	}
	return nil, fmt.Errorf("provedor de backup %q não está disponível", c.Provider)
}

// Test implementa o teste das conexões de backup (providers.Registry.SetBackupTester).
func Test(ctx context.Context, c connections.Connection, credentials string) error {
	s, err := New(c, credentials)
	if err != nil {
		return err
	}
	return s.Test(ctx)
}
