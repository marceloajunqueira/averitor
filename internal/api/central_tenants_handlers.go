package api

import (
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/platform"
	"github.com/averitor/averitor/internal/tenantlimits"
	"github.com/averitor/averitor/internal/wshosts"
)

// CentralTenants são as rotas /api/v1/central/tenants/* e /central/audit.
type CentralTenants struct {
	Tenants *platform.Tenants
	Audit   *platform.Audit
	// Support abre as sessões de suporte (entrada de um super admin no portal de um tenant); nil desliga as rotas.
	Support *platform.Support
	// Moves (opcional, multi-tenant) traz a movimentação de servidor para a lista e o detalhe do tenant.
	Moves *wshosts.TenantMoveService
	// Limits (opcional, multi-tenant) traz a cota do tenant para o detalhe e aceita `limits` na criação.
	Limits *tenantlimits.Store
	Log    *slog.Logger
	// Scheme é "https" ou "http", para montar o link do convite.
	Scheme string
}

// Mount registra as rotas; auth é o guarda CentralAuth.
func (c *CentralTenants) Mount(mux *http.ServeMux, guard func(http.Handler) http.Handler) {
	h := func(f http.HandlerFunc) http.Handler { return guard(f) }
	mux.Handle("GET /api/v1/central/tenants", h(c.list))
	mux.Handle("POST /api/v1/central/tenants", h(c.create))
	mux.Handle("GET /api/v1/central/tenants/{id}", h(c.get))
	mux.Handle("PATCH /api/v1/central/tenants/{id}", h(c.patch))
	mux.Handle("PUT /api/v1/central/tenants/{id}/admins", h(c.setAdmins))
	mux.Handle("POST /api/v1/central/tenants/{id}/invites", h(c.invite))
	mux.Handle("DELETE /api/v1/central/tenants/{id}/invites/{inviteId}", h(c.revokeInvite))
	mux.Handle("POST /api/v1/central/tenants/{id}/resume", h(c.resume))
	mux.Handle("POST /api/v1/central/tenants/{id}/suspend", h(c.suspend))
	mux.Handle("POST /api/v1/central/tenants/{id}/reactivate", h(c.reactivate))
	mux.Handle("POST /api/v1/central/tenants/{id}/rename", h(c.rename))
	mux.Handle("GET /api/v1/central/tenants/{id}/removal-summary", h(c.removalSummary))
	mux.Handle("POST /api/v1/central/tenants/{id}/remove", h(c.remove))
	mux.Handle("POST /api/v1/central/tenants/{id}/cancel-removal", h(c.cancelRemoval))
	mux.Handle("GET /api/v1/central/audit", h(c.audit))
	mux.Handle("GET /api/v1/central/jobs", h(c.jobs))
	if c.Support != nil {
		mux.Handle("POST /api/v1/central/tenants/{id}/support-session", h(c.startSupport))
		mux.Handle("DELETE /api/v1/central/support-sessions/{id}", h(c.endSupport))
	}
}

func tenantErr(err error) error {
	switch {
	case errors.Is(err, platform.ErrTenantNotFound):
		return apierr.NotFound()
	case errors.Is(err, platform.ErrSlugInvalid), errors.Is(err, platform.ErrAdminRequired), errors.Is(err, platform.ErrConfirmMismatch),
		errors.Is(err, platform.ErrInvalidEmail), errors.Is(err, platform.ErrNoTenantDomain):
		return apierr.BadRequest(err.Error(), nil)
	case errors.Is(err, platform.ErrSlugTaken), errors.Is(err, platform.ErrSlugReserved), errors.Is(err, platform.ErrStateInvalid), errors.Is(err, platform.ErrInviteInvalid), errors.Is(err, platform.ErrTenantMoving):
		return apierr.Conflict(err.Error(), nil)
	case errors.Is(err, platform.ErrHostInvalid), errors.Is(err, tenantlimits.ErrInvalid):
		return apierr.BadRequest(err.Error(), nil)
	}
	return err
}

