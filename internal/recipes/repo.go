// Package recipes guarda as Receitas versionadas e a sua disponibilização por área.
package recipes

import (
	"context"
	"database/sql"
	"errors"
	"github.com/averitor/averitor/internal/config"
	"strings"

	"github.com/averitor/averitor/internal/db"
)

var (
	ErrNotFound  = errors.New("receita não encontrada")
	ErrNameTaken = errors.New("já existe uma receita com esse nome")
)

const (
	ApprovalSafe = "safe"
	ApprovalFull = "full"
)

// Recipe é o modelo do que o admin pode criar.
type Recipe struct {
	ID        string
	OrgID     string
	Name      string
	Archived  bool
	CreatedAt string
}

// Version é uma versão imutável da Receita (JSON em texto nos campos estruturados).
type Version struct {
	ID                    string
	RecipeID              string
	Version               int
	RepoConnectionID      string
	PublisherConnectionID string
	AgentsMD              string
	InitialFiles          string
	EditorConfig          string
	ApprovalPolicy        string
	ApprovalLists         string
	Resources             string
	Image                 string
	StartCommand          string
	PreviewPort           int
	Stack                 string
	PromptProfile         string
	PromptWorkflow        string
	PromptOptions         string // JSON nome -> valor das opções de instrução
	VisualIdentity        bool   // o app segue a marca da empresa
	CreatedAt             string
}

// VersionSpec é a entrada para criar uma versão; campos vazios recebem o padrão.
type VersionSpec struct {
	RepoConnectionID      string
	PublisherConnectionID string
	AgentsMD              string
	InitialFiles          string
	EditorConfig          string
	ApprovalPolicy        string
	ApprovalLists         string
	Resources             string
	Image                 string
	StartCommand          string
	PreviewPort           int
	Stack                 string
	PromptProfile         string
	PromptWorkflow        string
	PromptOptions         string
	VisualIdentity        bool
}

// Publishes diz se a Receita tem destino de publicação; sem ele, os apps só têm o ambiente de desenvolvimento.
func (v *Version) Publishes() bool { return v.PublisherConnectionID != "" }

func (s VersionSpec) withDefaults() VersionSpec {
	def := func(v, d string) string {
		if strings.TrimSpace(v) == "" {
			return d
		}
		return v
	}
	s.InitialFiles = def(s.InitialFiles, "[]")
	s.EditorConfig = def(s.EditorConfig, "{}")
	s.ApprovalPolicy = def(s.ApprovalPolicy, ApprovalSafe)
	s.ApprovalLists = def(s.ApprovalLists, "{}")
	s.Resources = def(s.Resources, "{}")
	s.PromptOptions = def(s.PromptOptions, "{}")
	s.Image = strings.TrimSpace(s.Image) // vazio = imagem padrão do servidor (ImageOr)
	return s
}

// Repo acessa recipes, recipe_versions e recipe_areas.
type Repo struct{ db *db.DB }

func NewRepo(d *db.DB) *Repo { return &Repo{db: d} }

// Create cria a Receita com a versão 1.
func (r *Repo) Create(ctx context.Context, orgID, name string, spec VersionSpec) (*Recipe, *Version, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, nil, errors.New("nome de receita inválido")
	}
	rec := &Recipe{ID: db.NewID(), OrgID: orgID, Name: name, CreatedAt: db.Now()}
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO recipes (id, org_id, name, created_at) VALUES (?, ?, ?, ?)`, rec.ID, rec.OrgID, rec.Name, rec.CreatedAt); err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: recipes.org_id, recipes.name") {
			return nil, nil, ErrNameTaken
		}
		return nil, nil, err
	}
	v, err := insertVersion(ctx, tx, rec.ID, 1, spec)
	if err != nil {
		return nil, nil, err
	}
	return rec, v, tx.Commit()
}

func insertVersion(ctx context.Context, tx *sql.Tx, recipeID string, n int, spec VersionSpec) (*Version, error) {
	spec = spec.withDefaults()
	v := &Version{
		ID: db.NewID(), RecipeID: recipeID, Version: n,
		RepoConnectionID: spec.RepoConnectionID, PublisherConnectionID: spec.PublisherConnectionID,
		AgentsMD: spec.AgentsMD, InitialFiles: spec.InitialFiles, EditorConfig: spec.EditorConfig,
		ApprovalPolicy: spec.ApprovalPolicy, ApprovalLists: spec.ApprovalLists, Resources: spec.Resources,
		Image: spec.Image, StartCommand: spec.StartCommand, PreviewPort: spec.PreviewPort, CreatedAt: db.Now(),
		Stack: spec.Stack, PromptProfile: spec.PromptProfile, PromptWorkflow: spec.PromptWorkflow,
		PromptOptions: spec.PromptOptions, VisualIdentity: spec.VisualIdentity,
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO recipe_versions
		(id, recipe_id, version, repo_connection_id, publisher_connection_id, agents_md, initial_files,
		 editor_config, approval_policy, approval_lists, resources, image, start_command, preview_port,
		 stack, prompt_profile, prompt_workflow, prompt_options, visual_identity, created_at)
		VALUES (?, ?, ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		v.ID, v.RecipeID, v.Version, v.RepoConnectionID, v.PublisherConnectionID, v.AgentsMD, v.InitialFiles,
		v.EditorConfig, v.ApprovalPolicy, v.ApprovalLists, v.Resources, v.Image, v.StartCommand, v.PreviewPort,
		v.Stack, v.PromptProfile, v.PromptWorkflow, v.PromptOptions, v.VisualIdentity, v.CreatedAt)
	return v, err
}

// AddVersion cria a próxima versão; apps existentes continuam na versão que já usam (FR-008).
func (r *Repo) AddVersion(ctx context.Context, recipeID string, spec VersionSpec) (*Version, error) {
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var last int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM recipe_versions WHERE recipe_id = ?`, recipeID).Scan(&last); err != nil {
		return nil, err
	}
	if last == 0 {
		return nil, ErrNotFound
	}
	v, err := insertVersion(ctx, tx, recipeID, last+1, spec)
	if err != nil {
		return nil, err
	}
	return v, tx.Commit()
}

