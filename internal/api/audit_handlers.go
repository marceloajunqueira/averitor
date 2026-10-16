package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/db"
)

// AuditAPI expõe a consulta da trilha de auditoria (admin).
type AuditAPI struct{ DB *db.DB }

// Mount registra as rotas.
func (a *AuditAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/audit", g.Admin(http.HandlerFunc(a.list)))
}

func (a *AuditAPI) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for _, k := range []string{"from", "to"} {
		if v := q.Get(k); v != "" {
			if _, err := time.Parse(time.RFC3339, v); err != nil {
				apierr.Write(w, apierr.BadRequest("", nil))
				return
			}
		}
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	list, err := audit.Query(r.Context(), a.DB, orgOf(r), audit.Filter{From: q.Get("from"), To: q.Get("to"), Action: q.Get("action"), Actor: q.Get("actor"), Target: q.Get("app"), Limit: limit})
	if err != nil {
		writeErr(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, list)
}
