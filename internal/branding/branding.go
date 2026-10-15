// Package branding guarda a marca da empresa por organização: nome, logotipo, cor principal e textos.
package branding

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/craftero/craftero/internal/db"
	"github.com/craftero/craftero/internal/prompts"
)

const (
	keyBrand = "branding"
	keyLogo  = "branding_logo"

	// MaxLogoBytes é o tamanho máximo do logotipo.
	MaxLogoBytes = 512 << 10
	maxText      = 500
	maxName      = 80
)

var (
	ErrInvalid     = errors.New("marca inválida")
	ErrInvalidLogo = errors.New("logotipo inválido: use PNG, JPEG ou WebP de até 512 KB")
	colorRe        = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// Brand é a marca da empresa exibida nas telas.
type Brand struct {
	Name         string `json:"name"`
	PrimaryColor string `json:"primaryColor"` // #RRGGBB; vazio = cor padrão do Craftero
	Welcome      string `json:"welcome"`      // texto de boas-vindas da tela do user
	Footer       string `json:"footer"`       // texto de apoio (por exemplo, quem chamar em caso de dúvida)
}

// View é o que a API devolve: a marca mais o endereço do logotipo (com versão, para o navegador atualizar o cache).
type View struct {
	Brand
	LogoURL string `json:"logoUrl,omitempty"`
}

// Service lê e grava a marca em org_settings.
type Service struct{ DB *db.DB }

func (s *Service) load(ctx context.Context, orgID, key string) ([]byte, error) {
	var v []byte
	err := s.DB.Read.QueryRowContext(ctx, `SELECT value FROM org_settings WHERE org_id=? AND key=?`, orgID, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (s *Service) store(ctx context.Context, orgID, key string, v []byte) error {
	_, err := s.DB.Write.ExecContext(ctx, `INSERT INTO org_settings (org_id, key, value) VALUES (?,?,?)
		ON CONFLICT(org_id, key) DO UPDATE SET value=excluded.value`, orgID, key, v)
	return err
}

// Get devolve a marca da organização (padrão: nome do Craftero, sem logotipo).
func (s *Service) Get(ctx context.Context, orgID string) (*View, error) {
	v := &View{Brand: Brand{Name: "Craftero"}}
	raw, err := s.load(ctx, orgID, keyBrand)
	if err != nil {
		return nil, err
	}
	if raw != nil {
		if err := json.Unmarshal(raw, &v.Brand); err != nil {
			return nil, err
		}
	}
	logo, err := s.load(ctx, orgID, keyLogo)
	if err != nil {
		return nil, err
	}
	if len(logo) > 0 {
		sum := sha256.Sum256(logo)
		v.LogoURL = "/api/v1/branding/logo?v=" + hex.EncodeToString(sum[:4])
	}
	return v, nil
}

func clean(s string, max int) string { return strings.TrimSpace(strings.ReplaceAll(s, "\x00", "")) }

// Save valida e grava a marca.
func (s *Service) Save(ctx context.Context, orgID string, b Brand) (*View, error) {
	b.Name, b.Welcome, b.Footer = clean(b.Name, maxName), clean(b.Welcome, maxText), clean(b.Footer, maxText)
	b.PrimaryColor = strings.TrimSpace(b.PrimaryColor)
	if b.Name == "" {
		b.Name = "Craftero" // a tela só edita a cor e o logotipo: sem nome, vale o padrão
	}
	switch {
	case utf8.RuneCountInString(b.Name) > maxName:
		return nil, fmt.Errorf("%w: nome", ErrInvalid)
	case utf8.RuneCountInString(b.Welcome) > maxText || utf8.RuneCountInString(b.Footer) > maxText:
		return nil, fmt.Errorf("%w: texto muito longo", ErrInvalid)
	case b.PrimaryColor != "" && !colorRe.MatchString(b.PrimaryColor):
		return nil, fmt.Errorf("%w: cor", ErrInvalid)
	}
	b.PrimaryColor = strings.ToLower(b.PrimaryColor)
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	if err := s.store(ctx, orgID, keyBrand, raw); err != nil {
		return nil, err
	}
	return s.Get(ctx, orgID)
}

var logoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true}

// SetLogo grava o logotipo; o tipo vem do conteúdo (não do cabeçalho enviado). SVG não é aceito: pode carregar script.
func (s *Service) SetLogo(ctx context.Context, orgID string, data []byte) (*View, error) {
	if len(data) == 0 || len(data) > MaxLogoBytes || !logoTypes[http.DetectContentType(data)] {
		return nil, ErrInvalidLogo
	}
	if err := s.store(ctx, orgID, keyLogo, data); err != nil {
		return nil, err
	}
	return s.Get(ctx, orgID)
}

// Logo devolve o logotipo e o tipo detectado; nil se não houver.
func (s *Service) Logo(ctx context.Context, orgID string) ([]byte, string, error) {
	data, err := s.load(ctx, orgID, keyLogo)
	if err != nil || len(data) == 0 {
		return nil, "", err
	}
	return data, http.DetectContentType(data), nil
}

// RemoveLogo apaga o logotipo.
func (s *Service) RemoveLogo(ctx context.Context, orgID string) error {
	_, err := s.DB.Write.ExecContext(ctx, `DELETE FROM org_settings WHERE org_id=? AND key=?`, orgID, keyLogo)
	return err
}

var logoExts = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp"}

// PromptBrand devolve a identidade visual no formato usado nas instruções da IA e no modelo inicial dos apps: nome, cor
// principal e logotipo (se houver).
func (s *Service) PromptBrand(ctx context.Context, orgID string) (*prompts.Brand, error) {
	v, err := s.Get(ctx, orgID)
	if err != nil {
		return nil, err
	}
	b := &prompts.Brand{Name: v.Name, Color: v.PrimaryColor}
	logo, mime, err := s.Logo(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if len(logo) > 0 {
		b.Logo, b.LogoExt = logo, logoExts[mime]
	}
	return b, nil
}
