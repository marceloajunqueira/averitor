package instancebackup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/settings"
)

// PlatformOrg é o "org" das conexões de backup da central (tabela connections do platform.db).
const PlatformOrg = "platform"

const (
	settingsKey = "instance_backup"
	defaultKey  = "default_backup"
)

// DefaultSettings é o Averitor Padrão da central: a integração de backup que recebe o backup de quem escolhe o Padrão (os tenants
// e a própria central). Vazio = a pasta de backups do servidor.
type DefaultSettings struct {
	ConnectionID string `json:"connectionId"`
}

// GetDefault devolve o destino do Averitor Padrão (vazio quando nunca foi escolhido).
func (s *PlatformStore) GetDefault(ctx context.Context) (DefaultSettings, error) {
	var out DefaultSettings
	var raw string
	err := s.DB.Read.QueryRowContext(ctx, `SELECT value FROM platform_settings WHERE key = ?`, defaultKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return DefaultSettings{}, fmt.Errorf("destino do Averitor Padrão inválido: %w", err)
	}
	return out, nil
}

// SaveDefault grava o destino do Averitor Padrão; quem chama confere que a conexão existe.
func (s *PlatformStore) SaveDefault(ctx context.Context, in DefaultSettings) error {
	raw, _ := json.Marshal(in)
	_, err := s.DB.Write.ExecContext(ctx,
		`INSERT INTO platform_settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, defaultKey, string(raw))
	return err
}

// TenantStandard é o Averitor Padrão visto por um tenant (backups.DefaultDestination): o destino externo da central com uma pasta só do
// tenant, ou nenhum destino (a pasta do servidor) quando a central não escolheu integração. A pasta do tenant leva o slug (layout da spec
// 007): no Drive é achada pelo id do tenant e nomeada pelo slug (renomeada quando o slug muda); no S3 o caminho é literal e fica com o slug
// do primeiro uso (tenants.backup_folder), que não muda junto com o slug para nunca perder o acesso aos backups já feitos.
type TenantStandard struct {
	Settings *PlatformStore
	Remotes  Remotes
	Plat     *db.DB

	applied sync.Map // orgID -> slug com que a pasta do Drive foi nomeada nesta execução
}

// base monta o destino da central; configured diz se a central escolheu uma integração (mesmo que ela não monte, e então err explica).
func (t *TenantStandard) base(ctx context.Context) (store offsite.Store, configured bool, err error) {
	def, err := t.Settings.GetDefault(ctx)
	if err != nil || def.ConnectionID == "" {
		return nil, false, err
	}
	store, err = t.Remotes.Store(ctx, PlatformOrg, def.ConnectionID)
	return store, true, err
}

// folder devolve o slug do tenant e o nome fixo da pasta dele nos destinos de caminho literal (gravado no primeiro uso).
func (t *TenantStandard) folder(ctx context.Context, orgID string) (slug, folder, name string, err error) {
	err = t.Plat.Read.QueryRowContext(ctx, `SELECT slug, name, COALESCE(backup_folder, '') FROM tenants WHERE id = ?`, orgID).Scan(&slug, &name, &folder)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", nil
	}
	if err != nil {
		return "", "", "", err
	}
	if folder == "" && slug != "" {
		if _, err = t.Plat.Write.ExecContext(ctx, `UPDATE tenants SET backup_folder = ? WHERE id = ? AND backup_folder IS NULL`, slug, orgID); err != nil {
			return "", "", "", err
		}
		folder = slug
	}
	return slug, folder, name, nil
}

// Store devolve o destino do tenant orgID (o id da organização é o id do tenant) no layout novo: raiz do tenant com o slug.
func (t *TenantStandard) Store(ctx context.Context, orgID string) (offsite.Store, string, error) {
	store, configured, err := t.base(ctx)
	if !configured {
		return nil, "", err
	}
	if err != nil {
		return nil, StandardName, err
	}
	slug, folder, name, err := t.folder(ctx, orgID)
	if err != nil {
		return nil, StandardName, err
	}
	label := firstNonEmpty(slug, name)
	scoped := offsite.ScopedFolder(store, orgID, label, firstNonEmpty(folder, slug))
	if rn, ok := scoped.(offsite.ScopeRenamer); ok && slug != "" {
		if prev, _ := t.applied.Load(orgID); prev != slug {
			if rn.RenameScope(ctx, slug) == nil { // melhor esforço: se falhar, tenta de novo na próxima vez
				t.applied.Store(orgID, slug)
			}
		}
	}
	return scoped, StandardName, nil
}

// LegacyStore devolve o destino como era antes do layout novo (pasta do tenant pelo id), para os backups antigos continuarem visíveis até
// a migração (backups.LegacyDefault).
func (t *TenantStandard) LegacyStore(ctx context.Context, orgID string) (offsite.Store, error) {
	store, _, err := t.base(ctx)
	if err != nil || store == nil {
		return nil, err
	}
	var name string
	_ = t.Plat.Read.QueryRowContext(ctx, `SELECT name FROM tenants WHERE id = ?`, orgID).Scan(&name)
	return offsite.Scoped(store, orgID, name), nil
}

// Sync reaplica o nome da pasta do tenant no destino (depois de o slug mudar); sem destino externo, não faz nada.
func (t *TenantStandard) Sync(ctx context.Context, orgID string) {
	_, _, _ = t.Store(ctx, orgID)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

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

// StandardName é como o Averitor Padrão aparece nas telas.
const StandardName = "Averitor Padrão"

// standard devolve o destino externo do Averitor Padrão (store nil = a pasta do servidor).
type standard func(ctx context.Context) (offsite.Store, error)

// build monta o destino: o Padrão (pasta do servidor ou destino externo da central) e/ou a integração própria. Storage fica sendo
// onde os arquivos vão de fato.
func build(ctx context.Context, rem Remotes, std standard, orgID string, retention, hour int, storage, connID string) *Settings {
	st := &Settings{RetentionDays: retention, Hour: hour, Storage: settings.StorageLocal}
	own := rem != nil && connID != "" && (storage == settings.StorageExternal || storage == settings.StorageBoth)
	padrao := !own || storage == settings.StorageBoth
	var stores []offsite.Named
	var errs []error
	add := func(name string, store offsite.Store, err error) {
		if err != nil {
			errs = append(errs, err)
			return
		}
		stores = append(stores, offsite.Named{Name: name, Store: store})
	}
	standardExternal := false
	if padrao && std != nil {
		store, err := std(ctx)
		if err != nil || store != nil {
			standardExternal = true
			add(StandardName, store, err)
		}
	}
	if own {
		store, err := rem.Store(ctx, orgID, connID)
		add(rem.Name(ctx, orgID, connID), store, err)
	}
	switch {
	case !own && !standardExternal:
		return st
	case padrao && !standardExternal:
		st.Storage = settings.StorageBoth
	default:
		st.Storage = settings.StorageExternal
	}
	names := make([]string, len(stores))
	for i, n := range stores {
		names[i] = n.Name
	}
	st.ExternalName = offsite.JoinNames(names...)
	if st.StoreErr = errors.Join(errs...); st.StoreErr == nil {
		st.Store = offsite.Fan(stores)
	}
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
		return build(ctx, rem, nil, tenantID, st.BackupRetentionDays, st.BackupHour, st.BackupStorage, st.BackupConnectionID), nil
	}
}

// MultiSettings lê as configurações próprias da central e monta o destino com as conexões do platform.db.
func MultiSettings(store *PlatformStore, rem Remotes) func(ctx context.Context) (*Settings, error) {
	return func(ctx context.Context) (*Settings, error) {
		p, err := store.Get(ctx)
		if err != nil {
			return nil, err
		}
		std := func(ctx context.Context) (offsite.Store, error) {
			def, err := store.GetDefault(ctx)
			if err != nil || def.ConnectionID == "" {
				return nil, err
			}
			return rem.Store(ctx, PlatformOrg, def.ConnectionID)
		}
		return build(ctx, rem, std, PlatformOrg, p.BackupRetentionDays, p.BackupHour, p.BackupStorage, p.BackupConnectionID), nil
	}
}
