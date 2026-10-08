package apps

import (
	"context"
	"errors"
	"testing"

	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/db"
	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/users"
)

type fixture struct {
	repo           *Repo
	org, area, rec string
	version        string
	areas          *areas.Repo
	users          *users.Store
	d              *db.DB
}

func setup(t *testing.T) *fixture {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	conn := db.NewID()
	if _, err := d.Write.Exec(`INSERT INTO connections (id, org_id, kind, provider, name) VALUES (?, ?, 'repo', 'gitea', 'g')`, conn, org); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ar := areas.NewRepo(d)
	area, _ := ar.Create(ctx, org, "Financeiro")
	rec, ver, err := recipes.NewRepo(d).Create(ctx, org, "R", recipes.VersionSpec{RepoConnectionID: conn, PublisherConnectionID: conn})
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{repo: NewRepo(d), org: org, area: area.ID, rec: rec.ID, version: ver.ID, areas: ar, users: users.New(d), d: d}
}

func (f *fixture) newApp(t *testing.T, name string) *App {
	t.Helper()
	a := &App{OrgID: f.org, AreaID: f.area, RecipeID: f.rec, RecipeVersionID: f.version, Name: name}
	if err := f.repo.Create(context.Background(), a); err != nil {
		t.Fatalf("criar app %q: %v", name, err)
	}
	return a
}

func TestCreateGetAndNameUniqueness(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a := f.newApp(t, "meu-app")
	got, err := f.repo.Get(ctx, f.org, a.ID)
	if err != nil || got.Name != "meu-app" || got.RepoRef != "{}" || got.TerminalEnabled {
		t.Fatalf("Get: %v %+v", err, got)
	}
	dup := &App{OrgID: f.org, AreaID: f.area, RecipeID: f.rec, RecipeVersionID: f.version, Name: "meu-app"}
	if err := f.repo.Create(ctx, dup); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("esperava ErrNameTaken: %v", err)
	}
	bad := &App{OrgID: f.org, AreaID: f.area, RecipeID: f.rec, RecipeVersionID: f.version, Name: "Nome Inválido"}
	if err := f.repo.Create(ctx, bad); err == nil {
		t.Fatal("nome inválido deve falhar no banco")
	}
	byName, err := f.repo.GetByName(ctx, f.org, "meu-app")
	if err != nil || byName.ID != a.ID {
		t.Fatalf("GetByName: %v", err)
	}
	if _, err := f.repo.Get(ctx, f.org, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get inexistente: %v", err)
	}
}

func TestListForUserFollowsAreaMembership(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	other, _ := f.areas.Create(ctx, f.org, "Marketing")
	f.newApp(t, "app-fin")
	o := &App{OrgID: f.org, AreaID: other.ID, RecipeID: f.rec, RecipeVersionID: f.version, Name: "app-mkt"}
	if err := f.repo.Create(ctx, o); err != nil {
		t.Fatal(err)
	}
	u, _ := f.users.Create(ctx, f.org, "u@x.com", "", users.RoleUser)
	if list, _ := f.repo.ListForUser(ctx, f.org, u.ID); len(list) != 0 {
		t.Fatalf("usuário sem áreas não vê apps: %v", list)
	}
	_ = f.areas.AddMember(ctx, f.area, u.ID)
	list, _ := f.repo.ListForUser(ctx, f.org, u.ID)
	if len(list) != 1 || list[0].Name != "app-fin" {
		t.Fatalf("ListForUser = %v", list)
	}
	if n, _ := f.areas.CountApps(ctx, f.area); n != 1 {
		t.Fatalf("CountApps = %d", n)
	}
}

