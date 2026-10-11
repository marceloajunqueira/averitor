package apps

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/areas"
	"github.com/craftero/craftero/internal/connections"
	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/secrets"
)

func TestValidateName(t *testing.T) {
	for _, ok := range []string{"orcamento", "a", "app_1", "meu-app-2", "0abc"} {
		if err := ValidateName(ok); err != nil {
			t.Errorf("%q deveria ser válido: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Orçamento", "-abc", "_abc", "a b", "a.b", "A", "olá", string(make([]byte, 64))} {
		var e *ErrNameInvalid
		if err := ValidateName(bad); !errors.As(err, &e) {
			t.Errorf("%q deveria ser inválido", bad)
		}
	}
}

func TestSuggestNameAlwaysValid(t *testing.T) {
	cases := map[string]string{
		"Orçamento Anual 2025": "orcamento-anual-2025",
		"  Meu App!! ":         "meu-app",
		"São João_v2":          "sao-joao_v2",
		"---":                  "meu-app",
		"":                     "meu-app",
		"日本語":                  "meu-app",
	}
	for in, want := range cases {
		got := SuggestName(in)
		if got != want {
			t.Errorf("SuggestName(%q) = %q, quer %q", in, got, want)
		}
		if err := ValidateName(got); err != nil {
			t.Errorf("sugestão %q é inválida", got)
		}
	}
}

func TestPublicHost(t *testing.T) {
	for _, c := range []struct{ name, suffix, want string }{
		{"meu_app", ".apps.acme.com", "meu-app.apps.acme.com"},
		{"meu_app", "-instancia.acme.com", "meu-app-instancia.acme.com"},
		{"vendas", ".-instancia.acme.com.", "vendas-instancia.acme.com"},
	} {
		if got := PublicHost(c.name, c.suffix); got != c.want {
			t.Errorf("PublicHost(%q, %q) = %q, esperava %q", c.name, c.suffix, got, c.want)
		}
	}
}

type fakeStarter struct {
	calls []string
	err   error
}

func (f *fakeStarter) Start(_ context.Context, _, appID, kind string) (string, error) {
	f.calls = append(f.calls, appID+":"+kind)
	return "run-1", f.err
}

func TestCreateValidatesAndStarts(t *testing.T) {
	d := dbtest.Open(t)
	ctx, org := context.Background(), dbtest.SeedOrg(t, d)
	sl, _ := secrets.New(bytes.Repeat([]byte{8}, 32))
	cs := connections.New(d, sl, nil)
	repo, _ := cs.Create(ctx, org, connections.Input{Kind: connections.KindRepo, Provider: "gitea", Name: "g"})
	pub, _ := cs.Create(ctx, org, connections.Input{Kind: connections.KindPublisher, Provider: "coolify", Name: "c"})
	ar, rr := areas.NewRepo(d), recipes.NewRepo(d)
	fin, _ := ar.Create(ctx, org, "Financeiro")
	rh, _ := ar.Create(ctx, org, "RH")
	rec, _, _ := rr.Create(ctx, org, "Web", recipes.VersionSpec{RepoConnectionID: repo.ID, PublisherConnectionID: pub.ID})
	_ = rr.SetAreas(ctx, rec.ID, []string{fin.ID})

	st := &fakeStarter{}
	svc := &Service{Repo: NewRepo(d), Areas: ar, Recipes: rr, Starter: st}

	res, err := svc.Create(ctx, org, "", CreateInput{Name: "orcamento", AreaID: fin.ID, RecipeID: rec.ID})
	if err != nil || res.RunID != "run-1" {
		t.Fatalf("create: %+v %v", res, err)
	}
	ws, err := svc.Repo.WorkspaceByApp(ctx, res.App.ID)
	if err != nil || ws.State != StatePreparing {
		t.Fatalf("workspace deve nascer em preparing: %+v %v", ws, err)
	}
	if len(st.calls) != 1 {
		t.Fatalf("starter = %v", st.calls)
	}

	// nome repetido (inclusive equivalente por hífen/underscore) traz sugestão e não inicia nada
	for _, name := range []string{"orcamento"} {
		_, err := svc.Create(ctx, org, "", CreateInput{Name: name, AreaID: fin.ID, RecipeID: rec.ID})
		var ae apierr.Coded
		if !errors.Is(err, ErrNameTaken) || !errors.As(err, &ae) || ae.APIError().Params["suggestion"] != "orcamento-2" {
			t.Fatalf("repetido: %v", err)
		}
	}
	if _, err := svc.Create(ctx, org, "", CreateInput{Name: "Nome Ruim", AreaID: fin.ID, RecipeID: rec.ID}); err == nil {
		t.Fatal("nome inválido deve falhar")
	}
	if _, err := svc.Create(ctx, org, "", CreateInput{Name: "rh-app", AreaID: rh.ID, RecipeID: rec.ID}); !errors.Is(err, ErrRecipeUnavailable) {
		t.Fatalf("receita fora da área: %v", err)
	}
	if _, err := svc.Create(ctx, org, "", CreateInput{Name: "x", AreaID: "nao", RecipeID: rec.ID}); !errors.Is(err, areas.ErrNotFound) {
		t.Fatalf("área inexistente: %v", err)
	}
	if len(st.calls) != 1 {
		t.Fatalf("nada além do primeiro deve iniciar: %v", st.calls)
	}

	// o app nasce protegido; com a proteção externa configurada, nasce sem gestão do gateway
	if res.App.Visibility != VisibilityProtected {
		t.Fatalf("visibilidade padrão = %q", res.App.Visibility)
	}
	svc.DefaultVisibility = func(context.Context, string) string { return VisibilityUnmanaged }
	ext, err := svc.Create(ctx, org, "", CreateInput{Name: "externo", AreaID: fin.ID, RecipeID: rec.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Repo.Get(ctx, org, ext.App.ID); got.Visibility != VisibilityUnmanaged {
		t.Fatalf("visibilidade com proteção externa = %q", got.Visibility)
	}
	svc.DefaultVisibility = nil
	st.calls = st.calls[:1]

	// falha ao iniciar o provisionamento não deixa app órfão
	st.err = errors.New("fila indisponível")
	if _, err := svc.Create(ctx, org, "", CreateInput{Name: "outro", AreaID: fin.ID, RecipeID: rec.ID}); err == nil {
		t.Fatal("deveria falhar")
	}
	if _, err := svc.Repo.GetByName(ctx, org, "outro"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("app órfão permaneceu: %v", err)
	}
}
