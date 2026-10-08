package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/appenv"
	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/publications"
)

// settle faz o destino devolver só a publicação ref no estado dado e espera o acompanhamento terminar.
func (h *hookEnv) settle(t *testing.T, pub *publications.Publication, ref, state, commit string) *publications.Publication {
	t.Helper()
	h.setDeployment(providers.Deployment{Ref: ref, State: state, Stage: providers.StageLive, Commit: commit, StartedAt: time.Now(), FinishedAt: time.Now()}, "ok")
	waitUntil(t, func() bool { p, _ := h.pubs.Repo.Get(context.Background(), h.app.ID, pub.ID); return p.Final() })
	p, _ := h.pubs.Repo.Get(context.Background(), h.app.ID, pub.ID)
	return p
}

func (h *hookEnv) pinnedInApp(t *testing.T) string {
	t.Helper()
	a, err := h.appsR.Get(context.Background(), h.org, h.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	return a.PinnedCommit
}

func (h *hookEnv) auditActions(t *testing.T) map[string]int {
	t.Helper()
	evs, err := audit.Query(context.Background(), h.d, h.org, audit.Filter{Target: h.app.ID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, e := range evs {
		out[e.Action]++
	}
	return out
}

func TestDeployRollbackAndUnpinFlow(t *testing.T) {
	h := newHookEnv(t)
	ctx := context.Background()
	h.pubs.Preflight = h.envs.Preflight
	actor := "" // sem pessoa: o que importa aqui é a regra, a auditoria é conferida pelas ações

	// publicação manual bem-sucedida (v1)
	h.setDeployment(providers.Deployment{Ref: "d1", State: "queued", Stage: providers.StageQueued, StartedAt: time.Now()}, "")
	v1, err := h.pubs.Deploy(ctx, h.org, actor, h.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p := h.settle(t, v1, "d1", "success", "commit-v1"); p.State != publications.StateSuccess || p.Source != publications.SourceManual || p.CommitSHA != "commit-v1" {
		t.Fatalf("v1: %+v", p)
	}

	// enquanto uma publicação está em andamento, outra é recusada
	h.setDeployment(providers.Deployment{Ref: "d2", State: "running", Stage: providers.StageBuilding, StartedAt: time.Now()}, "")
	v2, err := h.pubs.Deploy(ctx, h.org, actor, h.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.pubs.Deploy(ctx, h.org, actor, h.app.ID); !errors.Is(err, publications.ErrInProgress) {
		t.Fatalf("em andamento = %v", err)
	}
	if _, err := h.pubs.Restart(ctx, h.org, actor, h.app.ID); !errors.Is(err, publications.ErrInProgress) {
		t.Fatalf("reiniciar em andamento = %v", err)
	}
	h.settle(t, v2, "d2", "success", "commit-v2")

	// uma publicação que falhou não serve para voltar
	h.setDeployment(providers.Deployment{Ref: "d3", State: "running", Stage: providers.StageBuilding, StartedAt: time.Now()}, "")
	v3, _ := h.pubs.Deploy(ctx, h.org, actor, h.app.ID)
	failed := h.settle(t, v3, "d3", "failed", "commit-v3")
	if failed.State != publications.StateFailed {
		t.Fatalf("v3 deveria falhar: %+v", failed)
	}
	if _, err := h.pubs.Rollback(ctx, h.org, actor, h.app.ID, failed.ID); !errors.Is(err, publications.ErrNotRollbackable) {
		t.Fatalf("voltar para falha = %v", err)
	}
	if _, err := h.pubs.Rollback(ctx, h.org, actor, h.app.ID, "nao-existe"); !errors.Is(err, publications.ErrNotFound) {
		t.Fatalf("voltar para inexistente = %v", err)
	}

	// voltar à v1: fixa o commit e publica
	h.setDeployment(providers.Deployment{Ref: "d4", State: "running", Stage: providers.StageBuilding, StartedAt: time.Now()}, "")
	back, err := h.pubs.Rollback(ctx, h.org, actor, h.app.ID, v1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if back.Source != publications.SourceRollback || back.CommitSHA != "commit-v1" {
		t.Fatalf("rollback: %+v", back)
	}
	if h.pub.pinned != "commit-v1" || h.pinnedInApp(t) != "commit-v1" {
		t.Fatalf("fixado: destino=%q app=%q", h.pub.pinned, h.pinnedInApp(t))
	}
	h.settle(t, back, "d4", "success", "commit-v1")

	// fixado: republicar é recusado e o push não publica
	if _, err := h.pubs.Deploy(ctx, h.org, actor, h.app.ID); !errors.Is(err, publications.ErrPinned) {
		t.Fatalf("deploy fixado = %v", err)
	}
	before, _ := h.pubs.Repo.List(ctx, h.app.ID, 50)
	h.push("github", "", "push", "", nil)
	time.Sleep(50 * time.Millisecond)
	if after, _ := h.pubs.Repo.List(ctx, h.app.ID, 50); len(after) != len(before) {
		t.Fatalf("push não publica enquanto fixado: %d -> %d", len(before), len(after))
	}
	// reiniciar continua permitido
	if _, err := h.pubs.Restart(ctx, h.org, actor, h.app.ID); err != nil {
		t.Fatalf("reiniciar fixado = %v", err)
	}
	waitUntil(t, func() bool { l, _ := h.pubs.Repo.InProgress(ctx, h.app.ID); return l == nil })

	// voltar a seguir o código mais recente
	h.setDeployment(providers.Deployment{Ref: "d5", State: "running", Stage: providers.StageBuilding, StartedAt: time.Now()}, "")
	un, err := h.pubs.Unpin(ctx, h.org, actor, h.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if un.Source != publications.SourceUnpin || h.pub.pinned != "" || h.pinnedInApp(t) != "" {
		t.Fatalf("unpin: %+v destino=%q app=%q", un, h.pub.pinned, h.pinnedInApp(t))
	}
	h.settle(t, un, "d5", "success", "commit-v5")

	got := h.auditActions(t)
	for _, a := range []string{"publication.start", "publication.restart", "publication.rollback", "publication.unpin", "publication.finished"} {
		if got[a] == 0 {
			t.Fatalf("auditoria sem %s: %v", a, got)
		}
	}
}

func TestDeployRefusesWhenRequiredVariablesAreMissing(t *testing.T) {
	h := newHookEnv(t)
	ctx := context.Background()
	h.pubs.Preflight = func(context.Context, string) error { return &appenv.MissingError{Names: []string{"API_TOKEN"}} }
	before, _ := h.pubs.Repo.List(ctx, h.app.ID, 50)
	var miss *appenv.MissingError
	if _, err := h.pubs.Deploy(ctx, h.org, "", h.app.ID); !errors.As(err, &miss) || len(miss.Names) != 1 || miss.Names[0] != "API_TOKEN" {
		t.Fatalf("deploy = %v", err)
	}
	if after, _ := h.pubs.Repo.List(ctx, h.app.ID, 50); len(after) != len(before) {
		t.Fatal("recusado antes de abrir a publicação")
	}
}

func TestActionsNeedTheCapabilityOfThePublisher(t *testing.T) {
	h := newHookEnv(t)
	h.pub.noCaps = true
	ctx := context.Background()
	if _, err := h.pubs.Restart(ctx, h.org, "", h.app.ID); !errors.Is(err, publications.ErrCapability) {
		t.Fatalf("reiniciar = %v", err)
	}
	if _, err := h.pubs.Unpin(ctx, h.org, "", h.app.ID); !errors.Is(err, publications.ErrCapability) {
		t.Fatalf("unpin = %v", err)
	}
}
