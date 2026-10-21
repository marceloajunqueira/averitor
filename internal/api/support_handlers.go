package api

import (
	"context"
	"net/http"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platform"
)

// SupportAccess é o que o portal do tenant usa da sessão de suporte: trocar o ticket e conferir se a sessão segue válida.
type SupportAccess interface {
	auth.SupportChecker
	Redeem(ctx context.Context, tenantID, ticket string) (sessionID, email string, expires time.Time, err error)
}

// supportEntry troca o ticket da central por uma sessão de suporte neste tenant: o suporte entra como o usuário virtual
// "Suporte da plataforma" (admin, fora das listas de pessoas) e tudo o que fizer vai para a auditoria como suporte. Ticket
// inválido, vencido ou já usado volta para a tela de entrada sem dizer por quê.
func (h *handlers) supportEntry(w http.ResponseWriter, r *http.Request) {
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	sid, email, exp, err := h.Support.Redeem(r.Context(), orgID, r.URL.Query().Get("ticket"))
	if err != nil {
		http.Redirect(w, r, h.BasePath+"/?login_error="+platform.ErrSupportTicketInvalid.Error(), http.StatusFound)
		return
	}
	u, err := h.Users.EnsureSupport(r.Context(), orgID)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	cookie, err := h.Sessions.CreateSupport(r.Context(), u.ID, sid, exp)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	if h.Audit != nil {
		_ = h.Audit.Record(audit.WithSupport(r.Context(), email), audit.Entry{OrgID: orgID, ActorID: u.ID, Action: "support.session_start", TargetType: "tenant", TargetID: orgID})
	}
	h.setCookie(w, auth.CookieName, cookie, exp)
	http.Redirect(w, r, h.BasePath+"/", http.StatusFound)
}
