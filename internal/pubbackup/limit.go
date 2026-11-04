package pubbackup

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/settings"
)

// Origem do limite efetivo de um app.
const (
	LimitFromApp     = "app"
	LimitFromTenant  = "tenant"
	LimitFromDefault = "default"
)

// LimitSource resolve o padrão e a exceção por tenant do limite de volumes. No standalone o padrão vem das configurações da instalação e
// não há exceção por tenant; no multi-tenant os dois vêm da central (platform.db).
type LimitSource interface {
	// Defaults devolve o limite padrão (bytes) e o contato de quem aumenta o limite.
	Defaults(ctx context.Context, orgID string) (defaultBytes int64, contact string, err error)
	// TenantLimit devolve a exceção do tenant; nil quando não há.
	TenantLimit(ctx context.Context, orgID string) (*int64, error)
}

// EffectiveLimit é o limite de volumes aplicável a um app e de onde ele vem.
type EffectiveLimit struct {
	Bytes   int64
	Source  string // app, tenant ou default
	Contact string
}

// Limiter calcula o limite aplicável: exceção do app > exceção do tenant > padrão global.
type Limiter struct {
	Repo   *Repo
	Source LimitSource
}

// For devolve o limite efetivo do app.
func (l *Limiter) For(ctx context.Context, orgID, appID string) (EffectiveLimit, error) {
	def, contact, err := l.Source.Defaults(ctx, orgID)
	if err != nil {
		return EffectiveLimit{}, err
	}
	if def <= 0 {
		def = settings.DefaultVolumeLimitBytes
	}
	out := EffectiveLimit{Bytes: def, Source: LimitFromDefault, Contact: contact}
	if t, err := l.Source.TenantLimit(ctx, orgID); err != nil {
		return out, err
	} else if t != nil && *t > 0 {
		out.Bytes, out.Source = *t, LimitFromTenant
	}
	s, err := l.Repo.Settings(ctx, appID)
	if err != nil {
		return out, err
	}
	if s.LimitBytes != nil && *s.LimitBytes > 0 {
		out.Bytes, out.Source = *s.LimitBytes, LimitFromApp
	}
	return out, nil
}

// Faixas de uso do limite (as mesmas das cotas da central): 0, 80 ou 100.
const (
	Band0   = 0
	Band80  = 80
	Band100 = 100
)

// Band diz em que faixa está o uso: 100 a partir do limite, 80 a partir de 80% dele, senão 0. Sem limite (≤ 0) é sempre 0.
func Band(used, limit int64) int {
	switch {
	case limit <= 0 || used < 0:
		return Band0
	case used >= limit:
		return Band100
	case used*100 >= limit*80:
		return Band80
	}
	return Band0
}

// StandaloneLimits lê o padrão das configurações da instalação (settings.Service.VolumeLimits); não há exceção por tenant.
type StandaloneLimits struct{ Settings *settings.Service }

// Defaults implementa LimitSource.
func (s StandaloneLimits) Defaults(ctx context.Context, orgID string) (int64, string, error) {
	v, err := s.Settings.VolumeLimits(ctx, orgID)
	return v.DefaultBytes, v.Contact, err
}

// TenantLimit implementa LimitSource: o standalone não tem exceção por tenant.
func (StandaloneLimits) TenantLimit(context.Context, string) (*int64, error) { return nil, nil }

// Chaves de platform_settings com o limite padrão e o contato da central.
const (
	platformDefaultKey = "volume_limit_default_bytes"
	platformContactKey = "volume_limit_contact"
)

// PlatformLimits lê o padrão e as exceções por tenant da central (platform.db): o padrão e o contato em platform_settings e a exceção em
// tenants.volume_limit_bytes. O id da organização é o id do tenant.
type PlatformLimits struct{ DB *db.DB }

func (p PlatformLimits) setting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := p.DB.Read.QueryRowContext(ctx, `SELECT value FROM platform_settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (p PlatformLimits) put(ctx context.Context, key, value string) error {
	_, err := p.DB.Write.ExecContext(ctx,
		`INSERT INTO platform_settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Defaults implementa LimitSource (5 GB quando a central nunca definiu).
func (p PlatformLimits) Defaults(ctx context.Context, _ string) (int64, string, error) {
	def := settings.DefaultVolumeLimitBytes
	if v, ok, err := p.setting(ctx, platformDefaultKey); err != nil {
		return 0, "", err
	} else if ok {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			def = n
		}
	}
	contact, _, err := p.setting(ctx, platformContactKey)
	return def, contact, err
}

// SaveDefaults grava o padrão da central e o contato depois de validar a faixa e o tamanho do texto.
func (p PlatformLimits) SaveDefaults(ctx context.Context, bytes int64, contact string) error {
	if bytes == 0 {
		bytes = settings.DefaultVolumeLimitBytes
	}
	if err := settings.ValidVolumeLimit(bytes); err != nil {
		return err
	}
	if err := settings.ValidVolumeContact(contact); err != nil {
		return err
	}
	if err := p.put(ctx, platformDefaultKey, strconv.FormatInt(bytes, 10)); err != nil {
		return err
	}
	return p.put(ctx, platformContactKey, contact)
}

// TenantLimit implementa LimitSource.
func (p PlatformLimits) TenantLimit(ctx context.Context, tenantID string) (*int64, error) {
	var v sql.NullInt64
	err := p.DB.Read.QueryRowContext(ctx, `SELECT volume_limit_bytes FROM tenants WHERE id = ?`, tenantID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !v.Valid) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	n := v.Int64
	return &n, nil
}

// SetTenantLimit grava (ou, com nil, remove) a exceção do tenant; recusa tenant inexistente.
func (p PlatformLimits) SetTenantLimit(ctx context.Context, tenantID string, bytes *int64) error {
	var v any
	if bytes != nil {
		if err := settings.ValidVolumeLimit(*bytes); err != nil {
			return err
		}
		v = *bytes
	}
	res, err := p.DB.Write.ExecContext(ctx, `UPDATE tenants SET volume_limit_bytes = ? WHERE id = ?`, v, tenantID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
