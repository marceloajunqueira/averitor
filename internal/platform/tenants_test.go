package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/users"
)

type tenantEnv struct {
	t       *Tenants
	dir     string
	now     time.Time
	stopped []string
	started []string
	stopErr error
	removed []string
	seeded  []string
	jobsOff []string
}

func newTenantEnv(t *testing.T) *tenantEnv {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	plat, err := platformdb.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	pool := db.NewPool(dir, db.PoolOptions{MaxOpen: 8})
	t.Cleanup(func() { _ = pool.Close(); _ = plat.Close() })
	e := &tenantEnv{dir: dir, now: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
	now := func() time.Time { return e.now }
	hosts := NewHostIndex(plat, "central.exemplo.com")
	e.t = &Tenants{
		Plat: plat, Pool: pool, Domain: "exemplo.com", Hosts: hosts, Now: now,
		Slugs:   &Slugs{DB: plat, CentralHost: "central.exemplo.com", Now: now},
		Audit:   &Audit{DB: plat, Now: now},
		Invites: &Invites{DB: plat, Now: now},
		Users:   users.New(pool.DB()),
		Hooks: Hooks{
			Seed:       func(_ context.Context, id string) error { e.seeded = append(e.seeded, id); return nil },
			Suspend:    func(_ context.Context, id string) error { e.jobsOff = append(e.jobsOff, id); return nil },
			StopApps:   func(_ context.Context, id string) error { e.stopped = append(e.stopped, id); return e.stopErr },
			StartApps:  func(_ context.Context, id string) error { e.started = append(e.started, id); return nil },
			RemoveData: func(_ context.Context, id string) error { e.removed = append(e.removed, id); return nil },
		},
	}
	return e
}

func (e *tenantEnv) create(t *testing.T, slug string, admins ...string) (*Tenant, []*Invite) {
	t.Helper()
	tn, inv, err := e.t.Create(context.Background(), "ana@x.com", CreateInput{Name: "Empresa " + slug, Slug: slug, AdminEmails: admins})
	if err != nil {
		t.Fatal(err)
	}
	return tn, inv
}

func TestCreateTenantPreparesEverything(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, inv := e.create(t, "acme", "Dono@Acme.com", "dona@acme.com")
	if tn.State != StateActive || tn.Host != "acme.exemplo.com" || len(inv) != 2 || inv[0].Token == "" {
		t.Fatalf("tenant = %+v convites = %d", tn, len(inv))
	}
	if len(e.seeded) != 1 || e.seeded[0] != tn.ID {
		t.Errorf("receita padrão não semeada: %v", e.seeded)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "tenants", tn.ID, "tenant.db")); err != nil {
		t.Errorf("o banco do tenant não foi criado: %v", err)
	}
	admins, _ := e.t.Admins(ctx, tn.ID)
	if len(admins) != 2 {
		t.Errorf("admins = %v", admins)
	}
	if class, ref := e.t.Hosts.Classify("acme.exemplo.com"); class != ClassTenant || ref.ID != tn.ID {
		t.Errorf("o host não foi indexado: %v %+v", class, ref)
	}
	// dois tenants têm bancos separados
	other, _ := e.create(t, "beta", "x@beta.com")
	if other.ID == tn.ID {
		t.Fatal("ids iguais")
	}
	bAdmins, _ := e.t.Admins(ctx, other.ID)
	if len(bAdmins) != 1 || bAdmins[0] != "x@beta.com" {
		t.Errorf("admins de beta = %v", bAdmins)
	}
}