type inviteDTO struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Link      string `json:"link,omitempty"`
	ExpiresAt string `json:"expiresAt"`
	UsedAt    string `json:"usedAt,omitempty"`
	RevokedAt string `json:"revokedAt,omitempty"`
}

func (c *CentralTenants) log() *slog.Logger {
	if c.Log != nil {
		return c.Log
	}
	return slog.Default()
}

func (c *CentralTenants) scheme() string {
	if c.Scheme == "" {
		return "https"
	}
	return c.Scheme
}

func (c *CentralTenants) link(host, token string) string {
	return c.scheme() + "://" + host + "/auth/invite?token=" + token
}

func (c *CentralTenants) list(w http.ResponseWriter, r *http.Request) {
	items, err := c.Tenants.List(r.Context(), r.URL.Query().Get("state"), r.URL.Query().Get("q"))
	if err != nil {
		apierr.Write(w, err)
		return
	}
	usage := map[string]*tenantlimits.View{}
	if c.Limits != nil { // uma leitura agregada para a página inteira, nunca uma consulta por tenant
		if usage, err = c.Limits.Views(r.Context()); err != nil {
			apierr.Write(w, err)
			return
		}
	}
	sortTenants(items, usage, r.URL.Query().Get("sort"))
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	const size = 50
	total := len(items)
	if page < 1 {
		page = 1
	}
	from := min((page-1)*size, total)
	items = items[from:min(from+size, total)]
	out := make([]tenantItem, len(items))
	for i, t := range items {
		out[i].Tenant = t
		if c.Limits != nil {
			out[i].Usage = usage[t.ID]
			if out[i].Usage == nil {
				out[i].Usage = &tenantlimits.View{}
			}
		}
	}
	c.attachMoves(r, out)
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": out, "total": total})
}

// tenantItem é um tenant da lista da central, com a movimentação de servidor ativa quando há.
type tenantItem struct {
	platform.Tenant
	Move  *moveBrief         `json:"move,omitempty"`
	Usage *tenantlimits.View `json:"usage,omitempty"`
}

// sortTenants ordena a lista: por nome (padrão) ou pelo maior consumo de memória reservada, CPU reservada ou disco medido.
func sortTenants(items []platform.Tenant, usage map[string]*tenantlimits.View, by string) {
	key := func(t platform.Tenant) int64 {
		u := usage[t.ID]
		if u == nil {
			return 0
		}
		switch by {
		case "memory":
			return u.Memory.Used
		case "cpu":
			return u.CPU.Used
		}
		return u.Disk.Used
	}
	switch by {
	case "memory", "cpu", "disk":
		sort.SliceStable(items, func(i, j int) bool { return key(items[i]) > key(items[j]) })
	default:
		sort.SliceStable(items, func(i, j int) bool { return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name) })
	}
}

type moveBrief struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	BytesCopied int64  `json:"bytesCopied"`
	BytesTotal  int64  `json:"bytesTotal"`
}

// attachMoves anexa a movimentação ativa (fila, desligando ou copiando) a cada tenant da página, numa só consulta.
func (c *CentralTenants) attachMoves(r *http.Request, items []tenantItem) {
	if c.Moves == nil || len(items) == 0 {
		return
	}
	active, err := c.Moves.List(r.Context())
	if err != nil {
		c.log().Warn("não foi possível ler as movimentações", "err", err)
		return
	}
	byTenant := map[string]*moveBrief{}
	for _, m := range active {
		byTenant[m.TenantID] = &moveBrief{ID: m.ID, State: m.State, BytesCopied: m.BytesCopied, BytesTotal: m.BytesTotal}
	}
	for i := range items {
		items[i].Move = byTenant[items[i].ID]
	}
}

type createBody struct {
	Name        string               `json:"name"`
	Slug        string               `json:"slug"`
	Company     platform.Company     `json:"company"`
	PlanID      string               `json:"planId"`
	AdminEmails []string             `json:"adminEmails"`
	HostID      string               `json:"hostId"`
	Limits      *tenantlimits.Limits `json:"limits"`
}

