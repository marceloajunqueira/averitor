package platform

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/averitor/averitor/internal/db"
)

// Configurações da plataforma com padrão (platform_settings.value guarda o texto do número).
const (
	SettingInviteHours      = "invite_hours"
	SettingAliasDays        = "alias_days"
	SettingRemovalDays      = "tenant_removal_days"
	SettingSupportIdleMin   = "support_idle_minutes"
	SettingSupportMaxHours  = "support_max_hours"
	defaultInviteHours      = 72
	defaultAliasDays        = 30
	defaultTenantRemovalDay = 30
	defaultSupportIdleMin   = 30
	defaultSupportMaxHours  = 4
)

var settingDefaults = map[string]int{SettingInviteHours: defaultInviteHours, SettingAliasDays: defaultAliasDays, SettingRemovalDays: defaultTenantRemovalDay,
	SettingSupportIdleMin: defaultSupportIdleMin, SettingSupportMaxHours: defaultSupportMaxHours}

// IntSetting lê uma configuração numérica da plataforma, com o padrão quando não há valor válido.
func IntSetting(ctx context.Context, plat *db.DB, key string) int {
	var raw string
	err := plat.Read.QueryRowContext(ctx, `SELECT value FROM platform_settings WHERE key = ?`, key).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return settingDefaults[key]
	}
	if n, perr := strconv.Atoi(raw); perr == nil && n > 0 {
		return n
	}
	return settingDefaults[key]
}