func TestCreateTenantValidation(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	if _, _, err := e.t.Create(ctx, "a", CreateInput{Name: "X", Slug: "xyz"}); !errors.Is(err, ErrAdminRequired) {
		t.Errorf("sem admin: %v", err)
	}
	if _, _, err := e.t.Create(ctx, "a", CreateInput{Name: "X", Slug: "www", AdminEmails: []string{"a@b.com"}}); !errors.Is(err, ErrSlugReserved) {
		t.Errorf("slug reservado: %v", err)
	}
	if _, _, err := e.t.Create(ctx, "a", CreateInput{Name: "X", Slug: "x", AdminEmails: []string{"a@b.com"}}); !errors.Is(err, ErrSlugInvalid) {
		t.Errorf("slug curto: %v", err)
	}
	if _, _, err := e.t.Create(ctx, "a", CreateInput{Name: "X", Slug: "xyz", AdminEmails: []string{"nao-e-email"}}); !errors.Is(err, ErrInvalidEmail) {
		t.Errorf("e-mail inválido: %v", err)
	}
	e.create(t, "acme", "a@acme.com")
	if _, _, err := e.t.Create(ctx, "a", CreateInput{Name: "X", Slug: "acme", AdminEmails: []string{"a@b.com"}}); !errors.Is(err, ErrSlugTaken) {
		t.Errorf("slug em uso: %v", err)
	}
	e.t.Domain = ""
	if _, _, err := e.t.Create(ctx, "a", CreateInput{Name: "X", Slug: "novo", AdminEmails: []string{"a@b.com"}}); !errors.Is(err, ErrNoTenantDomain) {
		t.Errorf("sem domínio: %v", err)
	}
}

func TestCreateTenantIsResumableAfterAFailure(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	fail := true
	e.t.Hooks.Seed = func(_ context.Context, id string) error {
		if fail {
			return errors.New("falha ao semear")
		}
		e.seeded = append(e.seeded, id)
		return nil
	}
	_, _, err := e.t.Create(ctx, "a", CreateInput{Name: "Acme", Slug: "acme", AdminEmails: []string{"a@acme.com"}})
	if err == nil || !strings.Contains(err.Error(), "provisioning") {
		t.Fatalf("a falha deveria avisar que dá para retomar: %v", err)
	}
	list, _ := e.t.List(ctx, StateProvisioning, "")
	if len(list) != 1 {
		t.Fatalf("o tenant deveria ficar em provisioning: %v", list)
	}
	id := list[0].ID
	if class, _ := e.t.Hosts.Classify("acme.exemplo.com"); class == ClassTenant {
		t.Log("host ainda não indexado em provisioning é esperado")
	}
	fail = false
	if err := e.t.Resume(ctx, id); err != nil {
		t.Fatal(err)
	}
	tn, _ := e.t.Get(ctx, id)
	if tn.State != StateActive {
		t.Fatalf("estado = %s", tn.State)
	}
	if err := e.t.Resume(ctx, id); !errors.Is(err, ErrStateInvalid) {
		t.Errorf("retomar um tenant ativo: %v", err)
	}
	if admins, _ := e.t.Admins(ctx, id); len(admins) != 1 {
		t.Errorf("admins = %v", admins)
	}
}

