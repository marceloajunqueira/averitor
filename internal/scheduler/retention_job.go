package scheduler

import (
	"context"
	"time"

	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/settings"
)

// RetentionJob apaga a auditoria além da retenção configurada (padrão 12 meses) em cada organização.
type RetentionJob struct {
	DB       *db.DB
	Settings *settings.Service
	Now      func() time.Time
	// PurgePublications e PurgePushes (opcionais) apagam publicações além do limite por app e do prazo dos logs, e pushes além
	// da retenção da auditoria (funções, para o agendador não importar esses pacotes).
	PurgePublications func(ctx context.Context, orgID string, keepPerApp int, olderThan time.Time) error
	PurgePushes       func(ctx context.Context, orgID, before string) error
}

// Run é a tarefa do agendador (diária; barata se repetida).
func (j *RetentionJob) Run(ctx context.Context) error {
	now := time.Now()
	if j.Now != nil {
		now = j.Now()
	}
	rows, err := j.DB.Read.QueryContext(ctx, `SELECT id FROM orgs`)
	if err != nil {
		return err
	}
	var orgs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		orgs = append(orgs, id)
	}
	rows.Close()
	for _, org := range orgs {
		st, err := j.Settings.Get(ctx, org)
		if err != nil {
			return err
		}
		if _, err := audit.Prune(ctx, j.DB, org, st.AuditRetentionMonths, now); err != nil {
			return err
		}
		if j.PurgePublications != nil {
			if err := j.PurgePublications(ctx, org, st.PublicationsPerApp, now.AddDate(0, 0, -st.PublicationLogRetentionDays)); err != nil {
				return err
			}
		}
		if j.PurgePushes != nil && st.AuditRetentionMonths > 0 {
			if err := j.PurgePushes(ctx, org, now.UTC().AddDate(0, -st.AuditRetentionMonths, 0).Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
	}
	return nil
}
