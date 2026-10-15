package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/craftero/craftero/internal/aikeys"
	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/prompts"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/settings"
	"github.com/craftero/craftero/internal/workspaces"
)

// BrandSource entrega a identidade visual da empresa (implementado por branding.Service).
type BrandSource interface {
	PromptBrand(ctx context.Context, orgID string) (*prompts.Brand, error)
}

// RecipesAPI expõe as Receitas e a troca de Receita de um app (admin).
type RecipesAPI struct {
	Svc     *recipes.Service
	Updater *apps.RecipeUpdater
	// AIKeys (opcional) permite avisar, antes de aplicar uma versão, que a chave de IA do app não serve ao agente dela.
	AIKeys *aikeys.Service
	// Brand e Settings (opcionais) alimentam a prévia das instruções: a marca da empresa e o idioma padrão do sistema.
	Brand    BrandSource
	Settings *settings.Service
}

type versionBody struct {
	RepoConnectionID      string            `json:"repoConnectionId"`
	PublisherConnectionID string            `json:"publisherConnectionId"`
	AgentsMD              string            `json:"agentsMd"`
	InitialFiles          json.RawMessage   `json:"initialFiles"`
	EditorConfig          json.RawMessage   `json:"editorConfig"`
	ApprovalPolicy        string            `json:"approvalPolicy"`
	ApprovalLists         json.RawMessage   `json:"approvalLists"`
	Resources             json.RawMessage   `json:"resources"`
	Image                 string            `json:"image"`
	StartCommand          string            `json:"startCommand"`
	PreviewPort           int               `json:"previewPort"`
	Stack                 string            `json:"stack"`
	PromptProfile         string            `json:"promptProfile"`
	PromptWorkflow        string            `json:"promptWorkflow"`
	PromptOptions         map[string]string `json:"promptOptions"`
	VisualIdentity        bool              `json:"visualIdentity"`
}

func (b versionBody) spec() recipes.VersionSpec {
	options := ""
	if len(b.PromptOptions) > 0 {
		raw, _ := json.Marshal(b.PromptOptions)
		options = string(raw)
	}
	return recipes.VersionSpec{
		RepoConnectionID: b.RepoConnectionID, PublisherConnectionID: b.PublisherConnectionID,
		AgentsMD: b.AgentsMD, InitialFiles: string(b.InitialFiles), EditorConfig: string(b.EditorConfig),
		ApprovalPolicy: b.ApprovalPolicy, ApprovalLists: string(b.ApprovalLists), Resources: string(b.Resources),
		Image: b.Image, StartCommand: b.StartCommand, PreviewPort: b.PreviewPort,
		Stack: b.Stack, PromptProfile: b.PromptProfile, PromptWorkflow: b.PromptWorkflow,
		PromptOptions: options, VisualIdentity: b.VisualIdentity,
	}
}

type recipeDTO struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Version   int      `json:"version"`
	AreaIDs   []string `json:"areaIds"`
	CreatedAt string   `json:"createdAt"`
	versionDTO
}

type versionDTO struct {
	RepoConnectionID      string          `json:"repoConnectionId"`
	PublisherConnectionID string          `json:"publisherConnectionId"`
	AgentsMD              string          `json:"agentsMd"`
	InitialFiles          json.RawMessage `json:"initialFiles"`
	EditorConfig          json.RawMessage `json:"editorConfig"`
	ApprovalPolicy        string          `json:"approvalPolicy"`
	ApprovalLists         json.RawMessage `json:"approvalLists"`
	Resources             json.RawMessage `json:"resources"`
	Image                 string          `json:"image"`
	StartCommand          string          `json:"startCommand"`
	PreviewPort           int             `json:"previewPort"`
	Stack                 string          `json:"stack"`
	PromptProfile         string          `json:"promptProfile"`
	PromptWorkflow        string          `json:"promptWorkflow"`
	PromptOptions         json.RawMessage `json:"promptOptions"`
	VisualIdentity        bool            `json:"visualIdentity"`
}

