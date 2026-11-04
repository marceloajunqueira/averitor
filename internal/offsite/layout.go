package offsite

import (
	"context"
	"errors"
	"io"
)

// Layout de pastas dos backups nos destinos externos (spec 007, FR-025 a FR-027): dentro da pasta (ou prefixo) configurada, os backups dos
// workspaces ficam em workspaces/{app}/ e os dos apps publicados em apps/{app}/; o backup do próprio Averitor continua na raiz. No
// multi-tenant, a raiz de cada tenant é a pasta dele (TenantStandard), com apps/ e workspaces/ dentro.
const (
	SectionApps       = "apps"
	SectionWorkspaces = "workspaces"
	// InstanceFolder é a pasta do backup do próprio Averitor (instancebackup.AppID), que fica na raiz.
	InstanceFolder = "averitor-instance"
)

// ReservedAppID diz se o nome é de uma pasta do layout e, portanto, não pode ser id de app.
func ReservedAppID(id string) bool {
	return id == SectionApps || id == SectionWorkspaces || id == InstanceFolder
}

// Section devolve o destino restrito a uma seção (apps ou workspaces). Quando o destino não sabe se separar, devolve ele mesmo.
func Section(s Store, name string) Store { return Scoped(s, name, name) }

// dual lê os dois layouts enquanto a migração dos backups antigos não terminou (FR-027): as cópias novas vão sempre para o layout novo
// (current), a listagem e a abertura veem as dos dois (o novo primeiro) e apagar tira de onde estiver. Nada some da tela no meio da migração.
type dual struct{ legacy, current Store }

// NewDual junta o layout antigo e o novo de um mesmo destino. Sem layout antigo, devolve só o novo.
func NewDual(legacy, current Store) Store {
	if legacy == nil {
		return current
	}
	return &dual{legacy: legacy, current: current}
}

func (d *dual) Test(ctx context.Context) error { return d.current.Test(ctx) }

func (d *dual) Put(ctx context.Context, appID, name string, size int64, r io.Reader) error {
	return d.current.Put(ctx, appID, name, size, r)
}

// List junta as cópias dos dois layouts sem repetir; só falha se o layout novo falha (o antigo é leitura de apoio). Na raiz do layout
// antigo, as pastas do layout novo e do backup do Averitor não são apps.
func (d *dual) List(ctx context.Context, appID string) ([]Object, error) {
	cur, err := d.current.List(ctx, appID)
	if err != nil {
		return nil, err
	}
	old, oerr := d.legacy.List(ctx, appID)
	if oerr != nil {
		return cur, nil
	}
	seen := make(map[string]bool, len(cur))
	for _, o := range cur {
		seen[o.AppID+"\x00"+o.Name] = true
	}
	for _, o := range old {
		if ReservedAppID(o.AppID) || seen[o.AppID+"\x00"+o.Name] {
			continue
		}
		cur = append(cur, o)
	}
	return cur, nil
}

func (d *dual) Open(ctx context.Context, appID, name string) (io.ReadCloser, error) {
	rc, err := d.current.Open(ctx, appID, name)
	if err == nil || !errors.Is(err, ErrNotFound) {
		return rc, err
	}
	return d.legacy.Open(ctx, appID, name)
}

func (d *dual) Delete(ctx context.Context, appID, name string) error {
	err := d.current.Delete(ctx, appID, name)
	if ReservedAppID(appID) {
		return err
	}
	return errors.Join(err, d.legacy.Delete(ctx, appID, name))
}
