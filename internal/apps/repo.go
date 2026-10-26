// Package apps guarda os apps e os workspaces (ambiente de edição de cada app).
package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/db"
)

var (
	ErrNotFound  = errors.New("app não encontrado")
	ErrNameTaken = errors.New("já existe um app com esse nome")
)

// Estados do workspace (data-model.md).
const (
	StatePreparing = "preparing"
	StateStopped   = "stopped"
	StateStarting  = "starting"
	StateRunning   = "running"
	StateStopping  = "stopping"
	StateError     = "error"
)

// Visibilidade do app publicado (spec 002).
const (
	VisibilityProtected = "protected"
	VisibilityPublic    = "public"
	// VisibilityUnmanaged marca apps anteriores à gestão pelo portal: a proteção fica fora do Averitor.
	VisibilityUnmanaged = "unmanaged"

	// Quem entra num app protegido: administradores mais as áreas escolhidas, ou mais as pessoas liberadas por e-mail.
	AccessAreas  = "areas"
	AccessEmails = "emails"
	AccessDomain = "domain"
)

// App é um produto criado a partir de uma Receita.
type App struct {
	ID                    string
	OrgID                 string
	AreaID                string
	FolderID              string
	AIKeyID               string // chave de IA do cadastro; vazio = app sem IA
	RecipeID              string
	RecipeVersionID       string
	Name                  string
	RepoRef               string // JSON
	PublisherRef          string // JSON
	PublicURL             string
	TerminalEnabled       bool
	LastPublicationStatus string
	LastPublicationAt     string
	CreatedBy             string
	CreatedAt             string

	PublicationMgmtEnabled bool   // libera a gestão da publicação aos membros da área
	Visibility             string // protected, public ou unmanaged
	PinnedCommit           string // vazio = segue o ramo publicado
	AccessMode             string // areas, emails ou domain (quem entra no app protegido); público é Visibility = public
	// MemoryMB e DiskMB sobrepõem os limites da Receita só neste app (0 = segue a Receita e os padrões da instalação).
	MemoryMB int
	DiskMB   int
}

// Workspace é o ambiente de edição único do app.
type Workspace struct {
	ID             string
	OrgID          string
	AppID          string
	ContainerID    string
	NetworkName    string
	DataPath       string
	State          string
	ImageVersion   string
	TTLStartedAt   string
	LastActivityAt string
	CreatedAt      string
}

// Repo acessa as tabelas apps e workspaces.
type Repo struct{ db *db.DB }

func NewRepo(d *db.DB) *Repo { return &Repo{db: d} }

const appCols = `id, org_id, area_id, COALESCE(folder_id, ''), COALESCE(ai_key_id, ''), recipe_id, recipe_version_id, name, repo_ref, publisher_ref,
	public_url, terminal_enabled, last_publication_status, COALESCE(last_publication_at, ''), COALESCE(created_by, ''), created_at,
	publication_mgmt_enabled, visibility, pinned_commit,
	CASE WHEN access_domain = 1 THEN 'domain' ELSE access_mode END, memory_mb, disk_mb`