func scanRecipe(row interface{ Scan(...any) error }) (*Recipe, error) {
	var rec Recipe
	var archived int
	if err := row.Scan(&rec.ID, &rec.OrgID, &rec.Name, &archived, &rec.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	rec.Archived = archived != 0
	return &rec, nil
}

const recCols = `id, org_id, name, archived, created_at`

func (r *Repo) Get(ctx context.Context, orgID, id string) (*Recipe, error) {
	return scanRecipe(r.db.Read.QueryRowContext(ctx, `SELECT `+recCols+` FROM recipes WHERE org_id = ? AND id = ?`, orgID, id))
}

func (r *Repo) listRecipes(ctx context.Context, q string, args ...any) ([]Recipe, error) {
	rows, err := r.db.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recipe
	for rows.Next() {
		rec, err := scanRecipe(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rec)
	}
	return out, rows.Err()
}

func (r *Repo) List(ctx context.Context, orgID string) ([]Recipe, error) {
	return r.listRecipes(ctx, `SELECT `+recCols+` FROM recipes WHERE org_id = ? ORDER BY name`, orgID)
}

// ForArea lista as Receitas disponibilizadas para a área.
func (r *Repo) ForArea(ctx context.Context, orgID, areaID string) ([]Recipe, error) {
	return r.listRecipes(ctx, `SELECT r.id, r.org_id, r.name, r.archived, r.created_at
		FROM recipes r JOIN recipe_areas ra ON ra.recipe_id = r.id
		WHERE r.org_id = ? AND ra.area_id = ? AND r.archived = 0 ORDER BY r.name`, orgID, areaID)
}

// publisher_connection_id é NULL quando a Receita não publica (PublisherConnectionID vazio).
const verCols = `id, recipe_id, version, repo_connection_id, COALESCE(publisher_connection_id, ''), agents_md, initial_files,
	editor_config, approval_policy, approval_lists, resources, image, start_command, preview_port,
	stack, prompt_profile, prompt_workflow, prompt_options, visual_identity, created_at`

func scanVersion(row interface{ Scan(...any) error }) (*Version, error) {
	var v Version
	var identity int
	if err := row.Scan(&v.ID, &v.RecipeID, &v.Version, &v.RepoConnectionID, &v.PublisherConnectionID, &v.AgentsMD,
		&v.InitialFiles, &v.EditorConfig, &v.ApprovalPolicy, &v.ApprovalLists, &v.Resources, &v.Image, &v.StartCommand, &v.PreviewPort,
		&v.Stack, &v.PromptProfile, &v.PromptWorkflow, &v.PromptOptions, &identity, &v.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	v.VisualIdentity = identity != 0
	return &v, nil
}

func (r *Repo) LatestVersion(ctx context.Context, recipeID string) (*Version, error) {
	return scanVersion(r.db.Read.QueryRowContext(ctx, `SELECT `+verCols+` FROM recipe_versions WHERE recipe_id = ? ORDER BY version DESC LIMIT 1`, recipeID))
}

func (r *Repo) GetVersion(ctx context.Context, versionID string) (*Version, error) {
	return scanVersion(r.db.Read.QueryRowContext(ctx, `SELECT `+verCols+` FROM recipe_versions WHERE id = ?`, versionID))
}

// Rename troca o nome da Receita; os apps a referenciam pelo identificador, então nada mais muda.
func (r *Repo) Rename(ctx context.Context, orgID, id, name string) error {
	res, err := r.db.Write.ExecContext(ctx, `UPDATE recipes SET name = ? WHERE org_id = ? AND id = ?`, name, orgID, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed: recipes.org_id, recipes.name") {
			return ErrNameTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetAreas substitui as áreas às quais a Receita está disponível.
func (r *Repo) SetAreas(ctx context.Context, recipeID string, areaIDs []string) error {
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM recipe_areas WHERE recipe_id = ?`, recipeID); err != nil {
		return err
	}
	for _, id := range areaIDs {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO recipe_areas (recipe_id, area_id) VALUES (?, ?)`, recipeID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *Repo) AreaIDs(ctx context.Context, recipeID string) ([]string, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT area_id FROM recipe_areas WHERE recipe_id = ? ORDER BY area_id`, recipeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// AppIDsUsing devolve os ids dos apps que usam a Receita (a exclusão em uso é bloqueada, FR-009a).
func (r *Repo) AppIDsUsing(ctx context.Context, recipeID string) ([]string, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT id FROM apps WHERE recipe_id = ? ORDER BY name`, recipeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Delete apaga a Receita sem verificar uso; quem chama deve checar AppIDsUsing antes.
func (r *Repo) Delete(ctx context.Context, orgID, id string) error {
	res, err := r.db.Write.ExecContext(ctx, `DELETE FROM recipes WHERE org_id = ? AND id = ?`, orgID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FallbackImage é a imagem usada quando nem a Receita nem a instalação (WORKSPACE_IMAGE) definem uma.
const FallbackImage = config.DefaultWorkspaceImage

// ImageOr devolve a imagem da versão; sem imagem própria, agentDefault (a imagem padrão do agente, calculada por quem chama
// com config.AgentImage) ou, na falta dela, FallbackImage.
func (v *Version) ImageOr(agentDefault string) string {
	switch {
	case v.Image != "":
		return v.Image
	case agentDefault != "":
		return agentDefault
	}
	return FallbackImage
}
