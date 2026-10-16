package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/jobs"
	"github.com/averitor/averitor/internal/providers"
)

type fakeRemover struct {
	stops   []string
	removed []string
	err     error
}

func (f *fakeRemover) Stop(_ context.Context, _, _, appID, reason string) error {
	f.stops = append(f.stops, appID+":"+reason)
	return f.err
}
func (f *fakeRemover) RemoveDataDir(_ context.Context, appID string) error {
	f.removed = append(f.removed, appID)
	return nil
}

type organizeEnv struct {
	*provEnv
	mover   *apps.Mover
	deleter *apps.Deleter
	rem     *fakeRemover
	areaSvc *areas.Service
	changed []string
	rh      *areas.Area
	app     *apps.Created
}

func newOrganizeEnv(t *testing.T) *organizeEnv {
	t.Helper()
	e := &organizeEnv{provEnv: newProvEnv(t), rem: &fakeRemover{}}
	e.mover = &apps.Mover{Apps: e.appsR, Areas: e.engine.Areas, Recipes: e.engine.Recipes, Repos: fakeProviders{e.repo, e.pub},
		OnAreaChanged: func(_ context.Context, _, areaID string) { e.changed = append(e.changed, areaID) }}
	e.deleter = &apps.Deleter{Apps: e.appsR, Recipes: e.engine.Recipes, Repos: fakeProviders{e.repo, e.pub}, Publisher: fakeProviders{e.repo, e.pub}, Workspace: e.rem}
	e.areaSvc = &areas.Service{Repo: e.engine.Areas}
	e.rh, _ = e.engine.Areas.Create(e.ctx, e.org, "RH")
	if err := e.engine.Recipes.SetAreas(e.ctx, e.recipe.ID, []string{e.area.ID, e.rh.ID}); err != nil {
		t.Fatal(err)
	}
	res, err := e.create(t, "orcamento")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	e.app = res
	return e
}

