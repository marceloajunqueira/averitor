package api

import (
	"errors"
	"net/http"

	"github.com/craftero/craftero/internal/aikeys"
	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/workspaces"
)

type recipeWarning struct {
	Code   string         `json:"code"`
	Params map[string]any `json:"params,omitempty"`
}

// checkAppRecipe avisa, antes de aplicar a versão mais recente de uma Receita a um app, o que não vai servir (chave de IA
// incompatível com o agente). Os avisos não bloqueiam: o admin decide; o bloqueio é na abertura do ambiente.
func (a *RecipesAPI) checkAppRecipe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RecipeID string `json:"recipeId"`
	}
	if !decode(w, r, &in) {
		return
	}
	app, next, err := a.Updater.Check(r.Context(), orgOf(r), r.PathValue("id"), in.RecipeID)
	if err != nil {
		writeErr(w, err)
		return
	}
	warnings := []recipeWarning{}
	toAgent := apps.AgentOf(next)
	if spec, ok := recipes.Agent(toAgent); ok && spec.IsChat() {
		var ai aikeys.AI
		has := false
		if app.AIKeyID != "" && a.AIKeys != nil {
			v, _, err := a.AIKeys.Resolve(r.Context(), orgOf(r), app.AIKeyID)
			switch {
			case err == nil:
				ai, has = v, true
			case !errors.Is(err, aikeys.ErrNotFound):
				writeErr(w, err)
				return
			}
		}
		if reason, ok := workspaces.CheckAgentKey(spec, &ai, has); !ok {
			warnings = append(warnings, recipeWarning{Code: "agent." + reason, Params: map[string]any{"agent": toAgent}})
		}
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"warnings": warnings, "agent": toAgent})
}
