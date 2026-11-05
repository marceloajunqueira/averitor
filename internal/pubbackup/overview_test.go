package pubbackup

import (
	"context"
	"testing"

	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/settings"
)

func TestOverviewListsManagedAndUnpublishedAppsWithTheStoredSituation(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth)
	// um app publicado por fora: tem destino na Receita mas nenhuma publicação gerenciada
	other := dbtest.SeedApp(t, e.d, e.org, "app-de-fora")

	// antes de qualquer ciclo: pendente
	ov, err := e.svc.Overview(ctx, e.org)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Apps) != 2 || ov.Storage != settings.StorageBoth || ov.Destination != "S3 da empresa" {
		t.Fatalf("overview = %+v", ov)
	}
	byName := map[string]OverviewApp{}
	for _, a := range ov.Apps {
		byName[a.AppName] = a
	}
	if a := byName["meu-app"]; a.Coverage != CoveragePending || !a.Enabled || a.LimitBytes != 5<<30 || a.LimitSource != LimitFromDefault || len(a.Backups) != 0 {
		t.Fatalf("meu-app = %+v", a)
	}
	if a := byName["app-de-fora"]; a.Coverage != CoverageUnmanaged || a.AppID != other.App {
		t.Fatalf("app-de-fora = %+v", a)
	}

	// depois de um backup: protegido, com último sucesso, tamanho e cópias nos dois lugares
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual); err != nil {
		t.Fatal(err)
	}
	ov, _ = e.svc.Overview(ctx, e.org)
	a := appRow(t, ov, "meu-app")
	if a.Coverage != CoverageFull || a.LastOKAt == "" || a.VolumesBytes == nil || a.MeasuredAt == "" || len(a.Backups) != 1 || !a.Backups[0].Local || !a.Backups[0].External || a.OverLimit || a.Band != 0 {
		t.Fatalf("meu-app depois do backup = %+v", a)
	}

	// volumes acima de 80% e do limite
	size := int64(4200 << 20)
	_ = e.svc.Repo.UpdateState(ctx, e.app.App, func(st *State) { st.VolumesBytes = &size })
	if ov, _ = e.svc.Overview(ctx, e.org); appRow(t, ov, "meu-app").Band != 80 || appRow(t, ov, "meu-app").OverLimit {
		t.Fatalf("a 82%%: %+v", ov.Apps[0])
	}
	size = 6 << 30
	_ = e.svc.Repo.UpdateState(ctx, e.app.App, func(st *State) { st.VolumesBytes = &size })
	if ov, _ = e.svc.Overview(ctx, e.org); appRow(t, ov, "meu-app").Band != 100 || !appRow(t, ov, "meu-app").OverLimit {
		t.Fatalf("acima do limite: %+v", ov.Apps[0])
	}

	// backup desligado: sem cobertura, com o motivo
	_ = e.svc.Repo.SetEnabled(ctx, e.app.App, false)
	if ov, _ = e.svc.Overview(ctx, e.org); appRow(t, ov, "meu-app").Enabled || appRow(t, ov, "meu-app").Coverage != CoverageNone || appRow(t, ov, "meu-app").CoverageReason != ReasonDisabled {
		t.Fatalf("desligado: %+v", ov.Apps[0])
	}
}

func TestOverviewShowsBusyStateAndContact(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	if _, err := e.svc.Settings.SaveVolumeLimits(ctx, e.org, settings.VolumeLimits{DefaultBytes: 8 << 30, Contact: "ti@empresa.com"}); err != nil {
		t.Fatal(err)
	}
	e.svc.begin(e.app.App, OpBackup)
	e.svc.setStep(e.app.App, "uploading", 10, 100)
	ov, _ := e.svc.Overview(ctx, e.org)
	a := appRow(t, ov, "meu-app")
	if a.Busy != OpBackup || a.Step != "uploading" || a.Done != 10 || a.Total != 100 || a.LimitBytes != 8<<30 || ov.Contact != "ti@empresa.com" {
		t.Fatalf("%+v contato=%q", a, ov.Contact)
	}
	e.svc.end(e.app.App)
}

func TestRefreshCoverageFollowsTheToggleAndTheDestination(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	if err := e.svc.RefreshCoverage(ctx, e.org, e.app.App); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageFull {
		t.Fatalf("estado = %+v", st)
	}
	_ = e.svc.Repo.SetEnabled(ctx, e.app.App, false)
	_ = e.svc.RefreshCoverage(ctx, e.org, e.app.App)
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageNone || st.CoverageReason != ReasonDisabled {
		t.Fatalf("desligado = %+v", st)
	}
	_ = e.svc.Repo.SetEnabled(ctx, e.app.App, true)
	e.pub.notLocal = true
	_ = e.svc.RefreshCoverage(ctx, e.org, e.app.App)
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageOnlyEnv || st.CoverageReason != ReasonNotFoundHere {
		t.Fatalf("outro servidor = %+v", st)
	}
}

func appRow(t *testing.T, ov *Overview, name string) OverviewApp {
	t.Helper()
	for _, a := range ov.Apps {
		if a.AppName == name {
			return a
		}
	}
	t.Fatalf("app %s não está na lista: %+v", name, ov.Apps)
	return OverviewApp{}
}

// A API serializa Backups como [] (nunca null) para app sem backup, para a tela poder somar sem tratar nulo.
func TestOverviewBackupsAreNeverNil(t *testing.T) {
	e := newEnv(t)
	dbtest.SeedApp(t, e.d, e.org, "publicado-por-fora")
	ov, err := e.svc.Overview(context.Background(), e.org)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range ov.Apps {
		if a.Backups == nil {
			t.Fatalf("%s: Backups nulo", a.AppName)
		}
	}
}
