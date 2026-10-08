package integration

import (
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"testing"
)

// SC-013 / FR-027 / FR-034b/c: o Craftero governa a criação, mas não fica no caminho da publicação nem do acesso
// ao app publicado. Aqui se verifica o desenho (o que o Craftero configura nos outros serviços); o script
// scripts/decoupling-check.sh confere, em um ambiente real, que os apps respondem com o Craftero parado.
func TestPublishedAppDoesNotDependOnCraftero(t *testing.T) {
	e := newProvEnv(t)
	res, err := e.create(t, "orcamento")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	craftero, _ := url.Parse("https://craftero.acme.com")

	// o destino puxa o código direto do repositório, com a chave somente leitura; nada aponta para o Craftero
	spec := fmt.Sprintf("%+v", e.pub.lastSpec)
	if strings.Contains(spec, craftero.Host) {
		t.Fatalf("a publicação não pode depender do Craftero: %s", spec)
	}
	if !strings.HasPrefix(e.pub.lastSpec.Repo.SSHURL, "ssh://git@gitea/") || !strings.Contains(e.pub.lastSpec.ReadKeyPEM, "PRIVATE KEY") {
		t.Fatalf("fonte da publicação = %+v", e.pub.lastSpec.Repo)
	}

	// o gatilho de deploy vai do repositório direto ao destino (Gitea -> Coolify); só o de varredura chega ao Craftero
	deployHooks, craftHooks := 0, 0
	for hookURL := range e.repo.hooks {
		u, err := url.Parse(hookURL)
		if err != nil {
			t.Fatal(err)
		}
		if u.Host == craftero.Host {
			craftHooks++
			if !strings.Contains(u.Path, "/hooks/repo/") {
				t.Errorf("o único webhook para o Craftero é o de varredura: %s", hookURL)
			}
		} else {
			deployHooks++
		}
	}
	if deployHooks != 1 || craftHooks != 1 {
		t.Fatalf("webhooks: deploy=%d varredura=%d (%v)", deployHooks, craftHooks, e.repo.hooks)
	}

	// o endereço do app é o do destino de publicação (nome.sufixo), não uma rota do Craftero
	app, _ := e.appsR.Get(e.ctx, e.org, res.App.ID)
	if app.PublicURL != "https://orcamento.apps.acme.com" || strings.Contains(app.PublicURL, craftero.Host) || strings.Contains(app.PublicURL, "/w/") {
		t.Fatalf("endereço do app = %s", app.PublicURL)
	}
}

// FR-032 / constituição IV: o gateway é um processo separado, sem banco nem código do plano de controle; é por isso que
// ele continua servindo com o Craftero parado.
func TestGatewayHasNoDependencyOnTheControlPlane(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go não está no PATH")
	}
	cmd := exec.Command(goBin, "list", "-deps", "./internal/gateway")
	cmd.Dir = "../.."
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		for _, banned := range []string{"craftero/internal/db", "craftero/internal/apps", "craftero/internal/appaccess", "craftero/internal/users",
			"craftero/internal/settings", "craftero/internal/api", "craftero/internal/auth", "modernc.org/sqlite", "database/sql"} {
			if strings.Contains(pkg, banned) {
				t.Errorf("o gateway não pode depender de %s (via %s)", banned, pkg)
			}
		}
	}
}