func scanApp(row interface{ Scan(...any) error }) (*App, error) {
	var a App
	var term, mgmt int
	if err := row.Scan(&a.ID, &a.OrgID, &a.AreaID, &a.FolderID, &a.AIKeyID, &a.RecipeID, &a.RecipeVersionID, &a.Name, &a.RepoRef,
		&a.PublisherRef, &a.PublicURL, &term, &a.LastPublicationStatus, &a.LastPublicationAt, &a.CreatedBy, &a.CreatedAt,
		&mgmt, &a.Visibility, &a.PinnedCommit, &a.AccessMode, &a.MemoryMB, &a.DiskMB); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.TerminalEnabled = term != 0
	a.PublicationMgmtEnabled = mgmt != 0
	return &a, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Create insere o app; ID e CreatedAt são preenchidos quando vazios.
func (r *Repo) Create(ctx context.Context, a *App) error {
	if a.ID == "" {
		a.ID = db.NewID()
	}
	if a.CreatedAt == "" {
		a.CreatedAt = db.Now()
	}
	if a.RepoRef == "" {
		a.RepoRef = "{}"
	}
	if a.PublisherRef == "" {
		a.PublisherRef = "{}"
	}
	if a.Visibility == "" {
		a.Visibility = VisibilityProtected
	}
	_, err := r.db.Write.ExecContext(ctx, `INSERT INTO apps
		(id, org_id, area_id, folder_id, ai_key_id, recipe_id, recipe_version_id, name, repo_ref, publisher_ref, public_url,
		 terminal_enabled, created_by, created_at, publication_mgmt_enabled, visibility, pinned_commit)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.OrgID, a.AreaID, nullable(a.FolderID), nullable(a.AIKeyID), a.RecipeID, a.RecipeVersionID, a.Name, a.RepoRef, a.PublisherRef,
		a.PublicURL, boolInt(a.TerminalEnabled), nullable(a.CreatedBy), a.CreatedAt, boolInt(a.PublicationMgmtEnabled), a.Visibility, a.PinnedCommit)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: apps.org_id, apps.name") {
		return ErrNameTaken
	}
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (r *Repo) Get(ctx context.Context, orgID, id string) (*App, error) {
	return scanApp(r.db.Read.QueryRowContext(ctx, `SELECT `+appCols+` FROM apps WHERE org_id = ? AND id = ?`, orgID, id))
}

func (r *Repo) GetByName(ctx context.Context, orgID, name string) (*App, error) {
	return scanApp(r.db.Read.QueryRowContext(ctx, `SELECT `+appCols+` FROM apps WHERE org_id = ? AND name = ?`, orgID, name))
}

func (r *Repo) list(ctx context.Context, q string, args ...any) ([]App, error) {
	rows, err := r.db.Read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []App
	for rows.Next() {
		a, err := scanApp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

func (r *Repo) List(ctx context.Context, orgID string) ([]App, error) {
	return r.list(ctx, `SELECT `+appCols+` FROM apps WHERE org_id = ? ORDER BY name`, orgID)
}

func (r *Repo) ListByArea(ctx context.Context, orgID, areaID string) ([]App, error) {
	return r.list(ctx, `SELECT `+appCols+` FROM apps WHERE org_id = ? AND area_id = ? ORDER BY name`, orgID, areaID)
}

// ListForUser devolve os apps das áreas às quais o usuário pertence.
func (r *Repo) ListForUser(ctx context.Context, orgID, userID string) ([]App, error) {
	return r.list(ctx, `SELECT `+appCols+` FROM apps
		WHERE org_id = ? AND area_id IN (SELECT area_id FROM area_members WHERE user_id = ?) ORDER BY name`, orgID, userID)
}

// SetRepoAndPublisher guarda as referências remotas produzidas pelo provisionamento.
func (r *Repo) SetRefs(ctx context.Context, id, repoRef, publisherRef, publicURL string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET repo_ref = ?, publisher_ref = ?, public_url = ? WHERE id = ?`, repoRef, publisherRef, publicURL, id)
	return err
}

func (r *Repo) SetPublication(ctx context.Context, id, status string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET last_publication_status = ?, last_publication_at = ? WHERE id = ?`, status, db.Now(), id)
	return err
}

func (r *Repo) SetRecipeVersion(ctx context.Context, id, recipeID, versionID string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET recipe_id = ?, recipe_version_id = ? WHERE id = ?`, recipeID, versionID, id)
	return err
}

// SetAIKey escolhe a chave de IA do app; vazio tira a IA do app.
func (r *Repo) SetAIKey(ctx context.Context, id, aiKeyID string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET ai_key_id = ? WHERE id = ?`, nullable(aiKeyID), id)
	return err
}

func (r *Repo) SetTerminalEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET terminal_enabled = ? WHERE id = ?`, boolInt(enabled), id)
	return err
}

// SetPublicationMgmtEnabled liga ou desliga a gestão da publicação pelos membros da área.
func (r *Repo) SetPublicationMgmtEnabled(ctx context.Context, id string, enabled bool) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET publication_mgmt_enabled = ? WHERE id = ?`, boolInt(enabled), id)
	return err
}

// SetVisibility muda a visibilidade do app publicado (protected, public ou unmanaged).
func (r *Repo) SetVisibility(ctx context.Context, id, visibility string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET visibility = ? WHERE id = ?`, visibility, id)
	return err
}

// SetPinnedCommit fixa o commit publicado; vazio volta a seguir o ramo publicado.
// SetResources grava os limites próprios do app (0 = volta a seguir a Receita). Vale na próxima vez que o ambiente liga.
func (r *Repo) SetResources(ctx context.Context, id string, memoryMB, diskMB int) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET memory_mb = ?, disk_mb = ? WHERE id = ?`, memoryMB, diskMB, id)
	return err
}

func (r *Repo) SetPinnedCommit(ctx context.Context, id, sha string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET pinned_commit = ? WHERE id = ?`, sha, id)
	return err
}

