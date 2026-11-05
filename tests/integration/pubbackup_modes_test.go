package integration

import (
	"context"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/metrics"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/pubbackup"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/wshosts"
)

// Sem apps publicados pelo Averitor (standalone, ou um tenant que não usa o Coolify) a funcionalidade não muda nada (FR-019): o job não
// faz trabalho, nenhuma tabela ganha linha, nenhum alerta nasce e o coletor não grava amostras de apps publicados. O mesmo vale para
// cada tenant do multi-tenant, que roda o job no contexto do seu banco.
func TestPublishedBackupAddsNothingWithoutPublishedApps(t *testing.T) {
	for _, mode := range []string{"standalone", "multi-tenant"} {
		t.Run(mode, func(t *testing.T) {
			d := dbtest.Open(t)
			org := dbtest.SeedOrg(t, d)
			dbtest.SeedApp(t, d, org, "so-edicao") // um app de edição, sem publicação gerenciada
			set := settings.New(d)
			repo := &pubbackup.Repo{DB: d}
			svc := &pubbackup.Service{
				Repo: repo, Apps: apps.NewRepo(d), Settings: set, Alerts: alerts.New(d),
				Limiter: &pubbackup.Limiter{Repo: repo, Source: pubbackup.StandaloneLimits{Settings: set}},
				Ctx:     context.Background(), Now: func() time.Time { return time.Date(2026, 11, 4, 5, 0, 0, 0, time.UTC) },
			}
			ctx := context.Background()
			if mode == "multi-tenant" {
				ctx = orgctx.With(ctx, org)
			}
			if err := svc.RunDaily(ctx); err != nil {
				t.Fatalf("o job sem apps publicados não pode falhar: %v", err)
			}
			col := &metrics.Collector{DB: d, Apps: apps.NewRepo(d), Settings: set, Published: svc, Now: func() time.Time { return time.Now() },
				Stats:      func(context.Context, string) (*metrics.Stats, error) { return &metrics.Stats{}, nil },
				ReadServer: func() (uint64, uint64, error) { return 1, 1, nil }}
			if err := col.Collect(ctx); err != nil {
				t.Fatal(err)
			}
			for _, q := range []string{
				`SELECT COUNT(1) FROM published_backup_settings`,
				`SELECT COUNT(1) FROM published_backup_state`,
				`SELECT COUNT(1) FROM published_backup_runs`,
				`SELECT COUNT(1) FROM alerts`,
				`SELECT COUNT(1) FROM metrics_samples WHERE scope = 'published'`,
			} {
				var n int
				if err := d.Read.QueryRow(q).Scan(&n); err != nil || n != 0 {
					t.Fatalf("%s = %d (%v), quero 0", q, n, err)
				}
			}
			rows, err := svc.MonitorRows(ctx, org)
			if err != nil || len(rows) != 0 {
				t.Fatalf("monitoramento = %+v %v", rows, err)
			}
		})
	}
}

// O layout de pastas dos destinos é o mesmo nos dois modos: apps/ e workspaces/ na pasta configurada e o backup do Averitor na raiz. No
// multi-tenant só muda a raiz (a pasta do slug do tenant), e os nomes reservados não podem ser id de app.
func TestBackupLayoutNamesAreTheSameInBothModes(t *testing.T) {
	if offsite.SectionApps != "apps" || offsite.SectionWorkspaces != "workspaces" || offsite.InstanceFolder != "averitor-instance" {
		t.Fatal("os nomes das pastas do layout fazem parte do contrato e não podem mudar")
	}
	for _, id := range []string{"apps", "workspaces", "averitor-instance"} {
		if !offsite.ReservedAppID(id) {
			t.Fatalf("%s deveria ser nome reservado", id)
		}
	}
	if offsite.ReservedAppID("meu-app") {
		t.Fatal("id comum não é reservado")
	}
}

// O protocolo entre a central e o agente do servidor não mudou (spec 007 não acrescenta campos nem rotas): um agente antigo continua
// compatível com a central nova (FR-019). Mudar a versão do contrato exige decidir a compatibilidade de propósito.
func TestAgentProtocolIsUnchangedBySpec007(t *testing.T) {
	if agentwire.Version != 1 || wshosts.APIVersion != 1 || wshosts.MinAPIVersion != 1 {
		t.Fatalf("versões do contrato central↔agente = %d/%d/%d; a spec 007 não deve alterá-las", agentwire.Version, wshosts.APIVersion, wshosts.MinAPIVersion)
	}
}
