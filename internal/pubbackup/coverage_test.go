package pubbackup

import (
	"context"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db/dbtest"
)

// SC-004 e SC-007: a cobertura mostrada só é "protegido" ou "só variáveis" com um backup bom recente, e um app que roda em outro
// servidor nunca aparece como protegido por completo.
func TestCoverageShownNeverClaimsProtectionWithoutAGoodRecentBackup(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	show := func() OverviewApp {
		ov, err := e.svc.Overview(ctx, e.org)
		if err != nil {
			t.Fatal(err)
		}
		return appRow(t, ov, "meu-app")
	}

	// publicado agora, ainda sem backup: aguardando, nunca protegido
	if a := show(); a.Coverage != CoveragePending {
		t.Fatalf("sem backup = %s", a.Coverage)
	}

	// com backup bom: protegido
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual); err != nil {
		t.Fatal(err)
	}
	if a := show(); a.Coverage != CoverageFull || a.CoverageReason != "" {
		t.Fatalf("com backup = %+v", a)
	}

	// duas noites sem backup bom: desatualizado
	e.now = e.now.Add(MaxBackupAge + time.Hour)
	if a := show(); a.Coverage != CoverageStale {
		t.Fatalf("backup velho = %s", a.Coverage)
	}

	// uma falha não apaga o último backup bom, mas o prazo continua valendo
	e.now = e.now.Add(-MaxBackupAge)
	e.svc.Repo.UpdateState(ctx, e.app.App, func(st *State) { st.LastError, st.LastErrorAt = "destino fora do ar", e.now.Format(time.RFC3339Nano) })
	if a := show(); a.Coverage != CoverageFull || a.LastError == "" {
		t.Fatalf("falha recente com backup bom de ontem = %+v", a)
	}
}

func TestCoverageByReason(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		setup    func(e *env)
		coverage string
		reason   string
	}{
		{"mesmo servidor", func(e *env) {}, CoverageFull, ""},
		{"outro servidor", func(e *env) { e.pub.notLocal = true }, CoverageOnlyEnv, ReasonNotFoundHere},
		{"destino sem variáveis", func(e *env) { e.pub.noEnvs = true }, CoverageNone, ReasonPublisherNoSuport},
		{"desligado", func(e *env) { _ = e.svc.Repo.SetEnabled(context.Background(), e.app.App, false) }, CoverageNone, ReasonDisabled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			c.setup(e)
			// o ciclo diário reavalia a cobertura e faz o backup do que for possível
			if err := e.svc.RefreshCoverage(ctx, e.org, e.app.App); err != nil {
				t.Fatal(err)
			}
			if c.coverage != CoverageNone {
				if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual); err != nil {
					t.Fatal(err)
				}
			}
			ov, _ := e.svc.Overview(ctx, e.org)
			a := appRow(t, ov, "meu-app")
			if a.Coverage != c.coverage || a.CoverageReason != c.reason {
				t.Fatalf("cobertura = %s/%s, quero %s/%s", a.Coverage, a.CoverageReason, c.coverage, c.reason)
			}
			if c.reason == ReasonNotFoundHere && a.Coverage == CoverageFull {
				t.Fatal("app em outro servidor nunca é protegido por completo (SC-007)")
			}
		})
	}
}

func TestCoverageOverLimitKeepsOnlyVariablesAndUnmanagedIsListed(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.docker.size["/app/data"] = 6 << 30 // acima do limite de 5 GB
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual); err != nil {
		t.Fatal(err)
	}
	ov, _ := e.svc.Overview(ctx, e.org)
	if a := appRow(t, ov, "meu-app"); a.Coverage != CoverageOnlyEnv || a.CoverageReason != ReasonOverLimit {
		t.Fatalf("acima do limite = %s/%s", a.Coverage, a.CoverageReason)
	}
	dbtest.SeedApp(t, e.d, e.org, "publicado-por-fora")
	ov, _ = e.svc.Overview(ctx, e.org)
	if a := appRow(t, ov, "publicado-por-fora"); a.Coverage != CoverageUnmanaged || a.Enabled || len(a.Backups) != 0 {
		t.Fatalf("publicado por fora = %+v", a)
	}
}
