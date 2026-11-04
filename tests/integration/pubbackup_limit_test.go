package integration

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/appenv"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/pubbackup"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/tenantlife"
)

// stubGate recusa enquanto over é verdadeiro, como o limite de volumes (pubbackup.Service) faz.
type stubGate struct {
	over  atomic.Bool
	calls atomic.Int32
}

func (g *stubGate) Check(context.Context, string) error {
	g.calls.Add(1)
	if g.over.Load() {
		return &pubbackup.VolumeLimitError{UsedBytes: 6 << 30, LimitBytes: 5 << 30, Contact: "ti@empresa.com"}
	}
	return nil
}

func isVolumeLimit(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, pubbackup.ErrVolumeLimit) {
		t.Fatalf("esperava recusa por limite de volumes, veio: %v", err)
	}
	var coded apierr.Coded
	if !errors.As(err, &coded) {
		t.Fatalf("o erro deveria virar resposta de API: %v", err)
	}
	ae := coded.APIError()
	if ae.Status != http.StatusUnprocessableEntity || ae.Code != "volume_limit_exceeded" || ae.Params["contact"] != "ti@empresa.com" ||
		ae.Params["usedBytes"] != int64(6<<30) || ae.Params["limitBytes"] != int64(5<<30) {
		t.Fatalf("API = %+v", ae)
	}
}

// Acima do limite o Averitor recusa publicar, voltar versão, soltar commit, reiniciar e aplicar variáveis (que reinicia), sem tocar no destino;
// abaixo do limite tudo volta a funcionar (FR-022, FR-024).
func TestVolumeLimitBlocksDeployRestartRollbackUnpinAndEnvApply(t *testing.T) {
	h := newHookEnv(t)
	ctx := context.Background()
	gate := &stubGate{}
	h.pubs.VolumeGate = gate
	h.envs.Gate = gate

	// uma publicação boa para ter para onde voltar
	h.setDeployment(providers.Deployment{Ref: "d1", State: "queued", Stage: providers.StageQueued, StartedAt: time.Now()}, "")
	v1, err := h.pubs.Deploy(ctx, h.org, "", h.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.settle(t, v1, "d1", "success", "commit-v1")

	gate.over.Store(true)
	deploys, restarts := h.pub.deploys.Load(), h.pub.restarts.Load()
	start := time.Now()
	if _, err := h.pubs.Deploy(ctx, h.org, "", h.app.ID); err == nil {
		t.Fatal("publicar acima do limite deveria ser recusado")
	} else {
		isVolumeLimit(t, err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatal("a recusa deve vir em até 5 s (SC-008)")
	}
	if _, err := h.pubs.Restart(ctx, h.org, "", h.app.ID); err == nil {
		t.Fatal("reiniciar acima do limite deveria ser recusado")
	} else {
		isVolumeLimit(t, err)
	}
	if _, err := h.pubs.Rollback(ctx, h.org, "", h.app.ID, v1.ID); err == nil {
		t.Fatal("voltar versão acima do limite deveria ser recusado")
	} else {
		isVolumeLimit(t, err)
	}
	if _, err := h.pubs.Unpin(ctx, h.org, "", h.app.ID); err == nil {
		t.Fatal("soltar o commit acima do limite deveria ser recusado")
	} else {
		isVolumeLimit(t, err)
	}
	val := "https://api.acme.com"
	_ = h.envs.Set(ctx, h.org, "", h.app.ID, "API_URL", &val, nil)
	if _, err := h.envs.Apply(ctx, h.org, "", h.app.ID); err == nil {
		t.Fatal("aplicar variáveis (reinício) acima do limite deveria ser recusado")
	} else {
		var miss *appenv.MissingError
		if !errors.Is(err, pubbackup.ErrVolumeLimit) && !errors.As(err, &miss) { // faltar variável obrigatória vem antes do limite
			t.Fatalf("aplicar variáveis: %v", err)
		}
	}
	// nada foi pedido ao destino de publicação e nenhuma publicação nova foi aberta
	if h.pub.deploys.Load() != deploys || h.pub.restarts.Load() != restarts {
		t.Fatalf("o destino não deveria ser tocado: deploys %d→%d restarts %d→%d", deploys, h.pub.deploys.Load(), restarts, h.pub.restarts.Load())
	}
	if l, _ := h.pubs.Repo.List(ctx, h.app.ID, 50); len(l) != 1 {
		t.Fatalf("nenhuma publicação nova: %d", len(l))
	}
	// o app em execução continua: o estado da última publicação segue "success"
	if got := h.appStatus(); got != "success" {
		t.Fatalf("o app em execução não é derrubado: %q", got)
	}

	// o limite sobe ou o volume diminui: volta a funcionar sem outro passo
	gate.over.Store(false)
	h.setDeployment(providers.Deployment{Ref: "d2", State: "queued", Stage: providers.StageQueued, StartedAt: time.Now()}, "")
	v2, err := h.pubs.Deploy(ctx, h.org, "", h.app.ID)
	if err != nil {
		t.Fatalf("liberado: %v", err)
	}
	h.settle(t, v2, "d2", "success", "commit-v2")
	if _, err := h.pubs.Restart(ctx, h.org, "", h.app.ID); err != nil {
		t.Fatalf("reiniciar liberado: %v", err)
	}
}

// O push que o Averitor encaminha (GitHub) também é bloqueado; a publicação aparece como falha com o motivo, e o destino não é tocado.
func TestVolumeLimitBlocksThePushPublicationHandledByAveritor(t *testing.T) {
	h := newHookEnv(t)
	gate := &stubGate{}
	h.hooks.Gate = gate
	gate.over.Store(true)
	before := h.pub.deploys.Load()
	if rr := h.push("github", "", "push", "", nil); rr.Code != http.StatusAccepted {
		t.Fatalf("o push é aceito e registrado: %d", rr.Code)
	}
	time.Sleep(100 * time.Millisecond)
	if h.pub.deploys.Load() != before {
		t.Fatal("o deploy não deveria ser pedido ao destino")
	}
	l, _ := h.pubs.Repo.List(context.Background(), h.app.ID, 10)
	if len(l) != 1 || l[0].State != publications.StateFailed {
		t.Fatalf("a publicação do push deveria falhar com o motivo: %+v", l)
	}
}

// Retomar um tenant não religa o app publicado que passou do limite (ele fica parado, sem travar os demais); parar nunca é bloqueado.
func TestResumingATenantDoesNotStartAnAppOverTheVolumeLimitButStoppingIsNeverBlocked(t *testing.T) {
	e := newPubEnv(t)
	ctx := context.Background()
	e.pub.stopCap = true
	gate := &stubGate{}
	life := &tenantlife.Env{Apps: e.appsR, Resolver: e.pubs.Targets, Gate: gate}

	gate.over.Store(true)
	if err := life.Hooks().StartApps(ctx, e.org); err != nil {
		t.Fatalf("a retomada não deve falhar por um app acima do limite: %v", err)
	}
	if got := e.pub.starts.Load(); got != 0 {
		t.Fatalf("o app acima do limite não deveria ser religado: %d", got)
	}
	if err := life.Hooks().StopApps(ctx, e.org); err != nil {
		t.Fatal(err)
	}
	if got := e.pub.stops.Load(); got != 1 {
		t.Fatalf("parar nunca passa pelo limite: %d", got)
	}
	gate.over.Store(false)
	if err := life.Hooks().StartApps(ctx, e.org); err != nil {
		t.Fatal(err)
	}
	if got := e.pub.starts.Load(); got != 1 {
		t.Fatalf("abaixo do limite o app volta: %d", got)
	}
}
