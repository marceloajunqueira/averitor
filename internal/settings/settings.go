// Package settings guarda as configurações da organização (tempos e limites dos ambientes e retenção).
// Chaves de IA, sufixo de domínio e domínios de e-mail ficam, respectivamente, em aikeys e nas conexões.
package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/i18n"
)

const keyGeneral = "general"

// Onde guardar os backups: só no servidor, só na integração de backup externo ou nos dois.
const (
	StorageLocal    = "local"
	StorageExternal = "external"
	StorageBoth     = "both"
)

var ErrInvalid = errors.New("configuração inválida")

// Settings são os valores configuráveis pelo admin.
type Settings struct {
	TTLMinutes           int `json:"ttlMinutes"`
	WindowIdleMinutes    int `json:"windowIdleMinutes"`
	GraceMinutes         int `json:"graceMinutes"`
	MaxRunning           int `json:"maxRunning"`
	AuditRetentionMonths int `json:"auditRetentionMonths"`
	MetricsRetentionDays int `json:"metricsRetentionDays"`

	// Gestão da publicação (spec 002).
	AppLoginConnectionID        string `json:"appLoginConnectionId"`
	AppSessionHours             int    `json:"appSessionHours"`
	RevocationMinutes           int    `json:"revocationMinutes"`
	PublicationLogRetentionDays int    `json:"publicationLogRetentionDays"`
	PublicationLogMaxKB         int    `json:"publicationLogMaxKB"`
	PublicationsPerApp          int    `json:"publicationsPerApp"`

	// Backup diário da pasta de dados dos apps: BackupRetentionDays é por quantos dias guardar (0 desliga) e BackupHour,
	// a hora do dia (0 a 23, no fuso do servidor) em que ele roda.
	BackupRetentionDays int `json:"backupRetentionDays"`
	BackupHour          int `json:"backupHour"`
	// BackupStorage diz onde os backups ficam (local, external ou both); com external ou both, BackupConnectionID é a
	// conexão de backup externo que recebe as cópias.
	BackupStorage      string `json:"backupStorage"`
	BackupConnectionID string `json:"backupConnectionId"`

	// Limites padrão dos ambientes cujas Receitas não definem memória, CPU ou disco. Valem na próxima vez que o ambiente liga.
	DefaultMemoryMB int     `json:"defaultMemoryMB"`
	DefaultCPUs     float64 `json:"defaultCpus"`
	DefaultDiskMB   int     `json:"defaultDiskMB"`

	// Language é o idioma do Averitor e dos ambientes (spec 003); ausente nos JSONs antigos vale pt-BR.
	Language string `json:"language"`
}

// Defaults são os valores da instalação.
func Defaults() Settings {
	return Settings{
		TTLMinutes: 4 * 60, WindowIdleMinutes: 60, GraceMinutes: 5,
		MaxRunning: 20, AuditRetentionMonths: 12, MetricsRetentionDays: 7,
		AppSessionHours: 8, RevocationMinutes: 5, PublicationLogRetentionDays: 30, PublicationLogMaxKB: 256, PublicationsPerApp: 50,
		BackupRetentionDays: 7, BackupHour: 3, BackupStorage: StorageLocal,
		DefaultMemoryMB: 2048, DefaultCPUs: 1, DefaultDiskMB: 2048,
		Language: i18n.Default,
	}
}

// Service lê e grava org_settings.
type Service struct{ db *db.DB }

// New cria o serviço.
func New(d *db.DB) *Service { return &Service{db: d} }