func toVersionDTO(v *recipes.Version) versionDTO {
	options := json.RawMessage(v.PromptOptions)
	if v.PromptOptions == "" {
		options = json.RawMessage("{}")
	}
	return versionDTO{
		RepoConnectionID: v.RepoConnectionID, PublisherConnectionID: v.PublisherConnectionID, AgentsMD: v.AgentsMD,
		InitialFiles: json.RawMessage(v.InitialFiles), EditorConfig: json.RawMessage(v.EditorConfig),
		ApprovalPolicy: v.ApprovalPolicy, ApprovalLists: json.RawMessage(v.ApprovalLists), Resources: json.RawMessage(v.Resources),
		Image: v.Image, StartCommand: v.StartCommand, PreviewPort: v.PreviewPort,
		Stack: v.Stack, PromptProfile: v.PromptProfile, PromptWorkflow: v.PromptWorkflow,
		PromptOptions: options, VisualIdentity: v.VisualIdentity,
	}
}

func toRecipeDTO(r recipes.Recipe, v *recipes.Version, areaIDs []string) recipeDTO {
	if areaIDs == nil {
		areaIDs = []string{}
	}
	return recipeDTO{ID: r.ID, Name: r.Name, Version: v.Version, AreaIDs: areaIDs, CreatedAt: r.CreatedAt, versionDTO: toVersionDTO(v)}
}

// Mount registra as rotas.
func (a *RecipesAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/recipes", g.Manager(http.HandlerFunc(a.list)))
	mux.Handle("POST /api/v1/recipes", g.Admin(http.HandlerFunc(a.create)))
	mux.Handle("GET /api/v1/recipes/zoo-template", g.Admin(http.HandlerFunc(a.zooTemplate)))
	mux.Handle("GET /api/v1/recipes/agents", g.Admin(http.HandlerFunc(a.agents)))
	mux.Handle("GET /api/v1/recipes/prompt-blocks", g.Admin(http.HandlerFunc(a.promptBlocks)))
	mux.Handle("POST /api/v1/recipes/prompt-preview", g.Admin(http.HandlerFunc(a.promptPreview)))
	mux.Handle("POST /api/v1/recipes/{id}/versions", g.Admin(http.HandlerFunc(a.newVersion)))
	mux.Handle("PATCH /api/v1/recipes/{id}", g.Admin(http.HandlerFunc(a.rename)))
	mux.Handle("PUT /api/v1/recipes/{id}/areas", g.Admin(http.HandlerFunc(a.setAreas)))
	mux.Handle("DELETE /api/v1/recipes/{id}", g.Admin(http.HandlerFunc(a.remove)))
	mux.Handle("POST /api/v1/apps/{id}/recipe", g.Admin(http.HandlerFunc(a.changeAppRecipe)))
	mux.Handle("POST /api/v1/apps/{id}/recipe/check", g.Admin(http.HandlerFunc(a.checkAppRecipe)))
}

