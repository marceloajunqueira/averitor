// Package tenantlife liga o ciclo de vida de um tenant (suspender, reativar, remover) às partes que executam o trabalho: a
// fila, os ambientes de edição e o destino de publicação. Só o modo multi-tenant usa este pacote.
package tenantlife

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/jobs"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/publications"
)

// Stopper desliga um ambiente de edição (workspaces.Service.RequestStop).
type Stopper interface {
	RequestStop(ctx context.Context, orgID, actorID, appID, reason string) error
}

// Env reúne as dependências; todas são acessadas no contexto do tenant (o chamador passa o ctx com o tenant).
type Env struct {
	Queue      *jobs.Queue
	Apps       *apps.Repo
	Workspaces Stopper
	Resolver   *publications.Resolver
	// Gate (opcional) impede religar o app publicado que passou do limite de volumes ao retomar o tenant (spec 007); ele fica parado e a
	// retomada segue com os outros.
	Gate publications.VolumeGate
	// DataDir é a pasta de dados; os diretórios dos apps ficam em <DataDir>/workspaces/<appId>.
	DataDir string
	// Remove (opcional) apaga a pasta, os backups e a colocação de um ambiente no host onde ele vive (spec 005). Um host fora do
	// ar devolve erro e a remoção do tenant fica pendente (estado "removendo") até ele voltar; num host perdido não há o que apagar.
	Remove func(ctx context.Context, appID string) error
	// Seed semeia o que um tenant novo precisa (Receita padrão).
	Seed func(ctx context.Context, tenantID string) error
}

// Hooks devolve os ganchos do ciclo de vida para platform.Tenants.
func (e *Env) Hooks() platform.Hooks {
	return platform.Hooks{Seed: e.Seed, Suspend: e.suspend, StopApps: e.stopApps, StartApps: e.startApps, RemoveData: e.removeData}
}

func (e *Env) suspend(ctx context.Context, tenantID string) error {
	return e.StopTenantEnvs(ctx, tenantID, "tenant_suspended")
}

// StopTenantEnvs cancela a fila do tenant e desliga os ambientes ligados, iniciando ou com erro; um ambiente que não desliga não
// impede os outros. Serve à suspensão e à movimentação do tenant para outro servidor (reason "tenant_moving").
func (e *Env) StopTenantEnvs(ctx context.Context, tenantID, reason string) error {
	if e.Queue != nil {
		e.Queue.CancelTenant(tenantID)
	}
	if e.Apps == nil || e.Workspaces == nil {
		return nil
	}
	list, err := e.Apps.Workspaces(ctx, tenantID)
	if err != nil {
		return err
	}
	var errs []error
	for _, w := range list {
		if w.State != apps.StateRunning && w.State != apps.StateStarting && w.State != apps.StateError {
			continue
		}
		if err := e.Workspaces.RequestStop(ctx, tenantID, "", w.AppID, reason); err != nil {
			errs = append(errs, fmt.Errorf("desligar o ambiente %s: %w", w.AppID, err))
		}
	}
	return errors.Join(errs...)
}

func (e *Env) stopApps(ctx context.Context, tenantID string) error {
	return e.eachPublished(ctx, tenantID, func(c context.Context, t *publications.Target) error { return t.Publisher.Stop(c, t.Remote) })
}

func (e *Env) startApps(ctx context.Context, tenantID string) error {
	return e.eachPublished(ctx, tenantID, func(c context.Context, t *publications.Target) error {
		if e.Gate != nil {
			if err := e.Gate.Check(c, t.App.ID); err != nil {
				return nil // acima do limite: o app continua parado, sem travar a retomada dos demais
			}
		}
		return t.Publisher.Start(c, t.Remote)
	})
}

// eachPublished aplica fn a cada app publicado cujo destino sabe parar e iniciar; apps sem publicação ou sem a capacidade são
// ignorados (nesses, o bloqueio do gateway basta). Junta os erros para a tarefa repetir.
func (e *Env) eachPublished(ctx context.Context, tenantID string, fn func(context.Context, *publications.Target) error) error {
	if e.Apps == nil || e.Resolver == nil {
		return nil
	}
	list, err := e.Apps.List(ctx, tenantID)
	if err != nil {
		return err
	}
	var errs []error
	for i := range list {
		t, err := e.Resolver.ForApp(ctx, &list[i])
		if errors.Is(err, publications.ErrNoPublication) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("app %s: %w", list[i].Name, err))
			continue
		}
		if !t.Publisher.Capabilities().Stop {
			continue
		}
		if err := fn(ctx, t); err != nil {
			errs = append(errs, fmt.Errorf("app %s: %w", list[i].Name, err))
		}
	}
	return errors.Join(errs...)
}

// removeData apaga os diretórios dos apps do tenant; repositórios, apps publicados e conexões não são tocados.
func (e *Env) removeData(ctx context.Context, tenantID string) error {
	if e.Apps == nil || (e.DataDir == "" && e.Remove == nil) {
		return nil
	}
	list, err := e.Apps.List(ctx, tenantID)
	if err != nil {
		return err
	}
	for _, a := range list {
		if a.ID == "" || a.ID != filepath.Base(a.ID) {
			continue
		}
		if e.Remove != nil {
			if err := e.Remove(ctx, a.ID); err != nil {
				return fmt.Errorf("apagar os dados do app %s: %w", a.Name, err)
			}
			continue
		}
		if err := os.RemoveAll(filepath.Join(e.DataDir, "workspaces", a.ID)); err != nil {
			return err
		}
	}
	return nil
}
