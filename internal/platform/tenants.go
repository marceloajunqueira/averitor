package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/users"
)

// Erros do ciclo de vida do tenant (códigos estáveis do contrato).
var (
	ErrTenantNotFound  = errors.New("not_found")
	ErrAdminRequired   = errors.New("tenant.admin_required")
	ErrStateInvalid    = errors.New("tenant.state_invalid")
	ErrConfirmMismatch = errors.New("tenant.confirm_mismatch")
	ErrNoTenantDomain  = errors.New("tenant.domain_not_configured")
	// ErrTenantMoving: o tenant está em manutenção por uma movimentação de servidor (suspender e remover esperam).
	ErrTenantMoving = errors.New("tenant.moving")
	// ErrHostInvalid: o servidor escolhido para o tenant não existe ou não pode receber tenants.
	ErrHostInvalid = errors.New("tenant.host_invalid")
)

// Estados do tenant.
const (
	StateProvisioning    = "provisioning"
	StateActive          = "active"
	StateSuspended       = "suspended"
	StateRemoving        = "removing"
	StateMigrationFailed = "migration_failed"
	StateRemoved         = "removed"
)

// Company são os dados da empresa do tenant.
type Company struct {
	LegalName string `json:"legalName,omitempty"`
	Document  string `json:"document,omitempty"`
	Contact   string `json:"contact,omitempty"`
	Notes     string `json:"notes,omitempty"`
}

// Tenant é a linha de platform.db com o endereço principal.
type Tenant struct {
	ID            string  `json:"id"`
	Slug          string  `json:"slug"`
	Name          string  `json:"name"`
	State         string  `json:"state"`
	PlanID        string  `json:"planId,omitempty"`
	Host          string  `json:"host"`
	Company       Company `json:"company"`
	SuspendReason string  `json:"suspendReason,omitempty"`
	SuspendedAt   string  `json:"suspendedAt,omitempty"`
	RemovalDueAt  string  `json:"removalDueAt,omitempty"`
	AppsStopped   bool    `json:"appsStopped"`
	CreatedAt     string  `json:"createdAt"`
	CreatedBy     string  `json:"createdBy,omitempty"`
	// HostID e HostName são o servidor de ambientes do tenant (o local quando não há outro).
	HostID   string `json:"hostId"`
	HostName string `json:"hostName"`
}

// CreateInput é o que a central informa ao cadastrar um tenant.
type CreateInput struct {
	Name        string
	Slug        string
	Company     Company
	PlanID      string
	AdminEmails []string
	// HostID é o servidor onde ficam os ambientes do tenant; vazio = o sugerido (maior folga) ou o local.
	HostID string
}

// HostChooser escolhe e valida o servidor de um tenant (implementado por wshosts, que este pacote não importa).
type HostChooser interface {
	// Suggest devolve o servidor com mais folga entre os que aceitam tenants novos ("" se só há o local).
	Suggest(ctx context.Context) (string, error)
	// Valid devolve um erro se o servidor não existe ou não pode receber um tenant novo.
	Valid(ctx context.Context, hostID string) error
}

// Hooks ligam o ciclo de vida às partes que vivem fora deste pacote (fila, ambientes, destino de publicação). Todos são
// opcionais e idempotentes; sem eles o bloqueio (estado e gateway) continua valendo.
type Hooks struct {
	// Seed semeia o que um tenant novo precisa (Receita padrão).
	Seed func(ctx context.Context, tenantID string) error
	// Suspend cancela a fila do tenant e desliga os ambientes de edição ligados.
	Suspend func(ctx context.Context, tenantID string) error
	// StopApps e StartApps param e religam os apps do tenant no destino de publicação.
	StopApps  func(ctx context.Context, tenantID string) error
	StartApps func(ctx context.Context, tenantID string) error
	// RemoveData apaga o que vive fora do tenant.db (diretórios dos apps).
	RemoveData func(ctx context.Context, tenantID string) error
}

// Tenants administra os tenants (platform.db e o banco de cada um).
type Tenants struct {
	Plat    *db.DB
	Pool    *db.Pool
	Slugs   *Slugs
	Hosts   *HostIndex
	Audit   *Audit
	Invites *Invites
	Users   *users.Store // sobre o banco roteado dos tenants
	Hooks   Hooks
	Log     *slog.Logger
	// Servers (opcional) escolhe o servidor do tenant; sem ele os tenants usam o servidor local.
	Servers HostChooser
	// Guard (opcional) recusa a operação (ErrTenantMoving) enquanto o tenant está em manutenção por uma movimentação de servidor.
	Guard func(ctx context.Context, tenantID string) error
	// AfterRename (opcional) roda depois de renomear o slug de um tenant, por exemplo para renomear a pasta dele no destino de backup (melhor
	// esforço: o erro não desfaz a renomeação).
	AfterRename func(ctx context.Context, tenantID string)
	// Domain é o TENANT_DOMAIN: cada tenant fica em <slug>.<Domain>.
	Domain string
	Now    func() time.Time
}

