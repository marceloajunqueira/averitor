package recipes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
)

var (
	ErrInvalid = errors.New("receita inválida")
	// ErrInUse é devolvido pela exclusão quando há apps usando a Receita (veja InUseError).
	ErrInUse = errors.New("a receita está em uso")
)

// InUseError informa quais apps impedem a exclusão.
type InUseError struct{ AppIDs []string }

func (e *InUseError) Error() string { return ErrInUse.Error() }
func (e *InUseError) Unwrap() error { return ErrInUse }

// Resources são os limites do ambiente (campo `resources` da versão).
type Resources struct {
	MemoryMB int     `json:"memoryMB"`
	CPUs     float64 `json:"cpus"`
	DiskMB   int     `json:"diskMB"`
}

// DefaultResources é usado quando a Receita não define limites.
var DefaultResources = Resources{MemoryMB: 2048, CPUs: 1, DiskMB: 2048}

// WithOverride aplica os limites próprios de um app sobre os da Receita; 0 mantém o valor da Receita.
func (r Resources) WithOverride(memoryMB, diskMB int) Resources {
	if memoryMB > 0 {
		r.MemoryMB = memoryMB
	}
	if diskMB > 0 {
		r.DiskMB = diskMB
	}
	return r
}

// ParseResources lê o JSON da versão e completa o que faltar com os padrões da instalação (DefaultResources).
func ParseResources(raw string) (Resources, error) { return ParseResourcesWith(raw, DefaultResources) }

// ParseResourcesWith lê o JSON da versão e completa o que faltar com def (os padrões escolhidos em Configurações);
// valores de def vazios caem para DefaultResources.
func ParseResourcesWith(raw string, def Resources) (Resources, error) {
	if def.MemoryMB == 0 {
		def.MemoryMB = DefaultResources.MemoryMB
	}
	if def.CPUs == 0 {
		def.CPUs = DefaultResources.CPUs
	}
	if def.DiskMB == 0 {
		def.DiskMB = DefaultResources.DiskMB
	}
	r := Resources{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			return r, fmt.Errorf("%w: recursos", ErrInvalid)
		}
	}
	if r.MemoryMB == 0 {
		r.MemoryMB = def.MemoryMB
	}
	if r.CPUs == 0 {
		r.CPUs = def.CPUs
	}
	if r.DiskMB == 0 {
		r.DiskMB = def.DiskMB
	}
	if r.MemoryMB < 256 || r.CPUs < 0.1 || r.DiskMB < 100 {
		return r, fmt.Errorf("%w: recursos abaixo do mínimo", ErrInvalid)
	}
	return r, nil
}

// ConnectionKinds diz o tipo de uma conexão (implementado por connections.Service).
type ConnectionKinds interface {
	KindOf(ctx context.Context, orgID, id string) (string, error)
}

// Service aplica as regras de Receitas sobre o repositório.
type Service struct {
	Repo  *Repo
	Areas *areas.Repo
	Conns ConnectionKinds
	Audit *audit.Recorder
}

func (s *Service) validate(ctx context.Context, orgID string, spec VersionSpec) error {
	if spec.ApprovalPolicy != "" && spec.ApprovalPolicy != ApprovalSafe && spec.ApprovalPolicy != ApprovalFull {
		return fmt.Errorf("%w: política de aprovação", ErrInvalid)
	}
	for _, f := range []struct{ id, kind string }{{spec.RepoConnectionID, "repo"}, {spec.PublisherConnectionID, "publisher"}} {
		if f.id == "" && f.kind == "publisher" {
			continue // "Não publicar": a Receita só cria o ambiente de desenvolvimento
		}
		if f.id == "" {
			return fmt.Errorf("%w: conexão de %s obrigatória", ErrInvalid, f.kind)
		}
		kind, err := s.Conns.KindOf(ctx, orgID, f.id)
		if err != nil || kind != f.kind {
			return fmt.Errorf("%w: conexão de %s inexistente", ErrInvalid, f.kind)
		}
	}
	for name, raw := range map[string]string{"arquivos iniciais": spec.InitialFiles, "editor": spec.EditorConfig, "listas de aprovação": spec.ApprovalLists} {
		if raw != "" && !json.Valid([]byte(raw)) {
			return fmt.Errorf("%w: %s não é JSON", ErrInvalid, name)
		}
	}
	cfg, err := ParseEditorConfig(spec.EditorConfig)
	if err != nil {
		return err
	}
	if err := ValidateInitialFiles(spec.InitialFiles); err != nil {
		return err
	}
	if !agentReleased(cfg.Agent) {
		return fmt.Errorf("%w: agente de código ainda não liberado", ErrInvalid)
	}
	if err := ValidatePreview(spec.StartCommand, spec.PreviewPort); err != nil {
		return err
	}
	if _, err := ParseResources(spec.Resources); err != nil {
		return err
	}
	return nil
}

