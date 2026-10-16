package api

import (
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/scan"
)

// SecurityAPI expõe o resumo da varredura de segredos por app (admin).
type SecurityAPI struct{ Scan *scan.Service }

// Mount registra as rotas.
func (a *SecurityAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/security", g.Admin(http.HandlerFunc(a.summary)))
	mux.Handle("GET /api/v1/security/count", g.Admin(http.HandlerFunc(a.count)))
	mux.Handle("POST /api/v1/security/scan", g.Admin(http.HandlerFunc(a.rescanAll)))
	mux.Handle("POST /api/v1/security/{appId}/scan", g.Admin(http.HandlerFunc(a.rescan)))
}

func (a *SecurityAPI) summary(w http.ResponseWriter, r *http.Request) {
	list, err := a.Scan.Summaries(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, list)
}

// count devolve o total de achados em aberto, para o contador do menu.
func (a *SecurityAPI) count(w http.ResponseWriter, r *http.Request) {
	n, apps, err := a.Scan.OpenCount(r.Context(), orgOf(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]int{"findings": n, "apps": apps})
}

// rescanAll enfileira a análise de todos os apps com repositório; a fila processa um por vez.
func (a *SecurityAPI) rescanAll(w http.ResponseWriter, r *http.Request) {
	n, err := a.Scan.EnqueueAll(r.Context(), orgOf(r), scan.TriggerPush)
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusAccepted, map[string]int{"queued": n})
}

// rescan enfileira uma nova análise do app, sem esperar o próximo ciclo.
func (a *SecurityAPI) rescan(w http.ResponseWriter, r *http.Request) {
	if _, err := a.Scan.Apps.Get(r.Context(), orgOf(r), r.PathValue("appId")); err != nil {
		writeErr(w, err)
		return
	}
	a.Scan.Enqueue(orgOf(r), r.PathValue("appId"), scan.TriggerPush)
	w.WriteHeader(http.StatusAccepted)
}
