package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/recipes"
)

func TestResyncWebhooksPointsEveryAppToTheNewAddressAndKeepsGoingOnFailure(t *testing.T) {
	e := newProvEnv(t)
	for _, name := range []string{"orcamento", "estoque", "vendas"} {
		res, err := e.create(t, name)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.engine.Process(e.ctx, res.RunID); err != nil {
			t.Fatal(err)
		}
	}
	apps, _ := e.appsR.List(e.ctx, e.org)
	if len(apps) != 3 {
		t.Fatalf("apps = %d", len(apps))
	}
	versions := func(ctx context.Context, id string) (*recipes.Version, error) {
		return recipes.NewRepo(e.d).GetVersion(ctx, id)
	}

	// a instalação foi importada: o endereço mudou, e os webhooks antigos ainda apontam para o da origem
	e.deps.PublicURL = "https://filial.exemplo.com"
	res, err := e.deps.ResyncWebhooks(e.ctx, e.org, versions)
	if err != nil {
		t.Fatal(err)
	}
	if res.Done != 3 || len(res.Pending) != 0 {
		t.Fatalf("resultado = %+v", res)
	}
	for _, a := range apps {
		url := "https://filial.exemplo.com/hooks/repo/gitea/" + a.ID
		h, ok := e.repo.hooks[url]
		if !ok || h.Secret != provisioning.HookSecret(e.key, a.ID) {
			t.Errorf("webhook de varredura de %s ausente ou com segredo errado", a.Name)
		}
		if _, ok := e.repo.hooks["https://averitor.acme.com/hooks/repo/gitea/"+a.ID]; !ok {
			t.Errorf("o webhook antigo de %s não deve ser apagado", a.Name)
		}
	}

	// repetir não duplica
	before := e.repo.creates["hook"]
	if _, err := e.deps.ResyncWebhooks(e.ctx, e.org, versions); err != nil {
		t.Fatal(err)
	}
	if e.repo.creates["hook"] != before {
		t.Errorf("repetir criou webhooks: %d -> %d", before, e.repo.creates["hook"])
	}

	// um provedor que falha numa chamada não interrompe os demais apps
	e.repo.fail["EnsureWebhook"] = &providers.Error{Code: providers.CodeUnreachable, Provider: "gitea", Op: "ensure_webhook"}
	e.deps.PublicURL = "https://outra.exemplo.com"
	res, err = e.deps.ResyncWebhooks(e.ctx, e.org, versions)
	if err != nil {
		t.Fatal(err)
	}
	if res.Done != 2 || len(res.Pending) != 1 || !strings.Contains(res.Pending[0], apps[0].Name) {
		t.Fatalf("com uma falha: %+v", res)
	}
}

func TestResyncSkipsAppsWithoutARepositoryAndReportsABrokenRecipe(t *testing.T) {
	e := newProvEnv(t)
	res, _ := e.create(t, "orcamento")
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	ok := func(context.Context, string) (*recipes.Version, error) { return nil, errors.New("receita sumiu") }
	r, err := e.deps.ResyncWebhooks(e.ctx, e.org, ok)
	if err != nil || r.Done != 0 || len(r.Pending) != 1 || !strings.Contains(r.Pending[0], "receita sumiu") {
		t.Fatalf("receita quebrada: %+v %v", r, err)
	}
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE apps SET repo_ref = '{}'`); err != nil {
		t.Fatal(err)
	}
	r, err = e.deps.ResyncWebhooks(e.ctx, e.org, ok)
	if err != nil || r.Done != 0 || len(r.Pending) != 0 {
		t.Fatalf("sem repositório não é falha: %+v %v", r, err)
	}
}