func (c *CentralTenants) create(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var in createBody
	if !decode(w, r, &in) {
		return
	}
	if in.Limits != nil {
		if err := in.Limits.Validate(); err != nil {
			apierr.Write(w, tenantErr(err))
			return
		}
	}
	tn, invites, err := c.Tenants.Create(r.Context(), a.Email, platform.CreateInput{Name: in.Name, Slug: in.Slug, Company: in.Company, PlanID: in.PlanID, AdminEmails: in.AdminEmails, HostID: in.HostID})
	if err != nil {
		if !isDomainErr(err) {
			c.log().Warn("falha ao criar o tenant", "err", err)
		}
		apierr.Write(w, tenantErr(err))
		return
	}
	if in.Limits != nil && !in.Limits.Empty() && c.Limits != nil {
		if err := c.Limits.Put(r.Context(), tn.ID, *in.Limits, a.Email); err != nil {
			c.log().Warn("o tenant foi criado, mas a cota não foi gravada", "tenant", tn.ID, "err", err)
		} else {
			c.Tenants.Record(r.Context(), a.Email, "tenant.limits", tn.ID, "", limitsDetails(*in.Limits))
		}
	}
	out := make([]inviteDTO, 0, len(invites))
	for _, i := range invites {
		out = append(out, inviteDTO{ID: i.ID, Email: i.Email, Link: c.link(tn.Host, i.Token), ExpiresAt: i.ExpiresAt})
	}
	apierr.WriteJSON(w, http.StatusCreated, map[string]any{"tenant": tn, "invites": out})
}

func isDomainErr(err error) bool {
	var ae *apierr.Error
	return errors.As(tenantErr(err), &ae)
}

func (c *CentralTenants) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tn, err := c.Tenants.Get(r.Context(), id)
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	admins, err := c.Tenants.Admins(r.Context(), id)
	if err != nil && tn.State != platform.StateProvisioning {
		c.log().Warn("não foi possível ler os admins do tenant", "tenant", id, "err", err)
	}
	invs, _ := c.Tenants.Invites.List(r.Context(), id)
	dto := make([]inviteDTO, 0, len(invs))
	for _, i := range invs {
		dto = append(dto, inviteDTO{ID: i.ID, Email: i.Email, ExpiresAt: i.ExpiresAt, UsedAt: i.UsedAt, RevokedAt: i.RevokedAt})
	}
	hosts, _ := c.Tenants.HostList(r.Context(), id)
	out := map[string]any{"tenant": tn, "admins": admins, "invites": dto, "hosts": hosts}
	if c.Limits != nil {
		if v, err := c.Limits.View(r.Context(), id); err == nil {
			out["limits"], out["usage"] = v.Limits, v
		}
	}
	if c.Moves != nil {
		if mv, err := c.Moves.Latest(r.Context(), id); err == nil {
			out["move"] = mv
		}
		if hist, err := c.Moves.History(r.Context(), id, 5); err == nil {
			out["moveHistory"] = hist
		}
		if mis, err := c.Moves.Misplaced(r.Context(), id); err == nil {
			out["misplaced"] = mis
		}
	}
	apierr.WriteJSON(w, http.StatusOK, out)
}

func (c *CentralTenants) patch(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var in struct {
		Name    *string           `json:"name"`
		Company *platform.Company `json:"company"`
	}
	if !decode(w, r, &in) {
		return
	}
	tn, err := c.Tenants.Update(r.Context(), a.Email, r.PathValue("id"), in.Name, in.Company)
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, tn)
}

func (c *CentralTenants) setAdmins(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var in struct {
		Emails []string `json:"emails"`
	}
	if !decode(w, r, &in) {
		return
	}
	if err := c.Tenants.SetAdmins(r.Context(), a.Email, r.PathValue("id"), in.Emails); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	admins, _ := c.Tenants.Admins(r.Context(), r.PathValue("id"))
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"admins": admins})
}

