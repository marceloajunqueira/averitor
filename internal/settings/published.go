package settings

import (
	"context"
	"encoding/json"
)

const keyPublishedBackup = "published_backup"

// PublishedBackup é a configuração do backup dos apps publicados (spec 007): por quantos dias guardar (0 desliga), a hora do backup diário
// e onde guardar. É independente da dos ambientes de edição; enquanto nunca foi gravada (Custom = false) vale a dos ambientes, para quem
// já usava um destino não precisar reconfigurar. Fica em chave própria de org_settings: o PUT /settings regrava o JSON geral inteiro.
type PublishedBackup struct {
	RetentionDays int    `json:"retentionDays"`
	Hour          int    `json:"hour"`
	Storage       string `json:"storage"`
	ConnectionID  string `json:"connectionId"`
	// Custom diz se a configuração foi gravada para os apps publicados (falso = espelha a dos ambientes).
	Custom bool `json:"custom"`
}

func (p *PublishedBackup) validate() error {
	if p.Storage == "" {
		p.Storage = StorageLocal
	}
	switch p.Storage {
	case StorageLocal:
		p.ConnectionID = ""
	case StorageExternal, StorageBoth:
		if p.ConnectionID == "" {
			return &FieldError{Field: "connectionId", Reason: "obrigatório com backup externo"}
		}
	default:
		return &FieldError{Field: "storage", Reason: "valor desconhecido"}
	}
	if p.RetentionDays < 0 || p.RetentionDays > 365 {
		return &FieldError{Field: "retentionDays", Reason: "fora da faixa 0 a 365"}
	}
	if p.Hour < 0 || p.Hour > 23 {
		return &FieldError{Field: "hour", Reason: "fora da faixa 0 a 23"}
	}
	return nil
}

// PublishedBackup devolve a configuração efetiva do backup dos apps publicados: a gravada ou, se nunca gravada, a dos ambientes.
func (s *Service) PublishedBackup(ctx context.Context, orgID string) (PublishedBackup, error) {
	raw, err := s.load(ctx, orgID, keyPublishedBackup)
	if err != nil {
		return PublishedBackup{}, err
	}
	if raw != nil {
		var out PublishedBackup
		if err := json.Unmarshal(raw, &out); err == nil {
			out.Custom = true
			return out, nil
		}
	}
	st, err := s.Get(ctx, orgID)
	if err != nil {
		return PublishedBackup{}, err
	}
	return PublishedBackup{RetentionDays: st.BackupRetentionDays, Hour: st.BackupHour, Storage: st.BackupStorage, ConnectionID: st.BackupConnectionID}, nil
}

// SavePublishedBackup valida e grava a configuração própria dos apps publicados.
func (s *Service) SavePublishedBackup(ctx context.Context, orgID string, in PublishedBackup) (PublishedBackup, error) {
	if err := in.validate(); err != nil {
		return PublishedBackup{}, err
	}
	in.Custom = true
	raw, _ := json.Marshal(in)
	return in, s.store(ctx, orgID, keyPublishedBackup, raw)
}