func (r *Repo) Move(ctx context.Context, id, areaID, folderID string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET area_id = ?, folder_id = ? WHERE id = ?`, areaID, nullable(folderID), id)
	return err
}

func (r *Repo) Delete(ctx context.Context, orgID, id string) error {
	res, err := r.db.Write.ExecContext(ctx, `DELETE FROM apps WHERE org_id = ? AND id = ?`, orgID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const wsCols = `id, org_id, app_id, COALESCE(container_id, ''), COALESCE(network_name, ''), data_path, state, image_version,
	COALESCE(ttl_started_at, ''), COALESCE(last_activity_at, ''), created_at`

func scanWorkspace(row interface{ Scan(...any) error }) (*Workspace, error) {
	var w Workspace
	if err := row.Scan(&w.ID, &w.OrgID, &w.AppID, &w.ContainerID, &w.NetworkName, &w.DataPath, &w.State, &w.ImageVersion,
		&w.TTLStartedAt, &w.LastActivityAt, &w.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &w, nil
}

// CreateWorkspace insere o workspace do app (relação 1:1).
func (r *Repo) CreateWorkspace(ctx context.Context, w *Workspace) error {
	if w.ID == "" {
		w.ID = db.NewID()
	}
	if w.CreatedAt == "" {
		w.CreatedAt = db.Now()
	}
	if w.State == "" {
		w.State = StatePreparing
	}
	_, err := r.db.Write.ExecContext(ctx, `INSERT INTO workspaces (id, org_id, app_id, data_path, state, image_version, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		w.ID, w.OrgID, w.AppID, w.DataPath, w.State, w.ImageVersion, w.CreatedAt)
	return err
}

func (r *Repo) WorkspaceByApp(ctx context.Context, appID string) (*Workspace, error) {
	return scanWorkspace(r.db.Read.QueryRowContext(ctx, `SELECT `+wsCols+` FROM workspaces WHERE app_id = ?`, appID))
}

func (r *Repo) Workspaces(ctx context.Context, orgID string) ([]Workspace, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT `+wsCols+` FROM workspaces WHERE org_id = ? ORDER BY created_at`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Workspace
	for rows.Next() {
		w, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

// CountRunning conta os ambientes ligados (ou iniciando) da organização, para o limite de capacidade.
func (r *Repo) CountRunning(ctx context.Context, orgID string) (int, error) {
	var n int
	err := r.db.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM workspaces WHERE org_id = ? AND state IN ('starting', 'running')`, orgID).Scan(&n)
	return n, err
}

// CountRunningExcept conta os ambientes ligados ou iniciando, menos o indicado.
func (r *Repo) CountRunningExcept(ctx context.Context, orgID, workspaceID string) (int, error) {
	var n int
	err := r.db.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM workspaces WHERE org_id = ? AND id <> ? AND state IN ('starting', 'running')`, orgID, workspaceID).Scan(&n)
	return n, err
}

// SetWorkspaceRuntime atualiza estado, contêiner e rede; containerID e networkName vazios limpam os campos.
func (r *Repo) SetWorkspaceRuntime(ctx context.Context, id, state, containerID, networkName string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE workspaces SET state = ?, container_id = ?, network_name = ? WHERE id = ?`,
		state, nullable(containerID), nullable(networkName), id)
	return err
}

// SetTTLStart marca o início da contagem do TTL; vazio cancela a contagem.
func (r *Repo) SetTTLStart(ctx context.Context, id, ts string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE workspaces SET ttl_started_at = ? WHERE id = ?`, nullable(ts), id)
	return err
}

func (r *Repo) TouchActivity(ctx context.Context, id string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE workspaces SET last_activity_at = ? WHERE id = ?`, db.Now(), id)
	return err
}

// SetPublicationInProgress marca uma publicação em andamento sem alterar a data do último resultado.
func (r *Repo) SetPublicationInProgress(ctx context.Context, id, status string) error {
	_, err := r.db.Write.ExecContext(ctx, `UPDATE apps SET last_publication_status = ? WHERE id = ?`, status, id)
	return err
}

// AreaMirrors devolve os espelhos (organização e equipe no provedor) dos apps da área, sem repetição.
func (r *Repo) AreaMirrors(ctx context.Context, orgID, areaID string) ([]areas.Mirror, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT DISTINCT v.repo_connection_id, a.repo_ref
		FROM apps a JOIN recipe_versions v ON v.id = a.recipe_version_id
		WHERE a.org_id = ? AND a.area_id = ?`, orgID, areaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[areas.Mirror]bool{}
	var out []areas.Mirror
	for rows.Next() {
		var conn, ref string
		if err := rows.Scan(&conn, &ref); err != nil {
			return nil, err
		}
		var rr struct {
			Org    string `json:"org"`
			TeamID string `json:"teamId"`
		}
		if json.Unmarshal([]byte(ref), &rr) != nil || rr.TeamID == "" {
			continue // ainda sem espelho (provisionamento incompleto ou provedor que não espelha áreas)
		}
		m := areas.Mirror{ConnectionID: conn, Org: rr.Org, TeamID: rr.TeamID}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out, rows.Err()
}
