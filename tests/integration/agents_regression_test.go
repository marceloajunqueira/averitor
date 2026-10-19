package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/workspaces"
)

// Os agentes com code-server (Zoo Code e GitHub Copilot) abrem como antes dos agentes de conversa (FR-003): mesma imagem,
// mesmas variáveis e os mesmos arquivos montados.
func TestIDEAgentsStartExactlyAsBefore(t *testing.T) {
	for _, tc := range []struct {
		agent    string
		cfg      string
		wantZoo  bool
		wantKind string
	}{
		{recipes.AgentZoo, `{"settings":{"editor.fontSize":16}}`, true, recipes.KindIDE},
		{recipes.AgentZoo, `{"agent":"zoo-code"}`, true, recipes.KindIDE},
		{recipes.AgentCopilot, `{"agent":"github-copilot"}`, false, recipes.KindIDE},
	} {
		e := newWSEnv(t)
		if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET editor_config=? WHERE id=?`, tc.cfg, e.app.RecipeVersionID); err != nil {
			t.Fatal(err)
		}
		res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
		if err != nil {
			t.Fatalf("%s: %v", tc.cfg, err)
		}
		if res.Agent != tc.agent || res.UI != tc.wantKind || res.URL != "/w/orcamento/" {
			t.Errorf("%s: resultado %+v", tc.cfg, res)
		}
		spec, ok := e.dock.started[e.app.ID]
		if !ok {
			t.Fatalf("%s: o ambiente não foi iniciado", tc.cfg)
		}
		if spec.Image != recipes.FallbackImage {
			t.Errorf("%s: imagem %q (sem imagem própria vale a padrão)", tc.cfg, spec.Image)
		}
		env := strings.Join(spec.Env, "\n")
		for _, want := range []string{"AVERITOR_APP=orcamento", "AVERITOR_AGENT=" + tc.agent, "AVERITOR_LOCALE=pt-BR"} {
			if !strings.Contains(env, want) {
				t.Errorf("%s: falta %s em %q", tc.cfg, want, env)
			}
		}
		var targets []string
		for _, m := range spec.Mounts {
			targets = append(targets, m.ContainerPath)
		}
		mounted := strings.Join(targets, " ")
		if !strings.Contains(mounted, "/home/averitor/orcamento/AGENTS.md") || !strings.Contains(mounted, workspaces.DeployKeyPath) {
			t.Errorf("%s: AGENTS.md e chave de implantação continuam montados: %v", tc.cfg, targets)
		}
		// qualquer agente (Zoo Code, Copilot e conversa) recebe a regra de testes com cenários reais no AGENTS.md
		if md, err := os.ReadFile(filepath.Join(e.dock.LocalRunDir(e.app.ID), "AGENTS.md")); err != nil || !strings.Contains(string(md), "## Testes com cenários reais (sempre)") {
			t.Errorf("%s: o AGENTS.md precisa ter a regra de testes: %v %q", tc.cfg, err, md)
		}
		if got := strings.Contains(mounted, workspaces.ZooSettingsPath); got != tc.wantZoo {
			t.Errorf("%s: zoo-settings.json montado = %v, esperava %v (%v)", tc.cfg, got, tc.wantZoo, targets)
		}
		if strings.Contains(env, "sk-super-secreta") {
			t.Errorf("%s: a chave de IA não pode ir em variável de ambiente", tc.cfg)
		}
	}
}

// Receita sem editor_config e com versões antigas segue valendo como Zoo Code, e o comando de início existente não muda.
func TestRecipesWithoutAgentKeepWorkingAndKeepTheirStartCommand(t *testing.T) {
	e := newWSEnv(t)
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET editor_config='{}', start_command='meu comando', preview_port=0 WHERE id=?`, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Agent != recipes.AgentZoo || res.UI != recipes.KindIDE || res.Preview {
		t.Fatalf("Receita sem agente: %+v", res)
	}
	ver, err := recipes.NewRepo(e.d).GetVersion(e.ctx, e.app.RecipeVersionID)
	if err != nil || ver.StartCommand != "meu comando" || ver.PreviewPort != 0 {
		t.Fatalf("comando de início e porta não podem mudar: %+v %v", ver, err)
	}
}

// O idioma do ambiente segue o da organização (FR-025).
func TestWorkspaceLocaleFollowsOrganizationLanguage(t *testing.T) {
	e := newWSEnv(t)
	cur, err := e.set.Get(e.ctx, e.maria.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	cur.Language = "en-US"
	if _, err := e.set.Save(e.ctx, e.maria.OrgID, *cur); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if env := strings.Join(e.dock.started[e.app.ID].Env, "\n"); !strings.Contains(env, "AVERITOR_LOCALE=en-US") {
		t.Fatalf("env = %q", env)
	}
}
