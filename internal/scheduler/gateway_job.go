package scheduler

import (
	"context"
	"time"

	"github.com/craftero/craftero/internal/alerts"
	"github.com/craftero/craftero/internal/db"
)

// GatewayJob confere a saúde do acesso aos apps: com apps protegidos, o login dos apps precisa estar configurado e
// responder, e o gateway precisa estar avisando (heartbeat). Falhas viram o alerta "app_login_unavailable".
type GatewayJob struct {
	DB     *db.DB
	Alerts *alerts.Service
	// ProtectedApps conta os apps protegidos da organização.
	ProtectedApps func(ctx context.Context, orgID string) (int, error)
	// LoginProblem devolve o motivo de o login dos apps não funcionar ("" = funciona).
	LoginProblem func(ctx context.Context, orgID string) string
	// GatewayEnabled diz se o gateway está configurado; GatewayAlive, se avisou dentro do prazo.
	GatewayEnabled bool
	GatewayAlive   func(within time.Duration) bool
	// Grace é o tempo de silêncio do gateway tolerado (padrão 3 min).
	Grace time.Duration
}

// Run é a tarefa do agendador.
func (j *GatewayJob) Run(ctx context.Context) error {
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
	grace := j.Grace
	if grace <= 0 {
		grace = 3 * time.Minute
	}
	for _, org := range orgs {
		n, err := j.ProtectedApps(ctx, org)
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		reason := ""
		if !j.GatewayEnabled {
			reason = "gateway_not_configured"
		} else {
			if j.LoginProblem != nil {
				reason = j.LoginProblem(ctx, org)
			}
			if reason == "" && j.GatewayAlive != nil && !j.GatewayAlive(grace) {
				reason = "gateway_silent"
			}
		}
		if reason != "" {
			if err := j.Alerts.Create(ctx, alerts.Alert{OrgID: org, Kind: alerts.KindAppLoginDown, Severity: alerts.SeverityHigh,
				MessageKey: "alert.app_login_unavailable", Params: map[string]any{"reason": reason}}); err != nil {
				return err
			}
		}
	}
	return nil
}
