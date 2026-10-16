package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/settings"
)

func (h *hookEnv) setDeployment(d providers.Deployment, log string) {
	h.pub.mu.Lock()
	defer h.pub.mu.Unlock()
	h.pub.deployments = []providers.Deployment{d}
	if h.pub.logs == nil {
		h.pub.logs = map[string]string{}
	}
	h.pub.logs[d.Ref] = log
}

func TestTrackerRecordsStagesAndKeepsPreviousVersionOnFailure(t *testing.T) {
	h := newHookEnv(t)
	ctx := context.Background()
	target, err := h.pubs.Targets.Resolve(ctx, h.org, h.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.pubs.Timeout = 3 * time.Second

	// primeira publicação: fila → baixando → construindo → iniciando → no ar
	now := time.Now()
	first, err := h.pubs.Begin(ctx, publications.Publication{OrgID: h.org, AppID: h.app.ID, Source: publications.SourceManual, CommitSHA: "aaa"}, false)
	if err != nil {
		t.Fatal(err)
	}
	h.setDeployment(providers.Deployment{Ref: "d1", State: "queued", Stage: providers.StageQueued, StartedAt: now}, "")
	h.pubs.Start(target, first, false)
	for _, step := range []struct {
		state, stage string
	}{{"running", providers.StageFetching}, {"running", providers.StageBuilding}, {"running", providers.StageStarting}} {
		time.Sleep(15 * time.Millisecond)
		h.setDeployment(providers.Deployment{Ref: "d1", State: step.state, Stage: step.stage, StartedAt: now}, "log parcial")
	}
	time.Sleep(15 * time.Millisecond)
	h.setDeployment(providers.Deployment{Ref: "d1", State: "success", Stage: providers.StageLive, Commit: "aaa", StartedAt: now, FinishedAt: time.Now()}, "Rolling update completed.")
	waitUntil(t, func() bool { p, _ := h.pubs.Repo.Get(ctx, h.app.ID, first.ID); return p.Final() })
	p1, _ := h.pubs.Repo.Get(ctx, h.app.ID, first.ID)
	if p1.State != publications.StateSuccess || !p1.Active || p1.RemoteRef != "d1" || p1.CommitSHA != "aaa" || p1.FinishedAt == "" {
		t.Fatalf("sucesso: %+v", p1)
	}
	var seen []string
	for _, s := range p1.Stages {
		if s.At == "" {
			t.Fatalf("cada etapa tem horário: %+v", p1.Stages)
		}
		seen = append(seen, s.Stage)
	}
	if got := strings.Join(seen, ","); !strings.HasPrefix(got, "queued,") || !strings.HasSuffix(got, ",live") || !strings.Contains(got, "building") {
		t.Fatalf("etapas = %s", got)
	}
	if h.appStatus() != "success" {
		t.Fatalf("status do app = %s", h.appStatus())
	}
	if sum, _ := h.pubs.SimpleState(ctx, target.App); sum.State != publications.SummaryLive {
		t.Fatalf("estado simples = %s", sum.State)
	}

	// segunda publicação falha na construção: a primeira continua ativa e o log fica guardado
	second, _ := h.pubs.Begin(ctx, publications.Publication{OrgID: h.org, AppID: h.app.ID, Source: publications.SourceManual}, false)
	h.setDeployment(providers.Deployment{Ref: "d2", State: "failed", Stage: providers.StageFailed, FailedStage: providers.StageBuilding, StartedAt: time.Now(), FinishedAt: time.Now()}, strings.Repeat("linha de log\n", 100)+"npm ERR! build quebrou")
	if err := h.pubs.Track(ctx, target, second.ID, false); err != nil {
		t.Fatal(err)
	}
	p2, _ := h.pubs.Repo.Get(ctx, h.app.ID, second.ID)
	active, _ := h.pubs.Repo.Active(ctx, h.app.ID)
	if p2.State != publications.StateFailed || p2.FailedStage != "building" || p2.Active || active.ID != first.ID || !strings.Contains(p2.LogTail, "npm ERR! build quebrou") {
		t.Fatalf("falha: %+v ativa=%+v", p2, active)
	}
	if sum, _ := h.pubs.SimpleState(ctx, target.App); sum.State != publications.SummaryFailed {
		t.Fatalf("estado simples depois da falha = %s", sum.State)
	}
	if al, _ := h.alerts.List(ctx, h.org, true, 10); len(al) == 0 {
		t.Fatal("falha gera alerta")
	}
}

func TestTrackerTruncatesLogAndSupportsLiveAndStoredReads(t *testing.T) {
	h := newHookEnv(t)
	ctx := context.Background()
	target, _ := h.pubs.Targets.Resolve(ctx, h.org, h.app.ID)
	// limite de 64 KB: o log guardado é só o final
	if _, err := h.d.Write.Exec(`INSERT OR REPLACE INTO org_settings (org_id, key, value) VALUES (?, 'general', ?)`, h.org, []byte(`{"publicationLogMaxKB":64}`)); err != nil {
		t.Fatal(err)
	}
	h.pubs.Settings = settings.New(h.d)
	big := strings.Repeat("0123456789abcdef\n", 8000) + "ULTIMA LINHA"
	pub, _ := h.pubs.Begin(ctx, publications.Publication{OrgID: h.org, AppID: h.app.ID, Source: publications.SourceManual}, false)
	h.setDeployment(providers.Deployment{Ref: "dg", State: "success", Stage: providers.StageLive, StartedAt: time.Now(), FinishedAt: time.Now()}, big)
	if err := h.pubs.Track(ctx, target, pub.ID, false); err != nil {
		t.Fatal(err)
	}
	done, _ := h.pubs.Repo.Get(ctx, h.app.ID, pub.ID)
	if !done.LogTruncated || len(done.LogTail) > 64<<10 || !strings.HasSuffix(done.LogTail, "ULTIMA LINHA") {
		t.Fatalf("log guardado: truncado=%v tamanho=%d", done.LogTruncated, len(done.LogTail))
	}

	// ao vivo: lê a partir do deslocamento e termina
	page, err := h.pubs.ReadLog(ctx, h.org, h.app.ID, pub.ID, len(big)-12)
	if err != nil || page.Source != "live" || page.Text != "ULTIMA LINHA" || !page.Done || page.Next != len(big) {
		t.Fatalf("log ao vivo: %v %+v", err, page)
	}
	// o destino apagou o histórico: usa o trecho guardado
	h.pub.mu.Lock()
	h.pub.logs = nil
	h.pub.deployments = nil
	h.pub.mu.Unlock()
	stored, err := h.pubs.ReadLog(ctx, h.org, h.app.ID, pub.ID, 0)
	if err != nil || stored.Source != "stored" || !stored.Truncated || !stored.Done || !strings.HasSuffix(stored.Text, "ULTIMA LINHA") {
		t.Fatalf("log guardado: %v %+v", err, stored)
	}
}

func TestTrackerRestartOnlyCompletesWithoutDeploymentAndTimeoutFails(t *testing.T) {
	h := newHookEnv(t)
	ctx := context.Background()
	target, _ := h.pubs.Targets.Resolve(ctx, h.org, h.app.ID)

	restart, _ := h.pubs.Begin(ctx, publications.Publication{OrgID: h.org, AppID: h.app.ID, Source: publications.SourceEnvApply}, false)
	if err := h.pubs.Track(ctx, target, restart.ID, true); err != nil {
		t.Fatal(err)
	}
	if p, _ := h.pubs.Repo.Get(ctx, h.app.ID, restart.ID); p.State != publications.StateSuccess {
		t.Fatalf("reinício sem publicação no destino conclui: %+v", p)
	}

	h.pubs.Timeout = 30 * time.Millisecond
	stuck, _ := h.pubs.Begin(ctx, publications.Publication{OrgID: h.org, AppID: h.app.ID, Source: publications.SourceManual}, false)
	if err := h.pubs.Track(ctx, target, stuck.ID, false); err != nil {
		t.Fatal(err)
	}
	if p, _ := h.pubs.Repo.Get(ctx, h.app.ID, stuck.ID); p.State != publications.StateFailed || !strings.Contains(p.LogTail, "não terminou a tempo") {
		t.Fatalf("estouro de tempo: %+v", p)
	}
}

func TestNewerPublicationCancelsTheOneInProgress(t *testing.T) {
	h := newHookEnv(t)
	ctx := context.Background()
	a, _ := h.pubs.Begin(ctx, publications.Publication{OrgID: h.org, AppID: h.app.ID, Source: publications.SourcePush}, true)
	if _, err := h.pubs.Begin(ctx, publications.Publication{OrgID: h.org, AppID: h.app.ID, Source: publications.SourceManual}, false); err != publications.ErrInProgress {
		t.Fatalf("sem replace: %v", err)
	}
	b, err := h.pubs.Begin(ctx, publications.Publication{OrgID: h.org, AppID: h.app.ID, Source: publications.SourcePush}, true)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := h.pubs.Repo.Get(ctx, h.app.ID, a.ID)
	cur, _ := h.pubs.Repo.InProgress(ctx, h.app.ID)
	if old.State != publications.StateCancelled || cur == nil || cur.ID != b.ID {
		t.Fatalf("a mais recente prevalece: %+v %+v", old, cur)
	}
}
