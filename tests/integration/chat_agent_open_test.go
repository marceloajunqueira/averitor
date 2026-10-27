package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/workspaces"
)

func (e *wsEnv) useAgent(t *testing.T, agent string) {
	t.Helper()
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET editor_config=? WHERE id=?`, `{"agent":"`+agent+`"}`, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
}

func (e *wsEnv) alertKinds(t *testing.T) []string {
	t.Helper()
	list, err := e.al.List(e.ctx, e.org, false, 50)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, a := range list {
		kinds = append(kinds, a.Kind)
	}
	return kinds
}

func TestOpenCodeStartsWithItsOwnImageAndGeneratedFiles(t *testing.T) {
	e := newWSEnv(t)
	e.useAgent(t, recipes.AgentOpenCode)
	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.Agent != recipes.AgentOpenCode || res.UI != recipes.KindChat {
		t.Fatalf("resultado = %+v", res)
	}
	spec := e.dock.started[e.app.ID]
	if !strings.Contains(spec.Image, "-opencode") {
		t.Errorf("imagem = %q", spec.Image)
	}
	env := strings.Join(spec.Env, "\n")
	if !strings.Contains(env, "AVERITOR_AGENT=opencode") || strings.Contains(env, "sk-super-secreta") {
		t.Errorf("env = %q", env)
	}
	targets := map[string]string{}
	for _, m := range spec.Files {
		targets[m.ContainerPath] = m.Name
	}
	for _, want := range []string{workspaces.OpenCodeConfig, workspaces.AIKeyPath, workspaces.DeployKeyPath, "/home/averitor/orcamento/AGENTS.md"} {
		if targets[want] == "" {
			t.Errorf("falta a montagem %s (%v)", want, targets)
		}
	}
	if _, ok := targets[workspaces.ZooSettingsPath]; ok {
		t.Error("agente de conversa não recebe o arquivo do Zoo Code")
	}
	runDir := e.dock.LocalRunDir(e.app.ID)
	cfg, err := os.ReadFile(filepath.Join(runDir, "opencode.json"))
	if err != nil || strings.Contains(string(cfg), "sk-super-secreta") || !strings.Contains(string(cfg), "https://llm.acme.com/v1") {
		t.Errorf("opencode.json = %q %v", cfg, err)
	}
	if key, err := os.ReadFile(filepath.Join(runDir, "ai-key")); err != nil || string(key) != "sk-super-secreta" {
		t.Errorf("ai-key = %q %v", key, err)
	}
	md, _ := os.ReadFile(filepath.Join(runDir, "AGENTS.md"))
	if !strings.HasPrefix(string(md), "# regras\nsiga o AGENTS") || !strings.Contains(string(md), "Instruções adicionais da plataforma") {
		t.Errorf("AGENTS.md = %q", md)
	}
	if err := e.dock.Stop(context.Background(), e.app.ID); err != nil { // parar o ambiente apaga a pasta com a chave
		t.Fatal(err)
	}
	if _, err := os.Stat(runDir); !os.IsNotExist(err) {
		t.Error("a pasta com a chave precisa sumir ao parar")
	}
}

func TestOpenCodeBlocksWhenTheKeyDoesNotFit(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(e *wsEnv)
		reason  string
	}{
		"sem chave": {func(e *wsEnv) { _ = e.apps.SetAIKey(e.ctx, e.app.ID, "") }, workspaces.ReasonKeyMissing},
		"contexto pequeno": {func(e *wsEnv) {
			k, err := e.ai.Create(e.ctx, e.org, aikeys.Input{Name: "Pequena", AI: aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "m", ContextWindow: 4000}, APIKey: "k"})
			if err != nil {
				panic(err)
			}
			_ = e.apps.SetAIKey(e.ctx, e.app.ID, k.ID)
		}, workspaces.ReasonContextSmall},
	} {
		e := newWSEnv(t)
		e.useAgent(t, recipes.AgentOpenCode)
		tc.prepare(e)
		_, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
		var inc *workspaces.AgentIncompatibleError
		if !errors.As(err, &inc) || inc.Reason != tc.reason {
			t.Fatalf("%s: err = %v", name, err)
		}
		if len(e.dock.started) != 0 {
			t.Errorf("%s: o ambiente não pode ligar", name)
		}
		if kinds := e.alertKinds(t); len(kinds) != 1 || kinds[0] != alerts.KindAgentIncompatible {
			t.Errorf("%s: alertas = %v", name, kinds)
		}
		// um segundo pedido não duplica o alerta ainda não lido
		_, _ = e.svc.Open(e.ctx, e.maria, e.app.ID)
		if kinds := e.alertKinds(t); len(kinds) != 1 {
			t.Errorf("%s: alerta duplicado: %v", name, kinds)
		}
	}
}

func TestOpenCodeStartFailureRaisesAlert(t *testing.T) {
	e := newWSEnv(t)
	e.useAgent(t, recipes.AgentOpenCode)
	e.dock.startErr = errors.New("pull access denied")
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err == nil {
		t.Fatal("deveria falhar")
	}
	if kinds := e.alertKinds(t); len(kinds) != 1 || kinds[0] != alerts.KindAgentStartFailed {
		t.Fatalf("alertas = %v", kinds)
	}
}

func TestIDEAgentWithoutKeyStillOpensWithoutAI(t *testing.T) {
	e := newWSEnv(t)
	_ = e.apps.SetAIKey(e.ctx, e.app.ID, "")
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatalf("Zoo Code sem chave abre como antes: %v", err)
	}
	if kinds := e.alertKinds(t); len(kinds) != 0 {
		t.Fatalf("alertas = %v", kinds)
	}
}

func TestOpenCodeIsExclusiveToOnePerson(t *testing.T) {
	e := newWSEnv(t)
	e.useAgent(t, recipes.AgentOpenCode)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.Open(e.ctx, e.joao, e.app.ID)
	var inUse *workspaces.ErrInUse
	if !errors.As(err, &inUse) {
		t.Fatalf("segundo usuário deveria receber workspace.in_use: %v", err)
	}
}
