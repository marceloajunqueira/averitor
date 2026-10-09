package recipes

import (
	"context"
	"errors"
	"testing"

	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/db"
	"github.com/craftero/craftero/internal/db/dbtest"
)

func seedConn(t *testing.T, d *db.DB, org string) string {
	t.Helper()
	id := db.NewID()
	if _, err := d.Write.Exec(`INSERT INTO connections (id, org_id, kind, provider, name) VALUES (?, ?, 'repo', 'gitea', ?)`, id, org, "c-"+id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestCreateAndVersioning(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	c := seedConn(t, d, org)
	r := NewRepo(d)
	ctx := context.Background()

	rec, v1, err := r.Create(ctx, org, "Painel interno", VersionSpec{RepoConnectionID: c, PublisherConnectionID: c, AgentsMD: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if v1.Version != 1 || v1.ApprovalPolicy != ApprovalSafe || v1.Image != "" || v1.InitialFiles != "[]" {
		t.Fatalf("padrões inesperados: %+v", v1)
	}
	v2, err := r.AddVersion(ctx, rec.ID, VersionSpec{RepoConnectionID: c, PublisherConnectionID: c, AgentsMD: "v2", ApprovalPolicy: ApprovalFull})
	if err != nil || v2.Version != 2 {
		t.Fatalf("AddVersion: %v %+v", err, v2)
	}
	latest, _ := r.LatestVersion(ctx, rec.ID)
	if latest.ID != v2.ID || latest.AgentsMD != "v2" {
		t.Fatalf("última versão errada: %+v", latest)
	}
	old, _ := r.GetVersion(ctx, v1.ID)
	if old.AgentsMD != "v1" {
		t.Fatal("a versão 1 não pode mudar ao criar a versão 2")
	}
	if _, err := r.AddVersion(ctx, "nao-existe", VersionSpec{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AddVersion em receita inexistente: %v", err)
	}
}

func TestNameUniqueAndInvalid(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	c := seedConn(t, d, org)
	r := NewRepo(d)
	ctx := context.Background()
	spec := VersionSpec{RepoConnectionID: c, PublisherConnectionID: c}
	if _, _, err := r.Create(ctx, org, "A", spec); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Create(ctx, org, "A", spec); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("esperava ErrNameTaken: %v", err)
	}
	if _, _, err := r.Create(ctx, org, "  ", spec); err == nil {
		t.Fatal("nome vazio deve falhar")
	}
}

func TestAvailabilityByArea(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	c := seedConn(t, d, org)
	r := NewRepo(d)
	ar := areas.NewRepo(d)
	ctx := context.Background()
	fin, _ := ar.Create(ctx, org, "Financeiro")
	mkt, _ := ar.Create(ctx, org, "Marketing")
	spec := VersionSpec{RepoConnectionID: c, PublisherConnectionID: c}
	a, _, _ := r.Create(ctx, org, "A", spec)
	b, _, _ := r.Create(ctx, org, "B", spec)

	_ = r.SetAreas(ctx, a.ID, []string{fin.ID})
	_ = r.SetAreas(ctx, b.ID, []string{fin.ID, mkt.ID})

	forFin, _ := r.ForArea(ctx, org, fin.ID)
	forMkt, _ := r.ForArea(ctx, org, mkt.ID)
	if len(forFin) != 2 || len(forMkt) != 1 || forMkt[0].Name != "B" {
		t.Fatalf("disponibilidade errada: fin=%v mkt=%v", forFin, forMkt)
	}
	_ = r.SetAreas(ctx, b.ID, []string{mkt.ID}) // substitui
	forFin, _ = r.ForArea(ctx, org, fin.ID)
	if len(forFin) != 1 || forFin[0].Name != "A" {
		t.Fatalf("SetAreas deve substituir: %v", forFin)
	}
}

func TestAppIDsUsingAndDelete(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	c := seedConn(t, d, org)
	r := NewRepo(d)
	ar := areas.NewRepo(d)
	ctx := context.Background()
	area, _ := ar.Create(ctx, org, "Financeiro")
	rec, v, _ := r.Create(ctx, org, "A", VersionSpec{RepoConnectionID: c, PublisherConnectionID: c})
	if _, err := d.Write.Exec(`INSERT INTO apps (id, org_id, area_id, recipe_id, recipe_version_id, name, created_at) VALUES ('app1', ?, ?, ?, ?, 'meu-app', ?)`,
		org, area.ID, rec.ID, v.ID, db.Now()); err != nil {
		t.Fatal(err)
	}
	ids, _ := r.AppIDsUsing(ctx, rec.ID)
	if len(ids) != 1 || ids[0] != "app1" {
		t.Fatalf("AppIDsUsing = %v", ids)
	}
	if err := r.Delete(ctx, org, "nao-existe"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete inexistente: %v", err)
	}
}

func TestImageOrFollowsTheInstallationDefaultUnlessTheRecipeSetsOne(t *testing.T) {
	custom := &Version{Image: "meu/imagem:1"}
	empty := &Version{}
	if custom.ImageOr("ghcr.io/x/ws:latest") != "meu/imagem:1" {
		t.Fatal("a imagem da Receita vale")
	}
	if empty.ImageOr("ghcr.io/x/ws:latest") != "ghcr.io/x/ws:latest" {
		t.Fatal("sem imagem própria vale a padrão da instalação")
	}
	if empty.ImageOr("") != FallbackImage {
		t.Fatal("sem nenhuma, vale o padrão embutido")
	}
}

func TestPreviewPortIsStoredPerVersionAndDefaultsToZero(t *testing.T) {
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	c := seedConn(t, d, org)
	r := NewRepo(d)
	ctx := context.Background()
	rec, v1, err := r.Create(ctx, org, "Painel", VersionSpec{RepoConnectionID: c, PublisherConnectionID: c})
	if err != nil || v1.PreviewPort != 0 || v1.StartCommand != "" {
		t.Fatalf("padrão: %+v %v", v1, err)
	}
	v2, err := r.AddVersion(ctx, rec.ID, VersionSpec{RepoConnectionID: c, PublisherConnectionID: c,
		StartCommand: "streamlit run app.py --server.port={{preview.port}}", PreviewPort: 8501})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := r.GetVersion(ctx, v2.ID)
	if got.PreviewPort != 8501 || got.StartCommand == "" {
		t.Fatalf("a versão 2 perdeu a prévia: %+v", got)
	}
	if old, _ := r.GetVersion(ctx, v1.ID); old.PreviewPort != 0 {
		t.Fatal("a versão 1 não pode mudar")
	}
	if latest, _ := r.LatestVersion(ctx, rec.ID); latest.PreviewPort != 8501 {
		t.Fatalf("última versão: %+v", latest)
	}
}