func (s *Service) load(ctx context.Context, orgID, key string) ([]byte, error) {
	var v []byte
	err := s.db.Read.QueryRowContext(ctx, `SELECT value FROM org_settings WHERE org_id=? AND key=?`, orgID, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (s *Service) store(ctx context.Context, orgID, key string, v []byte) error {
	_, err := s.db.Write.ExecContext(ctx,
		`INSERT INTO org_settings (org_id, key, value) VALUES (?,?,?)
		 ON CONFLICT(org_id, key) DO UPDATE SET value=excluded.value`, orgID, key, v)
	return err
}

// Get devolve as configurações com os padrões nos campos que nunca foram gravados.
func (s *Service) Get(ctx context.Context, orgID string) (*Settings, error) {
	out := Defaults()
	raw, err := s.load(ctx, orgID, keyGeneral)
	if err != nil {
		return nil, err
	}
	if raw != nil {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

// LegacyAllowedDomains devolve os domínios de e-mail que antes ficavam nas configurações gerais; serve só para
// levá-los à conexão de login criada na primeira inicialização.
func (s *Service) LegacyAllowedDomains(ctx context.Context, orgID string) ([]string, error) {
	raw, err := s.load(ctx, orgID, keyGeneral)
	if err != nil || raw == nil {
		return nil, err
	}
	var old struct {
		Domains []string `json:"allowedEmailDomains"`
	}
	if err := json.Unmarshal(raw, &old); err != nil {
		return nil, err
	}
	return old.Domains, nil
}

func normalize(st *Settings) error {
	def := Defaults()
	fill := func(v *int, d int) {
		if *v == 0 {
			*v = d
		}
	}
	fill(&st.TTLMinutes, def.TTLMinutes)
	fill(&st.WindowIdleMinutes, def.WindowIdleMinutes)
	fill(&st.GraceMinutes, def.GraceMinutes)
	fill(&st.MaxRunning, def.MaxRunning)
	fill(&st.AuditRetentionMonths, def.AuditRetentionMonths)
	fill(&st.MetricsRetentionDays, def.MetricsRetentionDays)
	fill(&st.AppSessionHours, def.AppSessionHours)
	fill(&st.RevocationMinutes, def.RevocationMinutes)
	fill(&st.PublicationLogRetentionDays, def.PublicationLogRetentionDays)
	fill(&st.PublicationLogMaxKB, def.PublicationLogMaxKB)
	fill(&st.PublicationsPerApp, def.PublicationsPerApp)
	fill(&st.DefaultMemoryMB, def.DefaultMemoryMB)
	fill(&st.DefaultDiskMB, def.DefaultDiskMB)
	if st.DefaultCPUs == 0 {
		st.DefaultCPUs = def.DefaultCPUs
	}
	if st.DefaultCPUs < 0.1 || st.DefaultCPUs > 64 {
		return &FieldError{Field: "defaultCpus", Reason: "fora da faixa 0,1 a 64"}
	}
	if st.BackupStorage == "" {
		st.BackupStorage = StorageLocal
	}
	switch st.BackupStorage {
	case StorageLocal:
	case StorageExternal, StorageBoth:
		if st.BackupConnectionID == "" {
			return &FieldError{Field: "backupConnectionId", Reason: "obrigatório com backup externo"}
		}
	default:
		return &FieldError{Field: "backupStorage", Reason: "valor desconhecido"}
	}
	if st.Language == "" {
		st.Language = def.Language
	}
	if !i18n.Valid(st.Language) {
		return &FieldError{Field: "language", Reason: "idioma não entregue"}
	}
	for _, f := range []struct {
		name     string
		v        int
		min, max int
	}{
		{"appSessionHours", st.AppSessionHours, 1, 72}, {"revocationMinutes", st.RevocationMinutes, 1, 15},
		{"publicationLogRetentionDays", st.PublicationLogRetentionDays, 7, 180}, {"publicationLogMaxKB", st.PublicationLogMaxKB, 64, 1024},
		{"publicationsPerApp", st.PublicationsPerApp, 10, 200},
		{"backupRetentionDays", st.BackupRetentionDays, 0, 365}, {"backupHour", st.BackupHour, 0, 23},
		{"defaultMemoryMB", st.DefaultMemoryMB, 256, 262144}, {"defaultDiskMB", st.DefaultDiskMB, 100, 4194304},
	} {
		if f.v < f.min || f.v > f.max {
			return &FieldError{Field: f.name, Reason: fmt.Sprintf("fora da faixa %d a %d", f.min, f.max)}
		}
	}
	for _, f := range []struct {
		name string
		v    int
	}{
		{"ttlMinutes", st.TTLMinutes}, {"windowIdleMinutes", st.WindowIdleMinutes}, {"graceMinutes", st.GraceMinutes},
		{"maxRunning", st.MaxRunning}, {"auditRetentionMonths", st.AuditRetentionMonths}, {"metricsRetentionDays", st.MetricsRetentionDays},
	} {
		if f.v < 0 {
			return &FieldError{Field: f.name, Reason: "negativo"}
		}
	}
	return nil
}

// Save grava as configurações.
func (s *Service) Save(ctx context.Context, orgID string, in Settings) (*Settings, error) {
	if err := normalize(&in); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	if err := s.store(ctx, orgID, keyGeneral, raw); err != nil {
		return nil, err
	}
	return &in, nil
}

// FieldError diz qual campo das configurações está inválido; a API devolve o campo em params para a tela apontar.
type FieldError struct {
	Field  string
	Reason string
}

func (e *FieldError) Error() string { return fmt.Sprintf("%v: %s (%s)", ErrInvalid, e.Field, e.Reason) }
func (e *FieldError) Unwrap() error { return ErrInvalid }

// Flag diz se uma marca interna (por exemplo, "Receita padrão já semeada") foi gravada.
func (s *Service) Flag(ctx context.Context, orgID, key string) (bool, error) {
	v, err := s.load(ctx, orgID, "flag:"+key)
	return len(v) > 0, err
}

// SetFlag grava a marca interna.
func (s *Service) SetFlag(ctx context.Context, orgID, key string) error {
	return s.store(ctx, orgID, "flag:"+key, []byte("1"))
}
