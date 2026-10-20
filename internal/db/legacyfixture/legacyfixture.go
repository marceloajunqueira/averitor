// Package legacyfixture monta, em disco, uma instalação no formato anterior à spec 004: um único averitor.db com uma
// organização e dados de verdade (pessoas, áreas, receitas, apps, uma chave de IA e uma conexão cifradas com a chave mestra
// pura). Serve aos testes da migração para a plataforma multi-tenant e da importação de instalações existentes.
package legacyfixture

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/areas"
	"github.com/averitor/averitor/internal/connections"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/users"
)

// Secret é o texto claro da chave de IA semeada, para os testes conferirem que ele ainda abre depois da migração.
const Secret = "sk-legacy-segredo"

// Install descreve o que Build criou.
type Install struct {
	Dir       string // DATA_DIR da instalação
	DBPath    string // averitor.db
	MasterKey []byte // chave mestra usada para cifrar os segredos
	OrgID     string
	AdminID   string
	AIKeyID   string
	ConnID    string
	AreaIDs   []string
	AppIDs    []string
	Users     int
}

// acceptAll aceita qualquer chave, para o fixture não depender de rede.
type acceptAll struct{}

func (acceptAll) Validate(context.Context, aikeys.AI, string) error { return nil }

// Build cria o averitor.db em dir (que deve existir) com 6 pessoas, 2 áreas, 1 receita e 3 apps com ambiente em pausa.
func Build(t testing.TB, dir string, masterKey []byte) Install {
	t.Helper()
	ctx := context.Background()
	inst := Install{Dir: dir, DBPath: filepath.Join(dir, "averitor.db"), MasterKey: masterKey}
	d, err := db.Open(ctx, inst.DBPath)
	if err != nil {
		t.Fatalf("abrir banco legado: %v", err)
	}
	defer d.Close()
	org, err := orgctx.EnsureDefault(ctx, d, "Averitor")
	if err != nil {
		t.Fatal(err)
	}
	inst.OrgID = org.OrgID
	sealer, err := secrets.New(masterKey)
	if err != nil {
		t.Fatal(err)
	}
	conns := connections.New(d, sealer, nil)
	repo, err := conns.Create(ctx, inst.OrgID, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "gitea", Credentials: "token-gitea-legado"})
	if err != nil {
		t.Fatalf("conexão de repositório: %v", err)
	}
	inst.ConnID = repo.ID
	pub, err := conns.Create(ctx, inst.OrgID, connections.Input{Kind: connections.KindPublisher, Provider: "coolify", Name: "coolify", Credentials: "token-coolify-legado"})
	if err != nil {
		t.Fatalf("conexão de publicação: %v", err)
	}
	key, err := aikeys.New(d, sealer, acceptAll{}).Create(ctx, inst.OrgID, aikeys.Input{
		Name: "modelo", AI: aikeys.AI{BaseURL: "https://api.exemplo.com/v1", Model: "m1"}, APIKey: Secret})
	if err != nil {
		t.Fatalf("chave de IA: %v", err)
	}
	inst.AIKeyID = key.ID

	us, ar, rr, ap := users.New(d), areas.NewRepo(d), recipes.NewRepo(d), apps.NewRepo(d)
	admin, err := us.Create(ctx, inst.OrgID, "admin@acme.com", "Admin", users.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	inst.AdminID = admin.ID
	for i := 0; i < 2; i++ {
		a, err := ar.Create(ctx, inst.OrgID, fmt.Sprintf("Área %d", i))
		if err != nil {
			t.Fatal(err)
		}
		inst.AreaIDs = append(inst.AreaIDs, a.ID)
	}
	for i := 0; i < 5; i++ {
		u, err := us.Create(ctx, inst.OrgID, fmt.Sprintf("pessoa%d@acme.com", i), fmt.Sprintf("Pessoa %d", i), users.RoleUser)
		if err != nil {
			t.Fatal(err)
		}
		if err := ar.AddMember(ctx, inst.AreaIDs[i%2], u.ID); err != nil {
			t.Fatal(err)
		}
	}
	inst.Users = 6
	rec, ver, err := rr.Create(ctx, inst.OrgID, "Padrão", recipes.VersionSpec{RepoConnectionID: repo.ID, PublisherConnectionID: pub.ID, AgentsMD: "regra\n"})
	if err != nil {
		t.Fatal(err)
	}
	if err := rr.SetAreas(ctx, rec.ID, inst.AreaIDs); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		app := &apps.App{OrgID: inst.OrgID, AreaID: inst.AreaIDs[i%2], RecipeID: rec.ID, RecipeVersionID: ver.ID, Name: fmt.Sprintf("app%d", i),
			RepoRef: `{"owner":"acme","repo":"x","sshUrl":"ssh://git@gitea/x.git"}`, PublisherRef: `{"appUuid":"u"}`, AIKeyID: key.ID}
		if err := ap.Create(ctx, app); err != nil {
			t.Fatal(err)
		}
		if err := ap.CreateWorkspace(ctx, &apps.Workspace{OrgID: inst.OrgID, AppID: app.ID, DataPath: "/data/workspaces/" + app.ID, State: apps.StateStopped}); err != nil {
			t.Fatal(err)
		}
		inst.AppIDs = append(inst.AppIDs, app.ID)
	}
	return inst
}
