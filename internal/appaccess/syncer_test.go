package appaccess_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/appaccess"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/users"
)

type fakeAccess struct {
	ensures, removes int
	last             providers.AccessSpec
	fail             error
	nextID           int
}

func (f *fakeAccess) Test(context.Context) error { return nil }

func (f *fakeAccess) Ensure(_ context.Context, spec providers.AccessSpec, cur providers.RemoteAccess) (providers.RemoteAccess, error) {
	f.ensures++
	if f.fail != nil {
		return cur, f.fail
	}
	f.last = spec
	if cur.AppID == "" {
		f.nextID++
		cur = providers.RemoteAccess{AppID: "app-" + string(rune('0'+f.nextID)), PolicyID: "pol-" + string(rune('0'+f.nextID))}
	}
	return cur, nil
}

func (f *fakeAccess) Remove(context.Context, providers.RemoteAccess) error {
	f.removes++
	return nil
}

type env struct {
	d     *db.DB
	org   string
	app   *apps.App
	area  string
	admin *users.User
	maria *users.User
	svc   *appaccess.Service
	sync  *appaccess.Syncer
	prov  *fakeAccess
	apps  *apps.Repo
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	seed := dbtest.SeedApp(t, d, org, "orcamento")
	us := users.New(d)
	admin, err := us.Create(ctx, org, "admin@acme.com", "Admin", users.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	maria, err := us.Create(ctx, org, "maria@acme.com", "Maria", users.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	ar, ap := areas.NewRepo(d), apps.NewRepo(d)
	if err := ar.AddMember(ctx, seed.Area, maria.ID); err != nil {
		t.Fatal(err)
	}
	if err := ap.SetRefs(ctx, seed.App, `{}`, `{}`, "https://orcamento.apps.acme.com"); err != nil {
		t.Fatal(err)
	}
	app, _ := ap.Get(ctx, org, seed.App)
	if err := ap.SetVisibility(ctx, app.ID, apps.VisibilityProtected); err != nil {
		t.Fatal(err)
	}
	app, _ = ap.Get(ctx, org, seed.App)
	svc := &appaccess.Service{Repo: appaccess.NewRepo(d), DB: d, Apps: ap, Areas: ar, Users: us, Audit: audit.New(d)}
	e := &env{d: d, org: org, app: app, area: seed.Area, admin: admin, maria: maria, svc: svc, prov: &fakeAccess{}, apps: ap}
	e.sync = &appaccess.Syncer{DB: d, Svc: svc, Provider: func(context.Context, string) (providers.AccessProvider, string, error) {
		return e.prov, "cloudflare", nil
	}}
	return e
}

func TestSyncSendsTheAreaMembersAndOnlyWhenSomethingChanged(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.sync.SyncApp(ctx, e.org, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.prov.last.Emails, ","); got != "admin@acme.com,maria@acme.com" || e.prov.last.Host != "orcamento.apps.acme.com" || e.prov.last.Public {
		t.Fatalf("spec = %+v", e.prov.last)
	}
	// nada mudou: não chama o provedor de novo
	if err := e.sync.SyncAll(ctx, e.org); err != nil || e.prov.ensures != 1 {
		t.Fatalf("ensures = %d err = %v", e.prov.ensures, err)
	}
	st, _ := e.sync.Status(ctx, e.app.ID)
	if st == nil || st.State != "synced" {
		t.Fatalf("estado = %+v", st)
	}
	// um membro novo na área muda o que o provedor deve ter (a tarefa do agendador percebe)
	joao, _ := users.New(e.d).Create(ctx, e.org, "joao@acme.com", "João", users.RoleUser)
	if err := areas.NewRepo(e.d).AddMember(ctx, e.area, joao.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.sync.SyncAll(ctx, e.org); err != nil || e.prov.ensures != 2 || !strings.Contains(strings.Join(e.prov.last.Emails, ","), "joao@acme.com") {
		t.Fatalf("ensures = %d spec = %+v err = %v", e.prov.ensures, e.prov.last, err)
	}
}

// Um app já sincronizado por uma versão que dava à política o nome "Averitor" para todos é sincronizado de novo uma vez, para a
// política ser renomeada pelo nome do app.
func TestSyncResendsAnAppWhoseStoredHashComesFromAnOlderVersion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.sync.SyncApp(ctx, e.org, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.d.Write.ExecContext(ctx, `UPDATE app_access_sync SET hash = 'hash-da-versao-antiga' WHERE app_id = ?`, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.sync.SyncAll(ctx, e.org); err != nil || e.prov.ensures != 2 {
		t.Fatalf("ensures = %d err = %v", e.prov.ensures, err)
	}
	if e.prov.last.Name != "Averitor: orcamento" {
		t.Fatalf("nome enviado = %q", e.prov.last.Name)
	}
	if err := e.sync.SyncAll(ctx, e.org); err != nil || e.prov.ensures != 2 {
		t.Fatalf("depois de ressincronizar não repete: ensures = %d err = %v", e.prov.ensures, err)
	}
}

func TestSyncPublicEmailsModeAndFailureRetry(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetPolicy(ctx, e.org, e.admin, e.app, appaccess.PolicyInput{Mode: appaccess.ModeEmails, AreaIDs: []string{e.area}, Emails: []string{"Ana@acme.com"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.sync.SyncApp(ctx, e.org, e.app.ID); err != nil || strings.Join(e.prov.last.Emails, ",") != "admin@acme.com,ana@acme.com" {
		t.Fatalf("e-mails específicos = %+v %v", e.prov.last, err)
	}
	app, _ := e.apps.Get(ctx, e.org, e.app.ID)
	if err := e.svc.SetPolicy(ctx, e.org, e.admin, app, appaccess.PolicyInput{Mode: appaccess.ModePublic, AreaIDs: []string{e.area}, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	e.prov.fail = errors.New("cloudflare fora do ar")
	if err := e.sync.SyncApp(ctx, e.org, e.app.ID); err == nil {
		t.Fatal("a falha do provedor deve ser devolvida")
	}
	if st, _ := e.sync.Status(ctx, e.app.ID); st == nil || st.State != "error" || !strings.Contains(st.Error, "fora do ar") {
		t.Fatalf("estado depois da falha = %+v", st)
	}
	e.prov.fail = nil
	if err := e.sync.SyncAll(ctx, e.org); err != nil || !e.prov.last.Public || len(e.prov.last.Emails) != 0 {
		t.Fatalf("depois da falha, a tarefa tenta de novo: %+v %v", e.prov.last, err)
	}
	if st, _ := e.sync.Status(ctx, e.app.ID); st == nil || st.State != "synced" {
		t.Fatalf("estado = %+v", st)
	}
}

func TestSyncRemovesTheProtectionWhenTheAppGoesAwayOrChangesHost(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.sync.SyncApp(ctx, e.org, e.app.ID); err != nil {
		t.Fatal(err)
	}
	// o endereço mudou: a aplicação antiga sai e uma nova é criada
	if err := e.apps.SetRefs(ctx, e.app.ID, `{}`, `{}`, "https://novo.apps.acme.com"); err != nil {
		t.Fatal(err)
	}
	if err := e.sync.SyncApp(ctx, e.org, e.app.ID); err != nil || e.prov.removes != 1 || e.prov.last.Host != "novo.apps.acme.com" {
		t.Fatalf("removes = %d spec = %+v err = %v", e.prov.removes, e.prov.last, err)
	}
	// excluir o app tira a proteção e esquece o registro
	if err := e.sync.Remove(ctx, e.org, e.app.ID); err != nil || e.prov.removes != 2 {
		t.Fatalf("removes = %d err = %v", e.prov.removes, err)
	}
	if st, _ := e.sync.Status(ctx, e.app.ID); st != nil {
		t.Fatalf("estado depois de remover = %+v", st)
	}
	// sem provedor de acesso, nada é feito
	e.sync.Provider = func(context.Context, string) (providers.AccessProvider, string, error) { return nil, "", nil }
	before := e.prov.ensures
	if err := e.sync.SyncAll(ctx, e.org); err != nil || e.prov.ensures != before {
		t.Fatalf("sem provedor: %d %v", e.prov.ensures, err)
	}
}

func TestSetPolicyRulesForManagersAndPublic(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	in := func(mode string, ids ...string) appaccess.PolicyInput {
		return appaccess.PolicyInput{Mode: mode, AreaIDs: ids, Confirm: true}
	}
	if err := e.svc.SetPolicy(ctx, e.org, e.maria, e.app, in(appaccess.ModePublic, e.area)); !errors.Is(err, appaccess.ErrPublicAdminOnly) {
		t.Fatalf("público por quem não é admin = %v", err)
	}
	other, err := areas.NewRepo(e.d).Create(ctx, e.org, "Vendas")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetPolicy(ctx, e.org, e.maria, e.app, in(appaccess.ModeAreas, e.area, other.ID)); !errors.Is(err, appaccess.ErrAreaNotAllowed) {
		t.Fatalf("área alheia = %v", err)
	}
	if err := e.svc.SetPolicy(ctx, e.org, e.maria, e.app, in(appaccess.ModeAreas)); !errors.Is(err, appaccess.ErrNoAreas) {
		t.Fatalf("sem áreas = %v", err)
	}
	if err := e.svc.SetPolicy(ctx, e.org, e.admin, e.app, in(appaccess.ModeAreas, e.area, other.ID)); err != nil {
		t.Fatalf("admin escolhe qualquer área = %v", err)
	}
	// o membro não consegue tirar uma área da qual não faz parte
	app, _ := e.apps.Get(ctx, e.org, e.app.ID)
	if err := e.svc.SetPolicy(ctx, e.org, e.maria, app, in(appaccess.ModeAreas, e.area)); !errors.Is(err, appaccess.ErrAreaNotAllowed) {
		t.Fatalf("tirar área alheia = %v", err)
	}
	// autorização no gateway segue a política
	if ok, _ := e.svc.Authorize(ctx, e.org, app, "maria@acme.com"); !ok {
		t.Fatal("membro de uma das áreas entra")
	}
	if ok, _ := e.svc.Authorize(ctx, e.org, app, "estranho@acme.com"); ok {
		t.Fatal("quem não é de nenhuma área não entra")
	}
}
