package instancebackup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/settings"
)

// PlatformOrg é o "org" das conexões de backup da central (tabela connections do platform.db).
const PlatformOrg = "platform"

const settingsKey = "instance_backup"

// PlatformSettings são as configurações do backup do Averitor no multi-tenant, as mesmas que o standalone tem nas configurações dos
// apps: prazo, hora e onde guardar. Os nomes do JSON são os de settings.Settings.
type PlatformSettings struct {
	BackupRetentionDays int    `json:"backupRetentionDays"`
	BackupHour          int    `json:"backupHour"`
	BackupStorage       string `json:"backupStorage"`
	BackupConnectionID  string `json:"backupConnectionId"`
}

// PlatformDefaults são os padrões, iguais aos dos apps.
func PlatformDefaults() PlatformSettings {
	d := settings.Defaults()
	return PlatformSettings{BackupRetentionDays: d.BackupRetentionDays, BackupHour: d.BackupHour, BackupStorage: settings.StorageLocal}
}

// Validate confere as faixas e o destino; erro de campo vem como *settings.FieldError.
func (p *PlatformSettings) Validate() error {
	if p.BackupStorage == "" {
		p.BackupStorage = settings.StorageLocal
	}
	if p.BackupRetentionDays < 0 || p.BackupRetentionDays > 365 {
		return &settings.FieldError{Field: "backupRetentionDays", Reason: "fora da faixa 0 a 365"}
	}
	if p.BackupHour < 0 || p.BackupHour > 23 {
		return &settings.FieldError{Field: "backupHour", Reason: "fora da faixa 0 a 23"}
	}
	switch p.BackupStorage {
	case settings.StorageLocal:
	case settings.StorageExternal, settings.StorageBoth:
		if p.BackupConnectionID == "" {
			return &settings.FieldError{Field: "backupConnectionId", Reason: "obrigatório com backup externo"}
		}
	default:
		return &settings.FieldError{Field: "backupStorage", Reason: "valor desconhecido"}
	}
	return nil
}

// PlatformStore lê e grava PlatformSettings em platform_settings.
type PlatformStore struct{ DB *db.DB }

// Get devolve as configurações, com os padrões nos campos nunca gravados.
func (s *PlatformStore) Get(ctx context.Context) (PlatformSettings, error) {
	out := PlatformDefaults()
	var raw string
	err := s.DB.Read.QueryRowContext(ctx, `SELECT value FROM platform_settings WHERE key = ?`, settingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return PlatformDefaults(), fmt.Errorf("configuração do backup do Averitor inválida: %w", err)
	}
	return out, nil
}

// Save valida e grava.
func (s *PlatformStore) Save(ctx context.Context, in PlatformSettings) (PlatformSettings, error) {
	if err := in.Validate(); err != nil {
		return in, err
	}
	raw, _ := json.Marshal(in)
	_, err := s.DB.Write.ExecContext(ctx,
		`INSERT INTO platform_settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, settingsKey, string(raw))
	return in, err
}

// Remotes monta o destino externo de uma conexão (offsite.Resolver).
type Remotes interface {
	Store(ctx context.Context, orgID, connID string) (offsite.Store, error)
	Name(ctx context.Context, orgID, connID string) string
}

func build(ctx context.Context, rem Remotes, orgID string, retention, hour int, storage, connID string) *Settings {
	st := &Settings{RetentionDays: retention, Hour: hour, Storage: storage}
	if rem == nil || storage == settings.StorageLocal || storage == "" || connID == "" {
		st.Storage = settings.StorageLocal
		return st
	}
	st.ExternalName = rem.Name(ctx, orgID, connID)
	st.Store, st.StoreErr = rem.Store(ctx, orgID, connID)
	return st
}

// StandaloneSettings lê as configurações dos apps (prazo, hora e destino) do tenant único: o backup do Averitor segue as mesmas.
func StandaloneSettings(set *settings.Service, rem Remotes, tenantID string) func(ctx context.Context) (*Settings, error) {
	return func(ctx context.Context) (*Settings, error) {
		ctx = orgctx.With(ctx, tenantID)
		st, err := set.Get(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		return build(ctx, rem, tenantID, st.BackupRetentionDays, st.BackupHour, st.BackupStorage, st.BackupConnectionID), nil
	}
}

// MultiSettings lê as configurações próprias da central e monta o destino com as conexões do platform.db.
func MultiSettings(store *PlatformStore, rem Remotes) func(ctx context.Context) (*Settings, error) {
	return func(ctx context.Context) (*Settings, error) {
		p, err := store.Get(ctx)
		if err != nil {
			return nil, err
		}
		return build(ctx, rem, PlatformOrg, p.BackupRetentionDays, p.BackupHour, p.BackupStorage, p.BackupConnectionID), nil
	}
}
