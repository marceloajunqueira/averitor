package scheduler

import (
	"context"
	"time"

	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/db"
	"github.com/craftero/craftero/internal/settings"
)

// RetentionJob apaga a auditoria além da retenção configurada (padrão 12 meses) em cada organização.
type RetentionJob struct {
	DB       *db.DB
	Settings *settings.Service
	Now      func() time.Time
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
	}
	return nil
}
