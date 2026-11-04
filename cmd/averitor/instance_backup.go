package main

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/backups"
	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/instancebackup"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/settings"
)

// buildInstanceBackup monta o backup do próprio Averitor. No standalone ele usa as configurações e a integração de backup dos apps;
// no multi-tenant, a configuração e as integrações próprias da central (conexões no platform.db, cifradas com a chave da plataforma).
func buildInstanceBackup(ctx context.Context, rt *platform.Runtime, cfg *config.Config, log *slog.Logger, multi bool,
	settingsSvc *settings.Service, connSvc *connections.Service, alertSvc *alerts.Service, auditRec *audit.Recorder) (*api.InstanceBackupAPI, *instancebackup.Service, backups.DefaultDestination) {
	svc := &instancebackup.Service{
		DataDir: cfg.DataDir, Mode: "standalone", Plat: rt.Plat, TenantDB: rt.Pool.DBFor, Key: rt.Keyring.PlatformKey(), Ctx: ctx, Log: log,
	}
	a := &api.InstanceBackupAPI{Svc: svc}
	if !multi {
		svc.Settings = instancebackup.StandaloneSettings(settingsSvc, &offsite.Resolver{Conns: connSvc}, rt.TenantID)
		svc.OnFailure = func(ctx context.Context, _ error) {
			_ = alertSvc.Create(orgctx.With(ctx, rt.TenantID), alerts.Alert{OrgID: rt.TenantID, Kind: alerts.KindBackupFailed, Severity: alerts.SeverityMedium, MessageKey: "alert.instance_backup_failed"})
		}
		a.Audit = auditRec
		return a, svc, nil
	}
	svc.Mode = "multi-tenant"
	registry := providers.NewRegistry(nil)
	registry.SetBackupTester(offsite.Test)
	conns := connections.New(rt.Plat, rt.Keyring.Platform(), registry)
	registry.SetSource(conns)
	store := &instancebackup.PlatformStore{DB: rt.Plat}
	svc.Settings = instancebackup.MultiSettings(store, &offsite.Resolver{Conns: conns})
	alertsPlat := &platform.Alerts{DB: rt.Plat}
	svc.OnFailure = func(ctx context.Context, _ error) {
		_, _ = alertsPlat.Create(ctx, platform.Alert{Kind: "job_failing", Severity: "medium", MessageKey: "alert.instance_backup_failed", Params: map[string]any{"job": "backup-averitor"}})
	}
	a.PlatformSettings, a.Conns = store, conns
	a.Google = &api.GoogleDriveAPI{
		Conns: conns, Log: log, PublicURL: cfg.PublicURL, BasePath: cfg.BasePath, MasterKey: cfg.SecretKey,
		OrgFn: func(*http.Request) string { return instancebackup.PlatformOrg },
		ActorFn: func(r *http.Request) string {
			adm, _ := api.CentralAdmin(r.Context())
			if adm == nil {
				return ""
			}
			return adm.Email
		},
		CallbackPath: "/api/v1/central/backup/google-callback", ReturnPath: "/",
	}
	return a, svc, &instancebackup.TenantStandard{Settings: store, Remotes: &offsite.Resolver{Conns: conns}, Plat: rt.Plat}
}