func TestMoveAppBetweenFoldersAndAreas(t *testing.T) {
	e := newOrganizeEnv(t)
	repo := e.engine.Areas
	f1, err := repo.CreateFolder(e.ctx, e.org, e.area.ID, "Relatórios")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateFolder(e.ctx, e.org, e.area.ID, "Relatórios"); !errors.Is(err, areas.ErrFolderNameTaken) {
		t.Fatalf("pasta repetida: %v", err)
	}
	fRH, _ := repo.CreateFolder(e.ctx, e.org, e.rh.ID, "Vagas")

	// mover para uma pasta da mesma área
	if err := e.mover.Move(e.ctx, e.org, "", e.app.App.ID, e.area.ID, f1.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.appsR.Get(e.ctx, e.org, e.app.App.ID); got.FolderID != f1.ID || got.AreaID != e.area.ID {
		t.Fatalf("app = %+v", got)
	}
	if len(e.changed) != 0 || e.repo.creates["transfer"] != 0 {
		t.Fatal("mudar de pasta não mexe no repositório nem nas equipes")
	}
	// pasta de outra área é recusada
	if err := e.mover.Move(e.ctx, e.org, "", e.app.App.ID, e.area.ID, fRH.ID); !errors.Is(err, apps.ErrFolderNotInArea) {
		t.Fatalf("pasta de outra área: %v", err)
	}

	// mover para outra área: repositório vai para a organização nova, acesso passa a valer pela nova área
	if err := e.mover.Move(e.ctx, e.org, "", e.app.App.ID, e.rh.ID, fRH.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := e.appsR.Get(e.ctx, e.org, e.app.App.ID)
	if got.AreaID != e.rh.ID || got.FolderID != fRH.ID {
		t.Fatalf("app = %+v", got)
	}
	var ref map[string]any
	_ = json.Unmarshal([]byte(got.RepoRef), &ref)
	if ref["owner"] != e.rh.Slug || ref["org"] != e.rh.Slug || e.repo.creates["transfer"] != 1 || !e.repo.repos[e.rh.Slug+"/orcamento"] {
		t.Fatalf("repo_ref = %v transfer=%d repos=%v", ref, e.repo.creates["transfer"], e.repo.repos)
	}
	if len(e.changed) != 2 {
		t.Fatalf("as duas áreas devem ser sincronizadas: %v", e.changed)
	}
	// o app publicado continua apontando para a mesma publicação
	if got.PublisherRef == "{}" || got.PublicURL != "https://orcamento.apps.acme.com" {
		t.Fatalf("a publicação não pode mudar: %s %s", got.PublisherRef, got.PublicURL)
	}
	// a Receita precisa estar disponível na área de destino
	_ = e.engine.Recipes.SetAreas(e.ctx, e.recipe.ID, []string{e.rh.ID})
	if err := e.mover.Move(e.ctx, e.org, "", e.app.App.ID, e.area.ID, ""); !errors.Is(err, apps.ErrRecipeUnavailable) {
		t.Fatalf("receita indisponível no destino: %v", err)
	}
}

func TestDeleteAreaWithAppsIsBlockedAndFoldersAreRemoved(t *testing.T) {
	e := newOrganizeEnv(t)
	repo := e.engine.Areas
	err := e.areaSvc.Delete(e.ctx, e.org, "", e.area.ID)
	var has *areas.HasAppsError
	if !errors.As(err, &has) || len(has.Apps) != 1 || has.Apps[0] != "orcamento" {
		t.Fatalf("área com apps: %v", err)
	}
	// área vazia com pasta pode ser excluída
	_, _ = repo.CreateFolder(e.ctx, e.org, e.rh.ID, "Vagas")
	if err := e.areaSvc.Delete(e.ctx, e.org, "", e.rh.ID); err != nil {
		t.Fatalf("área vazia: %v", err)
	}
	if _, err := repo.Get(e.ctx, e.org, e.rh.ID); !errors.Is(err, areas.ErrNotFound) {
		t.Fatalf("área continua: %v", err)
	}
	// apagar a pasta devolve o app para "sem pasta"
	f, _ := repo.CreateFolder(e.ctx, e.org, e.area.ID, "Pasta")
	_ = e.appsR.Move(e.ctx, e.app.App.ID, e.area.ID, f.ID)
	if err := repo.DeleteFolder(e.ctx, e.org, f.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.appsR.Get(e.ctx, e.org, e.app.App.ID); got.FolderID != "" {
		t.Fatalf("app deveria ficar sem pasta: %+v", got)
	}
}

func TestDeleteAppKeepsWhatTheAdminChose(t *testing.T) {
	e := newOrganizeEnv(t)
	id := e.app.App.ID
	if err := e.deleter.Delete(e.ctx, e.org, "", id, apps.DeleteOptions{}); err == nil {
		t.Fatal("sem confirmação não exclui")
	}
	if _, err := e.appsR.Get(e.ctx, e.org, id); err != nil {
		t.Fatal("o app deve continuar")
	}

	// mantém repositório e publicação: só o ambiente e o registro saem
	if err := e.deleter.Delete(e.ctx, e.org, "", id, apps.DeleteOptions{KeepRepo: true, KeepPublication: true, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if len(e.repo.deleted) != 0 || len(e.pub.deleted) != 0 {
		t.Fatalf("nada externo deveria ser apagado: repo=%v pub=%v", e.repo.deleted, e.pub.deleted)
	}
	if len(e.rem.stops) != 1 || len(e.rem.removed) != 1 || e.rem.removed[0] != id {
		t.Fatalf("ambiente: stops=%v removed=%v", e.rem.stops, e.rem.removed)
	}
	if _, err := e.appsR.Get(e.ctx, e.org, id); !errors.Is(err, apps.ErrNotFound) {
		t.Fatalf("app deveria sumir: %v", err)
	}
	if _, err := e.keys.Get(e.ctx, id, "write"); err == nil {
		t.Fatal("as chaves do app devem sumir junto")
	}
}

func TestDeleteAppRemovesRepoAndPublicationAndCanRetryAfterFailure(t *testing.T) {
	e := newOrganizeEnv(t)
	id := e.app.App.ID
	e.rem.err = errors.New("docker fora do ar")
	if err := e.deleter.Delete(e.ctx, e.org, "", id, apps.DeleteOptions{Confirm: true}); err == nil {
		t.Fatal("falha ao parar o ambiente deve abortar a exclusão")
	}
	if _, err := e.appsR.Get(e.ctx, e.org, id); err != nil {
		t.Fatal("o app deve permanecer para nova tentativa")
	}
	if len(e.repo.deleted) != 0 || len(e.rem.removed) != 0 {
		t.Fatal("nada deve ser apagado antes de o ambiente parar")
	}
	e.rem.err = nil
	if err := e.deleter.Delete(e.ctx, e.org, "", id, apps.DeleteOptions{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if len(e.repo.deleted) != 1 || e.repo.deleted[0] != "financeiro/orcamento" || len(e.pub.deleted) != 1 || e.pub.deleted[0] != "financeiro-orcamento" {
		t.Fatalf("repo=%v pub=%v", e.repo.deleted, e.pub.deleted)
	}
	if err := e.deleter.Delete(e.ctx, e.org, "", id, apps.DeleteOptions{Confirm: true}); !errors.Is(err, apps.ErrNotFound) {
		t.Fatalf("segunda exclusão: %v", err)
	}
	_ = providers.CodeOf
}

func TestDeleteAppWhoseCreationStoppedBeforeTheEnvironmentDoesNotNeedDocker(t *testing.T) {
	e := newOrganizeEnv(t)
	res, err := e.create(t, "travado") // criado, mas o provisionamento nunca rodou: o ambiente segue "preparando"
	if err != nil {
		t.Fatal(err)
	}
	e.rem.err = errors.New("docker indisponível")
	if err := e.deleter.Delete(e.ctx, e.org, "", res.App.ID, apps.DeleteOptions{Confirm: true}); err != nil {
		t.Fatalf("excluir app sem ambiente: %v", err)
	}
	for _, s := range e.rem.stops {
		if s == res.App.ID+":delete" {
			t.Fatal("não há contêiner para parar")
		}
	}
	if _, err := e.appsR.Get(e.ctx, e.org, res.App.ID); !errors.Is(err, apps.ErrNotFound) {
		t.Fatalf("o app deveria ter sido excluído: %v", err)
	}
	// com o ambiente pronto, a falha do Docker continua impedindo a exclusão
	if err := e.deleter.Delete(e.ctx, e.org, "", e.app.App.ID, apps.DeleteOptions{Confirm: true}); err == nil {
		t.Fatal("app com ambiente precisa do Docker para ser excluído")
	}
}

func TestDeleteInTheBackgroundReturnsAtOnceAndAFailureBecomesAnAlert(t *testing.T) {
	e := newOrganizeEnv(t)
	e.deleter.Queue = &jobs.Queue{DefaultLimit: 1}
	e.deleter.Alerts = e.alerts
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.deleter.Queue.Start(ctx)
	id := e.app.App.ID

	if err := e.deleter.Enqueue(e.ctx, e.org, "", id, apps.DeleteOptions{}); !errors.Is(err, apps.ErrNotConfirmed) {
		t.Fatalf("sem confirmação: %v", err)
	}
	if err := e.deleter.Enqueue(e.ctx, e.org, "", "nao-existe", apps.DeleteOptions{Confirm: true}); !errors.Is(err, apps.ErrNotFound) {
		t.Fatalf("app inexistente: %v", err)
	}

	e.rem.err = errors.New("docker fora do ar")
	if err := e.deleter.Enqueue(e.ctx, e.org, "", id, apps.DeleteOptions{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool {
		list, _ := e.alerts.List(e.ctx, e.org, false, 10)
		return len(list) > 0
	})
	list, _ := e.alerts.List(e.ctx, e.org, false, 10)
	if list[0].MessageKey != "alert.app_delete_failed" || list[0].AppID != id {
		t.Fatalf("alerta = %+v", list[0])
	}
	if _, err := e.appsR.Get(e.ctx, e.org, id); err != nil {
		t.Fatal("o app deve permanecer depois da falha")
	}

	e.rem.err = nil
	waitUntil(t, func() bool { return e.deleter.Queue.ActivityOf(id) == nil })
	if err := e.deleter.Enqueue(e.ctx, e.org, "", id, apps.DeleteOptions{Confirm: true}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool { _, err := e.appsR.Get(e.ctx, e.org, id); return errors.Is(err, apps.ErrNotFound) })
}
