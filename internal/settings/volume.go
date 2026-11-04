package settings

import (
	"context"
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// Limites de volumes dos apps publicados e estado do layout de pastas dos backups ficam em chaves próprias de org_settings: o
// PUT /settings regrava o JSON geral inteiro e apagaria estes valores.
const (
	keyVolumeLimits = "volume_limits"
	keyBackupLayout = "backup_layout"
)

// Limites de tamanho dos volumes por app (spec 007, FR-022).
const (
	DefaultVolumeLimitBytes int64 = 5 << 30
	MinVolumeLimitBytes     int64 = 100 << 20
	MaxVolumeLimitBytes     int64 = 2 << 40
	MaxVolumeContactLen           = 200
)

// Versões do layout de pastas dos backups: v1 tem uma pasta por app na raiz; v2 separa workspaces/ e apps/.
const (
	LayoutV1 = "v1"
	LayoutV2 = "v2"
	// LayoutStandard é a chave do Averitor Padrão no mapa de layout; as integrações próprias usam o id da conexão.
	LayoutStandard = "padrao"
)

// VolumeLimits é o padrão de limite de volumes do tenant (no standalone, da instalação) e o contato de quem aumenta o limite.
type VolumeLimits struct {
	DefaultBytes int64  `json:"defaultBytes"`
	Contact      string `json:"contact"`
}

// ValidVolumeLimit confere a faixa aceita para um limite de volumes, em bytes.
func ValidVolumeLimit(b int64) error {
	if b < MinVolumeLimitBytes || b > MaxVolumeLimitBytes {
		return &FieldError{Field: "volumeLimitBytes", Reason: fmt.Sprintf("fora da faixa %d a %d bytes", MinVolumeLimitBytes, MaxVolumeLimitBytes)}
	}
	return nil
}

// ValidVolumeContact confere o texto de contato (até 200 caracteres).
func ValidVolumeContact(c string) error {
	if utf8.RuneCountInString(c) > MaxVolumeContactLen {
		return &FieldError{Field: "volumeLimitContact", Reason: fmt.Sprintf("mais de %d caracteres", MaxVolumeContactLen)}
	}
	return nil
}

// VolumeLimits devolve o limite padrão (5 GB quando nunca gravado) e o contato.
func (s *Service) VolumeLimits(ctx context.Context, orgID string) (VolumeLimits, error) {
	out := VolumeLimits{DefaultBytes: DefaultVolumeLimitBytes}
	raw, err := s.load(ctx, orgID, keyVolumeLimits)
	if err != nil || raw == nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return VolumeLimits{DefaultBytes: DefaultVolumeLimitBytes}, err
	}
	if out.DefaultBytes == 0 {
		out.DefaultBytes = DefaultVolumeLimitBytes
	}
	return out, nil
}

// SaveVolumeLimits grava o limite padrão e o contato depois de validar a faixa.
func (s *Service) SaveVolumeLimits(ctx context.Context, orgID string, in VolumeLimits) (VolumeLimits, error) {
	if in.DefaultBytes == 0 {
		in.DefaultBytes = DefaultVolumeLimitBytes
	}
	if err := ValidVolumeLimit(in.DefaultBytes); err != nil {
		return VolumeLimits{}, err
	}
	if err := ValidVolumeContact(in.Contact); err != nil {
		return VolumeLimits{}, err
	}
	raw, _ := json.Marshal(in)
	return in, s.store(ctx, orgID, keyVolumeLimits, raw)
}

// BackupLayout devolve a versão do layout de pastas de cada destino (LayoutStandard ou id da conexão); destino sem registro está em v1.
func (s *Service) BackupLayout(ctx context.Context, orgID string) (map[string]string, error) {
	out := map[string]string{}
	raw, err := s.load(ctx, orgID, keyBackupLayout)
	if err != nil || raw == nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]string{}, err
	}
	return out, nil
}

// SetBackupLayout marca a versão do layout de um destino.
func (s *Service) SetBackupLayout(ctx context.Context, orgID, dest, version string) error {
	if dest == "" || (version != LayoutV1 && version != LayoutV2) {
		return &FieldError{Field: "backupLayout", Reason: "destino ou versão inválidos"}
	}
	cur, err := s.BackupLayout(ctx, orgID)
	if err != nil {
		return err
	}
	cur[dest] = version
	raw, _ := json.Marshal(cur)
	return s.store(ctx, orgID, keyBackupLayout, raw)
}