func (c *CentralTenants) invite(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var in struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	tn, err := c.Tenants.Get(r.Context(), id)
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	if tn.State == platform.StateRemoved || tn.State == platform.StateRemoving {
		apierr.Write(w, tenantErr(platform.ErrStateInvalid))
		return
	}
	inv, err := c.Tenants.Invites.Create(r.Context(), id, in.Email, a.Email)
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	c.Tenants.Record(r.Context(), a.Email, "tenant.invite", id, "", map[string]any{"email": inv.Email})
	apierr.WriteJSON(w, http.StatusCreated, inviteDTO{ID: inv.ID, Email: inv.Email, Link: c.link(tn.Host, inv.Token), ExpiresAt: inv.ExpiresAt})
}

func (c *CentralTenants) revokeInvite(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	if err := c.Tenants.Invites.Revoke(r.Context(), r.PathValue("id"), r.PathValue("inviteId")); err != nil {
		if errors.Is(err, platform.ErrInviteInvalid) {
			apierr.Write(w, apierr.NotFound())
			return
		}
		apierr.Write(w, err)
		return
	}
	c.Tenants.Record(r.Context(), a.Email, "tenant.invite_revoked", r.PathValue("id"), "", nil)
	w.WriteHeader(http.StatusNoContent)
}

// reasonBody lê o motivo das ações destrutivas; vazio é recusado.
func reasonBody(w http.ResponseWriter, r *http.Request, extra ...*string) (string, bool) {
	in := struct {
		Reason  string `json:"reason"`
		Confirm string `json:"confirm"`
	}{}
	if !decode(w, r, &in) {
		return "", false
	}
	if in.Reason = strings.TrimSpace(in.Reason); in.Reason == "" {
		apierr.Write(w, apierr.BadRequest("reason_required", nil))
		return "", false
	}
	if len(extra) > 0 {
		*extra[0] = in.Confirm
	}
	return in.Reason, true
}

// resume retoma o preparo de um tenant que ficou em provisioning depois de uma falha.
func (c *CentralTenants) resume(w http.ResponseWriter, r *http.Request) {
	if err := c.Tenants.Resume(r.Context(), r.PathValue("id")); err != nil {
		if !isDomainErr(err) {
			c.log().Warn("falha ao retomar o preparo do tenant", "err", err)
		}
		apierr.Write(w, tenantErr(err))
		return
	}
	tn, _ := c.Tenants.Get(r.Context(), r.PathValue("id"))
	apierr.WriteJSON(w, http.StatusOK, tn)
}