func TestInviteIsSingleUseExpiresAndRevokes(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, inv := e.create(t, "acme", "dono@acme.com")
	other, _ := e.create(t, "beta", "x@beta.com")
	i := e.t.Invites

	if _, _, err := i.Redeem(ctx, other.ID, inv[0].Token); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("o convite de um tenant não abre outro: %v", err)
	}
	if _, _, err := i.Redeem(ctx, tn.ID, "token-errado"); !errors.Is(err, ErrInviteInvalid) {
		t.Fatalf("token errado: %v", err)
	}
	sess, cookie, err := i.Redeem(ctx, tn.ID, inv[0].Token)
	if err != nil || sess.Email != "dono@acme.com" {
		t.Fatalf("resgate: %+v %v", sess, err)
	}
	if _, _, err := i.Redeem(ctx, tn.ID, inv[0].Token); !errors.Is(err, ErrInviteInvalid) {
		t.Errorf("segundo uso: %v", err)
	}
	if _, err := i.Lookup(ctx, tn.ID, cookie); err != nil {
		t.Errorf("sessão de primeiro acesso: %v", err)
	}
	if _, err := i.Lookup(ctx, other.ID, cookie); err == nil {
		t.Error("a sessão não vale em outro tenant")
	}
	if err := i.EndTenant(ctx, tn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := i.Lookup(ctx, tn.ID, cookie); err == nil {
		t.Error("login ativo encerra a sessão de primeiro acesso")
	}

	// reenviar revoga o anterior
	first, _ := i.Create(ctx, tn.ID, "novo@acme.com", "ana@x.com")
	second, _ := i.Create(ctx, tn.ID, "novo@acme.com", "ana@x.com")
	if _, _, err := i.Redeem(ctx, tn.ID, first.Token); !errors.Is(err, ErrInviteInvalid) {
		t.Errorf("convite substituído: %v", err)
	}
	if _, _, err := i.Redeem(ctx, tn.ID, second.Token); err != nil {
		t.Errorf("convite novo: %v", err)
	}
	// revogar e expirar
	third, _ := i.Create(ctx, tn.ID, "outro@acme.com", "ana@x.com")
	if err := i.Revoke(ctx, tn.ID, third.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := i.Redeem(ctx, tn.ID, third.Token); !errors.Is(err, ErrInviteInvalid) {
		t.Errorf("revogado: %v", err)
	}
	fourth, _ := i.Create(ctx, tn.ID, "quarto@acme.com", "ana@x.com")
	e.now = e.now.Add(73 * time.Hour)
	if _, _, err := i.Redeem(ctx, tn.ID, fourth.Token); !errors.Is(err, ErrInviteInvalid) {
		t.Errorf("expirado: %v", err)
	}
	// o token não é guardado em claro
	var n int
	_ = e.t.Plat.Read.QueryRow(`SELECT COUNT(1) FROM tenant_invites WHERE token_hash = ?`, fourth.Token).Scan(&n)
	if n != 0 {
		t.Error("o banco não pode guardar o token")
	}
}

func TestSuspendAndReactivate(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, _ := e.create(t, "acme", "dono@acme.com")

	if err := e.t.Reactivate(ctx, "a", tn.ID); !errors.Is(err, ErrStateInvalid) {
		t.Errorf("reativar ativo: %v", err)
	}
	if err := e.t.Suspend(ctx, "ana@x.com", tn.ID, "inadimplência"); err != nil {
		t.Fatal(err)
	}
	got, _ := e.t.Get(ctx, tn.ID)
	if got.State != StateSuspended || got.SuspendReason != "inadimplência" || !got.AppsStopped {
		t.Fatalf("suspenso = %+v", got)
	}
	if len(e.jobsOff) != 1 || len(e.stopped) != 1 {
		t.Errorf("hooks: fila=%v apps=%v", e.jobsOff, e.stopped)
	}
	if class, ref := e.t.Hosts.Classify("acme.exemplo.com"); class != ClassTenant || ref.State != StateSuspended {
		t.Errorf("o índice de hosts deve refletir a suspensão: %v %+v", class, ref)
	}
	if err := e.t.Suspend(ctx, "a", tn.ID, "x"); !errors.Is(err, ErrStateInvalid) {
		t.Errorf("suspender de novo: %v", err)
	}
	if err := e.t.Reactivate(ctx, "ana@x.com", tn.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = e.t.Get(ctx, tn.ID)
	if got.State != StateActive || got.AppsStopped || len(e.started) != 1 {
		t.Fatalf("reativado = %+v started=%v", got, e.started)
	}
}

func TestSuspendKeepsRetryingWhenThePublisherIsDown(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, _ := e.create(t, "acme", "dono@acme.com")
	e.stopErr = errors.New("coolify fora do ar")
	if err := e.t.Suspend(ctx, "a", tn.ID, "x"); err != nil {
		t.Fatalf("o bloqueio vale mesmo com o destino fora do ar: %v", err)
	}
	got, _ := e.t.Get(ctx, tn.ID)
	if got.State != StateSuspended || got.AppsStopped {
		t.Fatalf("estado = %+v", got)
	}
	if n, _ := e.t.ReconcileApps(ctx); n != 1 {
		t.Errorf("pendentes = %d", n)
	}
	e.stopErr = nil
	if n, _ := e.t.ReconcileApps(ctx); n != 0 {
		t.Errorf("pendentes depois de voltar = %d", n)
	}
	if got, _ = e.t.Get(ctx, tn.ID); !got.AppsStopped {
		t.Error("deveria confirmar a parada")
	}
	if n, _ := e.t.ReconcileApps(ctx); n != 0 || len(e.stopped) != 3 {
		t.Errorf("confirmado não repete: pendentes=%d paradas=%d", n, len(e.stopped))
	}
}

func TestRenameKeepsAliasReservesSlugAndEndsSessions(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, _ := e.create(t, "acme", "dono@acme.com")
	tctx := orgctx.With(ctx, tn.ID)
	u, _ := e.t.Users.Create(tctx, tn.ID, "maria@acme.com", "Maria", users.RoleUser)
	_, err := e.t.Pool.DB().Write.ExecContext(tctx, `INSERT INTO sessions (id, user_id, created_at, expires_at) VALUES ('s1', ?, 'x', 'y')`, u.ID)
	if err != nil {
		t.Fatal(err)
	}

	res, err := e.t.Rename(ctx, "ana@x.com", tn.ID, "Acme-Novo")
	if err != nil {
		t.Fatal(err)
	}
	if res.Tenant.Slug != "acme-novo" || res.Tenant.Host != "acme-novo.exemplo.com" || res.OldHost != "acme.exemplo.com" || res.AliasDays != 30 || res.Warning == "" {
		t.Fatalf("resultado = %+v", res)
	}
	if class, ref := e.t.Hosts.Classify("acme.exemplo.com"); class != ClassTenant || !ref.Alias || ref.Primary != "acme-novo.exemplo.com" {
		t.Errorf("alias = %v %+v", class, ref)
	}
	if class, ref := e.t.Hosts.Classify("acme-novo.exemplo.com"); class != ClassTenant || ref.Alias || ref.ID != tn.ID {
		t.Errorf("principal = %v %+v", class, ref)
	}
	var n int
	_ = e.t.Pool.DB().Read.QueryRowContext(tctx, `SELECT COUNT(1) FROM sessions`).Scan(&n)
	if n != 0 {
		t.Error("as sessões do tenant devem ser encerradas")
	}
	// o slug antigo fica reservado
	if _, _, err := e.t.Create(ctx, "a", CreateInput{Name: "Outra", Slug: "acme", AdminEmails: []string{"x@y.com"}}); !errors.Is(err, ErrSlugTaken) {
		t.Errorf("slug antigo reservado: %v", err)
	}
	// depois do prazo o alias vence e o slug é liberado
	e.now = e.now.Add(31 * 24 * time.Hour)
	e.t.Hosts.now = func() time.Time { return e.now }
	if class, _ := e.t.Hosts.Classify("acme.exemplo.com"); class != ClassUnknown {
		t.Errorf("alias vencido = %v", class)
	}
	if _, err := e.t.Slugs.Check(ctx, "acme", ""); err != nil {
		t.Errorf("slug liberado: %v", err)
	}
	// renomear para o mesmo slug ou ocupado é recusado
	if _, err := e.t.Rename(ctx, "a", tn.ID, "acme-novo"); err == nil {
		t.Error("mesmo slug")
	}
	other, _ := e.create(t, "beta", "x@beta.com")
	if _, err := e.t.Rename(ctx, "a", tn.ID, "beta"); !errors.Is(err, ErrSlugTaken) {
		t.Errorf("slug de outro tenant: %v", err)
	}
	_ = other
}

func TestRemovalFlow(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, _ := e.create(t, "acme", "dono@acme.com")
	tctx := orgctx.With(ctx, tn.ID)
	// uma conexão que continua existindo no destino depois da remoção
	d := e.t.Pool.DB()
	_, _ = d.Write.ExecContext(tctx, `INSERT INTO connections (id, org_id, kind, provider, name) VALUES ('c1', ?, 'repo', 'gitea', 'Gitea da empresa')`, tn.ID)

	sum, err := e.t.RemovalSummary(ctx, tn.ID)
	if err != nil || len(sum.Connections) != 1 || sum.Connections[0] != "Gitea da empresa (gitea)" {
		t.Fatalf("resumo = %+v %v", sum, err)
	}

	if err := e.t.Remove(ctx, "ana@x.com", tn.ID, "errado", "encerrou o contrato"); !errors.Is(err, ErrConfirmMismatch) {
		t.Fatalf("confirmação errada: %v", err)
	}
	if err := e.t.Remove(ctx, "ana@x.com", tn.ID, "ACME", "encerrou o contrato"); err != nil {
		t.Fatal(err)
	}
	got, _ := e.t.Get(ctx, tn.ID)
	if got.State != StateRemoving || got.RemovalDueAt == "" {
		t.Fatalf("estado = %+v", got)
	}
	// dentro do prazo, cancelar volta a suspenso e nada some
	if err := e.t.CancelRemoval(ctx, "ana@x.com", tn.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ = e.t.Get(ctx, tn.ID); got.State != StateSuspended || got.RemovalDueAt != "" {
		t.Fatalf("cancelado = %+v", got)
	}
	if err := e.t.CancelRemoval(ctx, "a", tn.ID); !errors.Is(err, ErrStateInvalid) {
		t.Errorf("cancelar sem remoção: %v", err)
	}

	// vencido o prazo, a tarefa apaga os dados e preserva a linha
	if err := e.t.Remove(ctx, "ana@x.com", tn.ID, "acme", "de novo"); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.t.PurgeDue(ctx); n != 0 {
		t.Fatalf("antes do prazo removeu %d", n)
	}
	e.now = e.now.Add(31 * 24 * time.Hour)
	if n, err := e.t.PurgeDue(ctx); n != 1 || err != nil {
		t.Fatalf("PurgeDue = %d %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "tenants", tn.ID)); !os.IsNotExist(err) {
		t.Errorf("a pasta do tenant deveria ter sumido: %v", err)
	}
	got, _ = e.t.Get(ctx, tn.ID)
	if got.State != StateRemoved || len(e.removed) != 1 {
		t.Errorf("removido = %+v hooks=%v", got, e.removed)
	}
	if class, _ := e.t.Hosts.Classify("acme.exemplo.com"); class != ClassUnknown {
		t.Errorf("host de tenant removido = %v", class)
	}
	if list, _ := e.t.List(ctx, "", ""); len(list) != 0 {
		t.Errorf("removidos não aparecem na lista: %v", list)
	}
}

func TestSetAdminsReplacesTheList(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, _ := e.create(t, "acme", "a@acme.com", "b@acme.com")
	if err := e.t.SetAdmins(ctx, "ana@x.com", tn.ID, nil); !errors.Is(err, ErrAdminRequired) {
		t.Errorf("lista vazia: %v", err)
	}
	if err := e.t.SetAdmins(ctx, "ana@x.com", tn.ID, []string{"B@acme.com", "c@acme.com"}); err != nil {
		t.Fatal(err)
	}
	admins, _ := e.t.Admins(ctx, tn.ID)
	if strings.Join(sorted(admins), ",") != "b@acme.com,c@acme.com" {
		t.Errorf("admins = %v", admins)
	}
	rows, _ := e.t.Audit.List(ctx, AuditQuery{TenantID: tn.ID, Action: "tenant.admins"})
	if len(rows) != 1 {
		t.Errorf("auditoria = %v", rows)
	}
}

func sorted(in []string) []string {
	out := append([]string(nil), in...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestUpdateRenamesTheTenantInThePlatformAndInItsOwnDatabase(t *testing.T) {
	e := newTenantEnv(t)
	ctx := context.Background()
	tn, _ := e.create(t, "acme", "dono@acme.com")
	if _, err := e.t.Update(ctx, "ana@x.com", tn.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	name, company := "Acme Indústria", &Company{LegalName: "Acme SA", Contact: "contato@acme.com"}
	got, err := e.t.Update(ctx, "ana@x.com", tn.ID, &name, company)
	if err != nil || got.Name != name || got.Company.LegalName != "Acme SA" {
		t.Fatalf("Update = %+v %v", got, err)
	}
	var inPlatform, inOrg string
	_ = e.t.Plat.Read.QueryRow(`SELECT name FROM tenants WHERE id = ?`, tn.ID).Scan(&inPlatform)
	_ = e.t.Pool.DB().Read.QueryRowContext(orgctx.With(ctx, tn.ID), `SELECT name FROM orgs WHERE id = ?`, tn.ID).Scan(&inOrg)
	if inPlatform != name || inOrg != name {
		t.Errorf("platform = %q, organização = %q; os dois devem ter o nome novo", inPlatform, inOrg)
	}
	blank := "   "
	if _, err := e.t.Update(ctx, "ana@x.com", tn.ID, &blank, nil); err == nil {
		t.Error("nome em branco deve ser recusado")
	}
}
