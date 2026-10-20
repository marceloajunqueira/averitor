package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
)

// platformInfo é a primeira rota do grupo /api/v1/platform/*: diz o modo e confirma o acesso de quem opera a plataforma.
// As demais (servidor, ambientes de todos os tenants, fila, limites e IA) entram nas fases seguintes da spec 004.
func (h *handlers) platformInfo(w http.ResponseWriter, _ *http.Request) {
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"mode": h.mode()})
}