func (s *Service) record(ctx context.Context, orgID, actor, action, id string, details map[string]any) {
	if s.Audit != nil {
		_ = s.Audit.Record(ctx, audit.Entry{OrgID: orgID, ActorID: actor, Action: action, TargetType: "recipe", TargetID: id, Details: details})
	}
}

// Create cria a Receita com a versão 1; a política padrão é safe.
func (s *Service) Create(ctx context.Context, orgID, actor, name string, spec VersionSpec, areaIDs []string) (*Recipe, *Version, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil, fmt.Errorf("%w: nome vazio", ErrInvalid)
	}
	spec, err := applyBlocks(spec)
	if err != nil {
		return nil, nil, err
	}
	if err := s.validate(ctx, orgID, spec); err != nil {
		return nil, nil, err
	}
	if err := s.checkAreas(ctx, orgID, areaIDs); err != nil {
		return nil, nil, err
	}
	r, v, err := s.Repo.Create(ctx, orgID, name, spec)
	if err != nil {
		return nil, nil, err
	}
	if len(areaIDs) > 0 {
		if err := s.Repo.SetAreas(ctx, r.ID, areaIDs); err != nil {
			return nil, nil, err
		}
	}
	s.record(ctx, orgID, actor, "recipe.create", r.ID, map[string]any{"name": name, "approvalPolicy": v.ApprovalPolicy})
	return r, v, nil
}

// NewVersion cria a próxima versão; apps existentes continuam na versão que já usam.
func (s *Service) NewVersion(ctx context.Context, orgID, actor, recipeID string, spec VersionSpec) (*Version, error) {
	if _, err := s.Repo.Get(ctx, orgID, recipeID); err != nil {
		return nil, err
	}
	spec, err := applyBlocks(spec)
	if err != nil {
		return nil, err
	}
	if err := s.validate(ctx, orgID, spec); err != nil {
		return nil, err
	}
	v, err := s.Repo.AddVersion(ctx, recipeID, spec)
	if err != nil {
		return nil, err
	}
	s.record(ctx, orgID, actor, "recipe.version", recipeID, map[string]any{"version": v.Version, "approvalPolicy": v.ApprovalPolicy})
	return v, nil
}

func (s *Service) checkAreas(ctx context.Context, orgID string, ids []string) error {
	for _, id := range ids {
		if _, err := s.Areas.Get(ctx, orgID, id); err != nil {
			return fmt.Errorf("%w: área %s", ErrInvalid, id)
		}
	}
	return nil
}

// Rename troca o nome da Receita (o nome é único na organização).
func (s *Service) Rename(ctx context.Context, orgID, actor, recipeID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%w: nome vazio", ErrInvalid)
	}
	cur, err := s.Repo.Get(ctx, orgID, recipeID)
	if err != nil {
		return err
	}
	if cur.Name == name {
		return nil
	}
	if err := s.Repo.Rename(ctx, orgID, recipeID, name); err != nil {
		return err
	}
	s.record(ctx, orgID, actor, "recipe.rename", recipeID, map[string]any{"from": cur.Name, "to": name})
	return nil
}

// SetAreas define as áreas que enxergam a Receita.
func (s *Service) SetAreas(ctx context.Context, orgID, actor, recipeID string, areaIDs []string) error {
	if _, err := s.Repo.Get(ctx, orgID, recipeID); err != nil {
		return err
	}
	if err := s.checkAreas(ctx, orgID, areaIDs); err != nil {
		return err
	}
	if err := s.Repo.SetAreas(ctx, recipeID, areaIDs); err != nil {
		return err
	}
	s.record(ctx, orgID, actor, "recipe.areas", recipeID, map[string]any{"areas": areaIDs})
	return nil
}

// Delete apaga a Receita, exceto se algum app a usa (recipe.in_use).
func (s *Service) Delete(ctx context.Context, orgID, actor, recipeID string) error {
	if _, err := s.Repo.Get(ctx, orgID, recipeID); err != nil {
		return err
	}
	used, err := s.Repo.AppIDsUsing(ctx, recipeID)
	if err != nil {
		return err
	}
	if len(used) > 0 {
		return &InUseError{AppIDs: used}
	}
	if err := s.Repo.Delete(ctx, orgID, recipeID); err != nil {
		return err
	}
	s.record(ctx, orgID, actor, "recipe.delete", recipeID, nil)
	return nil
}

// Detail junta a Receita, a última versão e as áreas.
type Detail struct {
	Recipe   Recipe
	Latest   *Version
	AreaIDs  []string
	Versions int
}

// Details lista as Receitas com a versão mais recente e as áreas disponíveis.
func (s *Service) Details(ctx context.Context, orgID string) ([]Detail, error) {
	list, err := s.Repo.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]Detail, 0, len(list))
	for _, r := range list {
		v, err := s.Repo.LatestVersion(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		ids, err := s.Repo.AreaIDs(ctx, r.ID)
		if err != nil {
			return nil, err
		}
		out = append(out, Detail{Recipe: r, Latest: v, AreaIDs: ids, Versions: v.Version})
	}
	return out, nil
}