func (a *RecipesAPI) list(w http.ResponseWriter, r *http.Request) {
	details, err := a.Svc.Details(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]recipeDTO, 0, len(details))
	for _, d := range details {
		if isOrgAdmin(r) {
			out = append(out, toRecipeDTO(d.Recipe, d.Latest, d.AreaIDs))
			continue
		}
		// o admin de área só escolhe a Receita ao criar o app: vê as das áreas dele, sem o conteúdo delas
		mine := []string{}
		for _, id := range d.AreaIDs {
			if canManageArea(r, id) {
				mine = append(mine, id)
			}
		}
		if len(mine) > 0 {
			out = append(out, recipeDTO{ID: d.Recipe.ID, Name: d.Recipe.Name, Version: d.Latest.Version, AreaIDs: mine, CreatedAt: d.Recipe.CreatedAt})
		}
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

// agents lista os agentes de código que o admin pode escolher (os que passaram nos portões técnicos).
func (a *RecipesAPI) agents(w http.ResponseWriter, _ *http.Request) {
	type agentDTO struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		ActionAudit string `json:"actionAudit,omitempty"`
	}
	out := []agentDTO{}
	for _, s := range recipes.Agents() {
		if s.Released {
			out = append(out, agentDTO{ID: s.ID, Kind: s.Kind, ActionAudit: s.ActionAudit})
		}
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

// promptBlocks lista os blocos de instruções que o admin pode escolher na Receita.
func (a *RecipesAPI) promptBlocks(w http.ResponseWriter, _ *http.Request) {
	type stackDTO struct {
		ID           string         `json:"id"`
		StartCommand string         `json:"startCommand"`
		PreviewPort  int            `json:"previewPort"`
		Files        []prompts.File `json:"files"`
	}
	stacks := []stackDTO{}
	for _, id := range prompts.Stacks() {
		if st, err := prompts.StackByID(id); err == nil {
			stacks = append(stacks, stackDTO{ID: st.ID, StartCommand: st.StartCommand, PreviewPort: st.PreviewPort, Files: st.Files})
		}
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{
		"profiles": prompts.Profiles(), "workflows": prompts.Workflows(), "stacks": stacks, "options": prompts.Options(),
		"defaults": map[string]string{"profile": prompts.DefaultProfile, "workflow": prompts.DefaultWorkflow},
	})
}

// promptPreview devolve o AGENTS.md que a Receita montaria, no idioma de quem pede (sem o apêndice que a plataforma
// acrescenta nos agentes de conversa).
func (a *RecipesAPI) promptPreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AgentsMD       string            `json:"agentsMd"`
		Stack          string            `json:"stack"`
		PromptProfile  string            `json:"promptProfile"`
		PromptWorkflow string            `json:"promptWorkflow"`
		PromptOptions  map[string]string `json:"promptOptions"`
		VisualIdentity bool              `json:"visualIdentity"`
	}
	if !decode(w, r, &in) {
		return
	}
	sel := prompts.Selection{Profile: in.PromptProfile, Workflow: in.PromptWorkflow, Stack: in.Stack, Options: in.PromptOptions, VisualIdentity: in.VisualIdentity}
	if err := prompts.Validate(sel); err != nil {
		writeErr(w, fmt.Errorf("%w: %v", recipes.ErrInvalid, err))
		return
	}
	var brand *prompts.Brand
	if in.VisualIdentity && a.Brand != nil {
		b, err := a.Brand.PromptBrand(r.Context(), orgOf(r))
		if err != nil {
			writeErr(w, err)
			return
		}
		brand = b
	}
	text, err := recipes.ComposePrompt(sel, in.AgentsMD, recipes.PromptContext(languageOf(r, a.Settings), "", brand))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]string{"prompt": text})
}

// zooTemplate devolve o modelo padrão do JSON do Zoo Code para a política pedida, ponto de partida da edição.
func (a *RecipesAPI) zooTemplate(w http.ResponseWriter, r *http.Request) {
	policy := r.URL.Query().Get("policy")
	if policy != recipes.ApprovalFull {
		policy = recipes.ApprovalSafe
	}
	tpl, err := workspaces.ZooTemplate(policy, "")
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"template": tpl, "placeholders": recipes.ZooPlaceholders})
}

func (a *RecipesAPI) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string   `json:"name"`
		AreaIDs []string `json:"areaIds"`
		versionBody
	}
	if !decode(w, r, &in) {
		return
	}
	rec, v, err := a.Svc.Create(r.Context(), orgOf(r), actorOf(r), in.Name, in.spec(), in.AreaIDs)
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, toRecipeDTO(*rec, v, in.AreaIDs))
}

func (a *RecipesAPI) newVersion(w http.ResponseWriter, r *http.Request) {
	var in versionBody
	if !decode(w, r, &in) {
		return
	}
	v, err := a.Svc.NewVersion(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), in.spec())
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusCreated, struct {
		Version int `json:"version"`
		versionDTO
	}{v.Version, toVersionDTO(v)})
}

func (a *RecipesAPI) rename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.Svc.Rename(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), in.Name); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *RecipesAPI) setAreas(w http.ResponseWriter, r *http.Request) {
	var in struct {
		AreaIDs []string `json:"areaIds"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := a.Svc.SetAreas(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), in.AreaIDs); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *RecipesAPI) remove(w http.ResponseWriter, r *http.Request) {
	if err := a.Svc.Delete(r.Context(), orgOf(r), actorOf(r), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *RecipesAPI) changeAppRecipe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RecipeID string `json:"recipeId"`
	}
	if !decode(w, r, &in) {
		return
	}
	v, err := a.Updater.Apply(r.Context(), orgOf(r), actorOf(r), r.PathValue("id"), in.RecipeID)
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, struct {
		Version int `json:"version"`
		versionDTO
	}{v.Version, toVersionDTO(v)})
}