func TestUpdatesAndMove(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a := f.newApp(t, "x1")
	_ = f.repo.SetRefs(ctx, a.ID, `{"repo":"r"}`, `{"app":"u"}`, "x1.apps.acme.com")
	_ = f.repo.SetPublication(ctx, a.ID, "success")
	_ = f.repo.SetTerminalEnabled(ctx, a.ID, true)
	dest, _ := f.areas.Create(ctx, f.org, "RH")
	_ = f.repo.Move(ctx, a.ID, dest.ID, "")
	got, _ := f.repo.Get(ctx, f.org, a.ID)
	if got.PublicURL != "x1.apps.acme.com" || got.LastPublicationStatus != "success" || got.LastPublicationAt == "" ||
		!got.TerminalEnabled || got.AreaID != dest.ID {
		t.Fatalf("atualizações não aplicadas: %+v", got)
	}
}

func TestWorkspaceLifecycleFields(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a := f.newApp(t, "ws1")
	w := &Workspace{OrgID: f.org, AppID: a.ID, DataPath: "/data/workspaces/" + a.ID}
	if err := f.repo.CreateWorkspace(ctx, w); err != nil {
		t.Fatal(err)
	}
	if w.State != StatePreparing {
		t.Fatalf("estado inicial = %q", w.State)
	}
	if err := f.repo.CreateWorkspace(ctx, &Workspace{OrgID: f.org, AppID: a.ID, DataPath: "/x"}); err == nil {
		t.Fatal("cada app tem um único workspace")
	}
	_ = f.repo.SetWorkspaceRuntime(ctx, w.ID, StateStopped, "", "")
	if n, _ := f.repo.CountRunning(ctx, f.org); n != 0 {
		t.Fatalf("CountRunning = %d", n)
	}
	_ = f.repo.SetWorkspaceRuntime(ctx, w.ID, StateRunning, "cont-1", "craftero-net-"+a.ID)
	_ = f.repo.SetTTLStart(ctx, w.ID, db.Now())
	_ = f.repo.TouchActivity(ctx, w.ID)
	got, _ := f.repo.WorkspaceByApp(ctx, a.ID)
	if got.State != StateRunning || got.ContainerID != "cont-1" || got.NetworkName == "" || got.TTLStartedAt == "" || got.LastActivityAt == "" {
		t.Fatalf("workspace = %+v", got)
	}
	if n, _ := f.repo.CountRunning(ctx, f.org); n != 1 {
		t.Fatalf("CountRunning = %d", n)
	}
	_ = f.repo.SetWorkspaceRuntime(ctx, w.ID, StateStopped, "", "")
	_ = f.repo.SetTTLStart(ctx, w.ID, "")
	got, _ = f.repo.WorkspaceByApp(ctx, a.ID)
	if got.ContainerID != "" || got.NetworkName != "" || got.TTLStartedAt != "" {
		t.Fatalf("campos de runtime devem ser limpos: %+v", got)
	}
	if err := f.repo.Delete(ctx, f.org, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.WorkspaceByApp(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("workspace deve ser apagado com o app: %v", err)
	}
}

func TestPublicationManagementFields(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	a := f.newApp(t, "gestao")
	got, _ := f.repo.Get(ctx, f.org, a.ID)
	if got.Visibility != VisibilityProtected || got.PublicationMgmtEnabled || got.PinnedCommit != "" {
		t.Fatalf("padrões de app novo: %+v", got)
	}
	if err := f.repo.SetPublicationMgmtEnabled(ctx, a.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := f.repo.SetVisibility(ctx, a.ID, VisibilityPublic); err != nil {
		t.Fatal(err)
	}
	if err := f.repo.SetPinnedCommit(ctx, a.ID, "abc123"); err != nil {
		t.Fatal(err)
	}
	got, _ = f.repo.Get(ctx, f.org, a.ID)
	if !got.PublicationMgmtEnabled || got.Visibility != VisibilityPublic || got.PinnedCommit != "abc123" {
		t.Fatalf("depois de alterar: %+v", got)
	}
	if err := f.repo.SetVisibility(ctx, a.ID, "aberto"); err == nil {
		t.Fatal("visibilidade fora da lista deve falhar no banco")
	}
}
