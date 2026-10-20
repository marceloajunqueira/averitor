package api

import (
	"net/http"
	"time"

	"github.com/averitor/averitor/internal/aiproxy"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/db"
)

// AIUsageAPI expõe o relatório de consumo de IA do tenant (só o admin). Os dados vêm do proxy de IA: com o proxy desligado
// (AI_PROXY) o relatório existe, mas vazio, e diz que o proxy está desligado.
type AIUsageAPI struct {
	DB *db.DB
	// Enabled diz se o proxy de IA está ligado nesta instalação.
	Enabled bool
	Now     func() time.Time
}

// Mount registra as rotas.
func (a *AIUsageAPI) Mount(mux *http.ServeMux, g Guards) {
	mux.Handle("GET /api/v1/ai/usage", g.Admin(http.HandlerFunc(a.usage)))
	mux.Handle("GET /api/v1/ai/usage/export", g.Admin(http.HandlerFunc(a.export)))
}

func (a *AIUsageAPI) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// parseDay lê uma data (AAAA-MM-DD, em UTC) ou um instante RFC 3339.
func parseDay(s string) (time.Time, bool, error) {
	if s == "" {
		return time.Time{}, false, nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, true, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	return t, false, err
}

func (a *AIUsageAPI) query(w http.ResponseWriter, r *http.Request) (aiproxy.ReportQuery, bool) {
	q := r.URL.Query()
	rq := aiproxy.ReportQuery{GroupBy: q.Get("groupBy"), AppID: q.Get("app")}
	switch rq.GroupBy {
	case "", aiproxy.GroupApp, aiproxy.GroupUser, aiproxy.GroupKey, aiproxy.GroupModel, aiproxy.GroupDay, aiproxy.GroupMinute, aiproxy.GroupKeyMinute:
	default:
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
		return rq, false
	}
	from, _, err1 := parseDay(q.Get("from"))
	to, toIsDay, err2 := parseDay(q.Get("to"))
	if err1 != nil || err2 != nil {
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
		return rq, false
	}
	if toIsDay {
		to = to.AddDate(0, 0, 1) // o dia final entra inteiro
	}
	if !from.IsZero() && !to.IsZero() && !from.Before(to) {
		apierr.Write(w, apierr.BadRequest(apierr.CodeBadRequest, nil))
		return rq, false
	}
	rq.From, rq.To = from, to
	return rq, true
}

func (a *AIUsageAPI) usage(w http.ResponseWriter, r *http.Request) {
	rq, ok := a.query(w, r)
	if !ok {
		return
	}
	rep, err := aiproxy.BuildReport(r.Context(), a.DB, rq, a.now())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"enabled": a.Enabled, "report": rep})
}

func (a *AIUsageAPI) export(w http.ResponseWriter, r *http.Request) {
	rq, ok := a.query(w, r)
	if !ok {
		return
	}
	rep, err := aiproxy.BuildReport(r.Context(), a.DB, rq, a.now())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="consumo-ia-`+rep.GroupBy+`.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_ = rep.WriteCSV(w)
}