func (t *Tenants) now() time.Time {
	if t.Now != nil {
		return t.Now()
	}
	return time.Now()
}

func (t *Tenants) log() *slog.Logger {
	if t.Log != nil {
		return t.Log
	}
	return slog.Default()
}

// HostFor monta o endereço principal de um slug.
func (t *Tenants) HostFor(slug string) string { return slug + "." + strings.TrimPrefix(t.Domain, ".") }

// Record grava uma ação de super admin na auditoria da central.
func (t *Tenants) Record(ctx context.Context, actor, action, tenantID, reason string, details map[string]any) {
	t.record(ctx, actor, action, tenantID, reason, details)
}

func (t *Tenants) record(ctx context.Context, actor, action, tenantID, reason string, details map[string]any) {
	if t.Audit == nil {
		return
	}
	if err := t.Audit.Record(ctx, AuditEvent{Actor: actor, Action: action, TenantID: tenantID, TargetType: "tenant", TargetID: tenantID, Reason: reason, Details: details}); err != nil {
		t.log().Warn("não foi possível registrar a auditoria da central", "action", action, "err", err)
	}
}

func (t *Tenants) reload(ctx context.Context) {
	if t.Hosts == nil {
		return
	}
	if err := t.Hosts.Reload(ctx); err != nil {
		t.log().Warn("não foi possível recarregar os endereços dos tenants", "err", err)
	}
}

const tenantCols = `t.id, t.slug, t.name, t.state, COALESCE(t.plan_id,''), COALESCE((SELECT h.host FROM tenant_hosts h WHERE h.tenant_id = t.id AND h.kind = 'primary'),''),
	t.company, t.suspend_reason, COALESCE(t.suspended_at,''), COALESCE(t.removal_due_at,''), t.apps_stopped, t.created_at, t.created_by,
	COALESCE(t.host_id,'local'), COALESCE((SELECT w.name FROM workspace_hosts w WHERE w.id = COALESCE(t.host_id,'local')),'')`

func scanTenant(sc interface{ Scan(...any) error }) (*Tenant, error) {
	var x Tenant
	var company string
	var stopped int
	if err := sc.Scan(&x.ID, &x.Slug, &x.Name, &x.State, &x.PlanID, &x.Host, &company, &x.SuspendReason, &x.SuspendedAt, &x.RemovalDueAt, &stopped, &x.CreatedAt, &x.CreatedBy, &x.HostID, &x.HostName); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(company), &x.Company)
	x.AppsStopped = stopped == 1
	return &x, nil
}

