// Package alerts é o painel de alertas do admin (único canal de aviso na v1, FR-030a).
package alerts

import (
	"context"
	"encoding/json"

	"github.com/averitor/averitor/internal/db"
)

const (
	KindAIKeyInvalid      = "ai_key_invalid"
	KindPublicationFailed = "publication_failed"
	KindSecretExposed     = "secret_exposed"
	KindCapacityFull      = "capacity_full"
	KindProviderError     = "provider_error"
	KindDiskLimit         = "disk_limit"
	KindEnvMissing        = "env_missing"
	KindDrift             = "drift"
	KindAppLoginDown      = "app_login_unavailable"
	// Agentes de código de conversa (spec 003): chave de IA incompatível (a abertura é bloqueada) e falha ao iniciar.
	KindAgentIncompatible = "agent_incompatible"
	KindAgentStartFailed  = "agent_start_failed"
	// Backup da pasta de dados do app que não terminou (automático, manual ou ao restaurar).
	KindBackupFailed = "backup_failed"
	// Backup e limite de volumes dos apps publicados (spec 007).
	KindPublishedBackupFailed     = "published_backup_failed"
	KindPublishedBackupOverLimit  = "published_backup_over_limit"
	KindPublishedBackupNoCoverage = "published_backup_no_coverage"

	SeverityLow    = "low"
	SeverityMedium = "medium"
	SeverityHigh   = "high"
)

// Alert é um aviso para o admin; message_key é traduzida no cliente.
type Alert struct {
	ID         string         `json:"id"`
	OrgID      string         `json:"-"`
	Kind       string         `json:"kind"`
	AppID      string         `json:"appId,omitempty"`
	Severity   string         `json:"severity"`
	MessageKey string         `json:"messageKey"`
	Params     map[string]any `json:"params,omitempty"`
	CreatedAt  string         `json:"createdAt"`
	ReadAt     string         `json:"readAt,omitempty"`
}

// Service grava e consulta alertas.
type Service struct{ db *db.DB }

func New(d *db.DB) *Service { return &Service{db: d} }

// Create grava o alerta, sem repetir um alerta igual (mesmo tipo e app) ainda não lido.
func (s *Service) Create(ctx context.Context, a Alert) error {
	var dup int
	if err := s.db.Read.QueryRowContext(ctx,
		`SELECT COUNT(1) FROM alerts WHERE org_id = ? AND kind = ? AND COALESCE(app_id, '') = ? AND read_at IS NULL`,
		a.OrgID, a.Kind, a.AppID).Scan(&dup); err != nil {
		return err
	}
	if dup > 0 {
		return nil
	}
	if a.Severity == "" {
		a.Severity = SeverityMedium
	}
	params := "{}"
	if len(a.Params) > 0 {
		b, err := json.Marshal(a.Params)
		if err != nil {
			return err
		}
		params = string(b)
	}
	var appID any
	if a.AppID != "" {
		appID = a.AppID
	}
	_, err := s.db.Write.ExecContext(ctx,
		`INSERT INTO alerts (id, org_id, kind, app_id, severity, message_key, params, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		db.NewID(), a.OrgID, a.Kind, appID, a.Severity, a.MessageKey, params, db.Now())
	return err
}

// List devolve os alertas mais recentes primeiro; unreadOnly filtra os não lidos.
func (s *Service) List(ctx context.Context, orgID string, unreadOnly bool, limit int) ([]Alert, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, kind, COALESCE(app_id, ''), severity, message_key, params, created_at, COALESCE(read_at, '')
		FROM alerts WHERE org_id = ?`
	if unreadOnly {
		q += ` AND read_at IS NULL`
	}
	q += ` ORDER BY created_at DESC, id DESC LIMIT ?`
	rows, err := s.db.Read.QueryContext(ctx, q, orgID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alert
	for rows.Next() {
		var a Alert
		var params string
		if err := rows.Scan(&a.ID, &a.Kind, &a.AppID, &a.Severity, &a.MessageKey, &params, &a.CreatedAt, &a.ReadAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(params), &a.Params)
		a.OrgID = orgID
		out = append(out, a)
	}
	return out, rows.Err()
}

// UnreadCount devolve o contador exibido na barra do admin.
func (s *Service) UnreadCount(ctx context.Context, orgID string) (int, error) {
	var n int
	err := s.db.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM alerts WHERE org_id = ? AND read_at IS NULL`, orgID).Scan(&n)
	return n, err
}

// MarkRead marca o alerta como lido pelo admin.
func (s *Service) MarkRead(ctx context.Context, orgID, id, userID string) error {
	var by any
	if userID != "" {
		by = userID
	}
	_, err := s.db.Write.ExecContext(ctx, `UPDATE alerts SET read_at = ?, read_by = ? WHERE org_id = ? AND id = ? AND read_at IS NULL`, db.Now(), by, orgID, id)
	return err
}