func (c *CentralTenants) suspend(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	reason, ok := reasonBody(w, r)
	if !ok {
		return
	}
	if err := c.Tenants.Suspend(r.Context(), a.Email, r.PathValue("id"), reason); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (c *CentralTenants) reactivate(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	if err := c.Tenants.Reactivate(r.Context(), a.Email, r.PathValue("id")); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (c *CentralTenants) rename(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var in struct {
		Slug string `json:"slug"`
	}
	if !decode(w, r, &in) {
		return
	}
	res, err := c.Tenants.Rename(r.Context(), a.Email, r.PathValue("id"), in.Slug)
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, res)
}

func (c *CentralTenants) removalSummary(w http.ResponseWriter, r *http.Request) {
	sum, err := c.Tenants.RemovalSummary(r.Context(), r.PathValue("id"))
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	apierr.WriteJSON(w, http.StatusOK, sum)
}

func (c *CentralTenants) remove(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var confirm string
	reason, ok := reasonBody(w, r, &confirm)
	if !ok {
		return
	}
	if err := c.Tenants.Remove(r.Context(), a.Email, r.PathValue("id"), confirm, reason); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (c *CentralTenants) cancelRemoval(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	if err := c.Tenants.CancelRemoval(r.Context(), a.Email, r.PathValue("id")); err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	tn, _ := c.Tenants.Get(r.Context(), r.PathValue("id"))
	apierr.WriteJSON(w, http.StatusOK, tn)
}

func (c *CentralTenants) audit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	if page < 1 {
		page = 1
	}
	const size = 100
	rows, err := c.Audit.List(r.Context(), platform.AuditQuery{TenantID: q.Get("tenant"), Actor: q.Get("actor"), Action: q.Get("action"),
		From: q.Get("from"), To: q.Get("to"), Limit: size, Offset: (page - 1) * size})
	if err != nil {
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": rows, "page": page})
}

// jobs mostra a última execução de cada tarefa periódica por tenant (platform.db, job_runs); com ?failing=1 só as que falharam.
func (c *CentralTenants) jobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	query := `SELECT j.tenant_id, t.slug, j.job, j.last_started_at, COALESCE(j.last_ok_at, ''), j.last_error, j.duration_ms
		FROM job_runs j JOIN tenants t ON t.id = j.tenant_id WHERE 1 = 1`
	var args []any
	if tenant := q.Get("tenant"); tenant != "" {
		query += ` AND (j.tenant_id = ? OR t.slug = ?)`
		args = append(args, tenant, tenant)
	}
	if q.Get("failing") == "1" {
		query += ` AND j.last_error != ''`
	}
	query += ` ORDER BY t.slug, j.job LIMIT 1000`
	rows, err := c.Tenants.Plat.Read.QueryContext(r.Context(), query, args...)
	if err != nil {
		apierr.Write(w, err)
		return
	}
	defer rows.Close()
	type jobRun struct {
		TenantID   string `json:"tenantId"`
		TenantSlug string `json:"tenantSlug"`
		Job        string `json:"job"`
		StartedAt  string `json:"lastStartedAt"`
		OKAt       string `json:"lastOkAt"`
		Error      string `json:"lastError"`
		DurationMS int64  `json:"durationMs"`
	}
	out := []jobRun{}
	for rows.Next() {
		var j jobRun
		if err := rows.Scan(&j.TenantID, &j.TenantSlug, &j.Job, &j.StartedAt, &j.OKAt, &j.Error, &j.DurationMS); err != nil {
			apierr.Write(w, err)
			return
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		apierr.Write(w, err)
		return
	}
	apierr.WriteJSON(w, http.StatusOK, map[string]any{"items": out})
}

// startSupport abre uma sessão de suporte no tenant e devolve o endereço de entrada (ticket de uso único, 120 s). O motivo é
// obrigatório e fica na auditoria da central; as ações feitas dentro vão para a auditoria do tenant como "Suporte da plataforma".
func (c *CentralTenants) startSupport(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	var in struct {
		Reason string `json:"reason"`
	}
	if !decode(w, r, &in) {
		return
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		apierr.Write(w, apierr.BadRequest("reason_required", nil))
		return
	}
	id := r.PathValue("id")
	tn, err := c.Tenants.Get(r.Context(), id)
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	sid, ticket, exp, err := c.Support.Start(r.Context(), id, a.Email, reason)
	switch {
	case errors.Is(err, platform.ErrSupportTenantState):
		apierr.Write(w, apierr.New(http.StatusConflict, "support.tenant_not_active", nil))
		return
	case err != nil:
		apierr.Write(w, tenantErr(err))
		return
	}
	c.Tenants.Record(r.Context(), a.Email, "support.start", id, reason, map[string]any{"sessionId": sid, "expiresAt": exp.UTC().Format(time.RFC3339)})
	apierr.WriteJSON(w, http.StatusCreated, map[string]any{
		"sessionId": sid, "expiresAt": exp.UTC().Format(time.RFC3339),
		"url": c.scheme() + "://" + tn.Host + "/auth/support?ticket=" + ticket,
	})
}

// endSupport encerra uma sessão de suporte (de qualquer super admin); a sessão no portal do tenant deixa de valer na hora.
func (c *CentralTenants) endSupport(w http.ResponseWriter, r *http.Request) {
	a, _ := CentralAdmin(r.Context())
	tenantID, err := c.Support.End(r.Context(), r.PathValue("id"), a.Email)
	if err != nil {
		apierr.Write(w, tenantErr(err))
		return
	}
	c.Tenants.Record(r.Context(), a.Email, "support.end", tenantID, "", map[string]any{"sessionId": r.PathValue("id")})
	w.WriteHeader(http.StatusNoContent)
}