// Get devolve o tenant.
func (t *Tenants) Get(ctx context.Context, id string) (*Tenant, error) {
	x, err := scanTenant(t.Plat.Read.QueryRowContext(ctx, `SELECT `+tenantCols+` FROM tenants t WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrTenantNotFound
	}
	return x, err
}

// List devolve os tenants (menos os removidos de vez), filtrando por estado e por trecho do nome ou do slug.
func (t *Tenants) List(ctx context.Context, state, q string) ([]Tenant, error) {
	query := `SELECT ` + tenantCols + ` FROM tenants t WHERE t.state != 'removed'`
	var args []any
	if state != "" {
		query += ` AND t.state = ?`
		args = append(args, state)
	}
	if q = strings.ToLower(strings.TrimSpace(q)); q != "" {
		query += ` AND (lower(t.name) LIKE ? OR t.slug LIKE ?)`
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(q) + "%"
		args = append(args, like, like)
	}
	rows, err := t.Plat.Read.QueryContext(ctx, query+` ORDER BY t.created_at, t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Tenant{}
	for rows.Next() {
		x, err := scanTenant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *x)
	}
	return out, rows.Err()
}

// Update altera o nome e os dados da empresa.
func (t *Tenants) Update(ctx context.Context, actor, id string, name *string, company *Company) (*Tenant, error) {
	cur, err := t.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if name != nil {
		if cur.Name = strings.TrimSpace(*name); cur.Name == "" {
			return nil, fmt.Errorf("informe o nome do tenant")
		}
	}
	if company != nil {
		cur.Company = *company
	}
	raw, _ := json.Marshal(cur.Company)
	if _, err := t.Plat.Write.ExecContext(ctx, `UPDATE tenants SET name = ?, company = ? WHERE id = ?`, cur.Name, string(raw), id); err != nil {
		return nil, err
	}
	// o nome também fica na organização do banco do tenant (usado no pacote de exportação)
	if name != nil && t.Pool != nil {
		_ = t.Pool.With(ctx, id, func(tc context.Context) error {
			_, err := t.Pool.DB().Write.ExecContext(orgctx.With(tc, id), `UPDATE orgs SET name = ? WHERE id = ?`, cur.Name, id)
			return err
		})
	}
	t.record(ctx, actor, "tenant.update", id, "", nil)
	t.reload(ctx)
	return cur, nil
}

// Create cadastra o tenant e conclui o preparo; se um passo falhar, o tenant fica em provisioning e Resume o retoma.
// Devolve o tenant e os convites (com os tokens, que só existem agora).
func (t *Tenants) Create(ctx context.Context, actor string, in CreateInput) (*Tenant, []*Invite, error) {
	if t.Domain == "" {
		return nil, nil, ErrNoTenantDomain
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, nil, fmt.Errorf("informe o nome do tenant")
	}
	emails := make([]string, 0, len(in.AdminEmails))
	seen := map[string]bool{}
	for _, raw := range in.AdminEmails {
		e, err := NormalizeEmail(raw)
		if err != nil {
			return nil, nil, err
		}
		if !seen[e] {
			seen[e] = true
			emails = append(emails, e)
		}
	}
	if len(emails) == 0 {
		return nil, nil, ErrAdminRequired
	}
	slug, err := t.Slugs.Check(ctx, in.Slug, "")
	if err != nil {
		return nil, nil, err
	}
	hostID, err := t.pickHost(ctx, in.HostID)
	if err != nil {
		return nil, nil, err
	}
	id, now := db.NewID(), t.now().UTC().Format(time.RFC3339Nano)
	company, _ := json.Marshal(in.Company)
	tx, err := t.Plat.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	var plan any
	if in.PlanID != "" {
		plan = in.PlanID
	}
	var host any
	if hostID != "" {
		host = hostID
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tenants (id, slug, name, state, company, plan_id, created_at, created_by, host_id) VALUES (?, ?, ?, 'provisioning', ?, ?, ?, ?, ?)`,
		id, slug, name, string(company), plan, now, actor, host); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, nil, ErrSlugTaken
		}
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES (?, ?, 'primary', ?)`, t.HostFor(slug), id, now); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, nil, ErrSlugTaken
		}
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	t.record(ctx, actor, "tenant.create", id, "", map[string]any{"slug": slug, "admins": len(emails), "host": hostID})

	var invites []*Invite
	for _, e := range emails {
		inv, err := t.Invites.Create(ctx, id, e, actor)
		if err != nil {
			return nil, nil, fmt.Errorf("criar convites (o tenant ficou em provisioning e pode ser retomado): %w", err)
		}
		invites = append(invites, inv)
	}
	if err := t.finish(ctx, id); err != nil {
		return nil, nil, fmt.Errorf("preparar o tenant (ele ficou em provisioning e pode ser retomado): %w", err)
	}
	tn, err := t.Get(ctx, id)
	return tn, invites, err
}

// Resume retoma o preparo de um tenant que ficou em provisioning; os passos são idempotentes.
func (t *Tenants) Resume(ctx context.Context, id string) error {
	tn, err := t.Get(ctx, id)
	if err != nil {
		return err
	}
	if tn.State != StateProvisioning {
		return ErrStateInvalid
	}
	return t.finish(ctx, id)
}

// ResumePending retoma todos os tenants em provisioning (chamada na subida). Os que vêm de uma importação ficam de fora: quem
// os retoma é o comando de importação, repetido.
func (t *Tenants) ResumePending(ctx context.Context) {
	rows, err := t.Plat.Read.QueryContext(ctx, `SELECT id FROM tenants WHERE state = 'provisioning' AND created_by != 'importação'`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := t.finish(ctx, id); err != nil {
			t.log().Warn("não foi possível retomar o preparo do tenant", "tenant", id, "err", err)
		}
	}
}

