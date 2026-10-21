// Package imageupdate verifica se há versão nova das imagens dos ambientes e a baixa, guardando o resultado para a tela do admin.
package imageupdate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
)

const keyStatus = "image_update"

// Runtime é a parte do cliente Docker que a verificação usa (docker.Client a implementa).
type Runtime interface {
	// RefreshImage baixa a versão mais recente de uma imagem que já existe no servidor; updated diz se ela mudou.
	RefreshImage(ctx context.Context, ref string) (updated, present bool, err error)
}

// Result é o resultado de uma imagem na última verificação.
type Result struct {
	Image   string `json:"image"`
	Updated bool   `json:"updated"`
	Error   string `json:"error,omitempty"`
}

// Status é o que a API devolve: quando verificou, quando uma imagem mudou pela última vez e o que achou.
type Status struct {
	CheckedAt string   `json:"checkedAt"`
	UpdatedAt string   `json:"updatedAt"`
	Checking  bool     `json:"checking"`
	Images    []Result `json:"images"`
}

// Service verifica as imagens e guarda o resultado em org_settings.
type Service struct {
	DB      *db.DB
	Runtime Runtime
	// Images lista as imagens a verificar; as que ainda não existem no servidor são ignoradas (não há o que atualizar).
	Images func() []string
	// Ctx vale para as verificações disparadas pela API, que continuam depois da resposta.
	Ctx context.Context

	mu       sync.Mutex
	checking map[string]bool // por organização: no multi-tenant a verificação de um tenant não bloqueia a dos outros
}

// ErrBusy indica que já há uma verificação em andamento.
var ErrBusy = errors.New("já há uma verificação de imagens em andamento")

func (s *Service) load(ctx context.Context, orgID string) (Status, error) {
	var raw []byte
	err := s.DB.Read.QueryRowContext(ctx, `SELECT value FROM org_settings WHERE org_id=? AND key=?`, orgID, keyStatus).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Status{Images: []Result{}}, nil
	}
	if err != nil {
		return Status{}, err
	}
	var st Status
	if err := json.Unmarshal(raw, &st); err != nil {
		return Status{}, err
	}
	if st.Images == nil {
		st.Images = []Result{}
	}
	return st, nil
}

func (s *Service) save(ctx context.Context, orgID string, st Status) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = s.DB.Write.ExecContext(ctx, `INSERT INTO org_settings (org_id, key, value) VALUES (?,?,?)
		ON CONFLICT(org_id, key) DO UPDATE SET value=excluded.value`, orgID, keyStatus, raw)
	return err
}

// Status devolve o resultado da última verificação e se há uma em andamento.
func (s *Service) Status(ctx context.Context, orgID string) (Status, error) {
	st, err := s.load(ctx, orgID)
	if err != nil {
		return Status{}, err
	}
	s.mu.Lock()
	st.Checking = s.checking[orgID]
	s.mu.Unlock()
	return st, nil
}

func (s *Service) begin(orgID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.checking[orgID] {
		return false
	}
	if s.checking == nil {
		s.checking = map[string]bool{}
	}
	s.checking[orgID] = true
	return true
}

func (s *Service) end(orgID string) {
	s.mu.Lock()
	delete(s.checking, orgID)
	s.mu.Unlock()
}

// Check baixa a versão mais recente de cada imagem em uso e grava o resultado. Os ambientes já ligados continuam com a
// imagem antiga; os que ligarem depois usam a nova.
func (s *Service) Check(ctx context.Context, orgID string) error {
	if !s.begin(orgID) {
		return ErrBusy
	}
	defer s.end(orgID)
	return s.run(ctx, orgID)
}

// Trigger inicia a verificação em segundo plano e devolve false se já havia uma em andamento.
func (s *Service) Trigger(orgID string) bool {
	if !s.begin(orgID) {
		return false
	}
	ctx := s.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx = orgctx.With(ctx, orgID) // a verificação grava no banco do tenant
	go func() {
		defer s.end(orgID)
		_ = s.run(ctx, orgID)
	}()
	return true
}

func (s *Service) run(ctx context.Context, orgID string) error {
	prev, err := s.load(ctx, orgID)
	if err != nil {
		return err
	}
	st := Status{UpdatedAt: prev.UpdatedAt, Images: []Result{}}
	seen := map[string]bool{}
	for _, ref := range s.Images() {
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		updated, present, err := s.Runtime.RefreshImage(ctx, ref)
		switch {
		case err != nil:
			st.Images = append(st.Images, Result{Image: ref, Error: err.Error()})
		case present:
			st.Images = append(st.Images, Result{Image: ref, Updated: updated})
			if updated {
				st.UpdatedAt = db.Now()
			}
		}
	}
	st.CheckedAt = db.Now()
	return s.save(ctx, orgID, st)
}