// finish: banco migrado, organização, receita padrão, admins e estado ativo.
func (t *Tenants) finish(ctx context.Context, id string) error {
	tn, err := t.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := t.Pool.Migrate(ctx, id); err != nil {
		return fmt.Errorf("migrar o banco: %w", err)
	}
	tctx := orgctx.With(ctx, id)
	if err := orgctx.EnsureWithID(tctx, t.Pool.DB(), id, tn.Name); err != nil {
		return fmt.Errorf("criar a organização: %w", err)
	}
	if t.Hooks.Seed != nil {
		if err := t.Hooks.Seed(tctx, id); err != nil {
			return fmt.Errorf("semear a receita padrão: %w", err)
		}
	}
	invs, err := t.Invites.List(ctx, id)
	if err != nil {
		return err
	}
	var emails []string
	seen := map[string]bool{}
	for _, v := range invs {
		if v.RevokedAt == "" && !seen[v.Email] {
			seen[v.Email] = true
			emails = append(emails, v.Email)
		}
	}
	if len(emails) == 0 {
		return ErrAdminRequired
	}
	for _, e := range emails {
		if _, err := t.Users.EnsureBootstrapAdmin(tctx, id, e); err != nil {
			return fmt.Errorf("cadastrar o admin: %w", err)
		}
	}
	if _, err := t.Plat.Write.ExecContext(ctx, `UPDATE tenants SET state = 'active' WHERE id = ? AND state = 'provisioning'`, id); err != nil {
		return err
	}
	t.reload(ctx)
	return nil
}

// SetAdmins troca a lista completa de admins do tenant: quem está na lista vira admin (e é cadastrado se preciso), quem
// não está volta a usuário. Lista vazia é recusada.
func (t *Tenants) SetAdmins(ctx context.Context, actor, id string, emails []string) error {
	tn, err := t.Get(ctx, id)
	if err != nil {
		return err
	}
	if tn.State == StateRemoved {
		return ErrStateInvalid
	}
	want := map[string]bool{}
	var list []string
	for _, raw := range emails {
		e, err := NormalizeEmail(raw)
		if err != nil {
			return err
		}
		if !want[e] {
			want[e] = true
			list = append(list, e)
		}
	}
	if len(list) == 0 {
		return ErrAdminRequired
	}
	tctx := orgctx.With(ctx, id)
	for _, e := range list {
		if _, err := t.Users.EnsureBootstrapAdmin(tctx, id, e); err != nil {
			return err
		}
	}
	all, err := t.Users.List(tctx, id)
	if err != nil {
		return err
	}
	for _, u := range all {
		if u.Role == users.RoleAdmin && !want[strings.ToLower(u.Email)] {
			if err := t.Users.SetRole(tctx, id, u.ID, users.RoleUser); err != nil {
				return err
			}
		}
	}
	t.record(ctx, actor, "tenant.admins", id, "", map[string]any{"admins": list})
	return nil
}

// Admins devolve os e-mails dos admins do tenant.
func (t *Tenants) Admins(ctx context.Context, id string) ([]string, error) {
	all, err := t.Users.List(orgctx.With(ctx, id), id)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, u := range all {
		if u.Role == users.RoleAdmin {
			out = append(out, u.Email)
		}
	}
	return out, nil
}

// HostList devolve os endereços do tenant (principal e aliases).
func (t *Tenants) HostList(ctx context.Context, id string) ([]map[string]string, error) {
	rows, err := t.Plat.Read.QueryContext(ctx, `SELECT host, kind, COALESCE(expires_at,'') FROM tenant_hosts WHERE tenant_id = ? ORDER BY kind, host`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]string{}
	for rows.Next() {
		var host, kind, exp string
		if err := rows.Scan(&host, &kind, &exp); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{"host": host, "kind": kind, "expiresAt": exp})
	}
	return out, rows.Err()
}

// pickHost valida o servidor pedido ou, sem pedido, usa o sugerido. Sem HostChooser, o tenant usa o servidor local (host_id nulo).
func (t *Tenants) pickHost(ctx context.Context, requested string) (string, error) {
	if t.Servers == nil {
		if requested != "" {
			return "", ErrHostInvalid
		}
		return "", nil
	}
	if requested == "" {
		return t.Servers.Suggest(ctx)
	}
	if err := t.Servers.Valid(ctx, requested); err != nil {
		return "", ErrHostInvalid
	}
	return requested, nil
}

// guard consulta a manutenção do tenant antes de suspender ou remover.
func (t *Tenants) guard(ctx context.Context, id string) error {
	if t.Guard == nil {
		return nil
	}
	return t.Guard(ctx, id)
}
