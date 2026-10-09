package integration

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/craftero/craftero/internal/aikeys"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/runtime/docker"
	"github.com/craftero/craftero/internal/workspaces"
)

// Isolamento do agente de conversa (FR-009, SC-004), com a imagem de verdade. Roda com CRAFTERO_TEST_DOCKER=1 e
// CRAFTERO_TEST_OPENCODE_IMAGE=<imagem craftero-workspace-opencode>: da imagem em execução, o agente não vê o socket do
// Docker, não alcança o Craftero e não alcança a rede de outro app.
func TestOpenCodeImageIsIsolated(t *testing.T) {
	img := os.Getenv("CRAFTERO_TEST_OPENCODE_IMAGE")
	if img == "" {
		t.Skip("defina CRAFTERO_TEST_OPENCODE_IMAGE para rodar o teste de isolamento do OpenCode")
	}
	c, helper := dockerClient(t)
	ctx := context.Background()

	id := uniqueID("ocisol")
	app := &apps.App{ID: id, Name: "orcamento"}
	files, err := workspaces.RenderAgent(recipes.AgentOpenCode, workspaces.RenderInput{
		AI: aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "m"}, APIKey: "sk-teste", Policy: recipes.ApprovalSafe, Language: "pt-BR", AppName: app.Name,
	})
	if err != nil {
		t.Fatal(err)
	}
	mounts, err := workspaces.PrepareMounts(c, app, "regras", nil, files, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspaces.CleanupRunDir(c, id) })
	if err := c.EnsureDataDir(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(ctx, docker.StartSpec{AppID: id, OrgID: "org", Image: img, Mounts: mounts,
		Env: []string{"CRAFTERO_APP=orcamento", "CRAFTERO_REPO_URL=/nao-existe.git", "CRAFTERO_AGENT=opencode"}}); err != nil {
		t.Fatalf("start do agente: %v", err)
	}
	t.Cleanup(func() { _ = c.Stop(ctx, id); _ = c.RemoveDataDir(ctx, id) })

	// outro app, em outra rede
	other := uniqueID("ocother")
	startSleeper(t, c, other, helper)

	run := func(script string) (string, error) {
		return c.ExecOutput(ctx, id, "1000", []string{"sh", "-c", script}, nil)
	}
	if _, err := run("test ! -e /var/run/docker.sock && test ! -e /run/docker.sock"); err != nil {
		t.Errorf("o socket do Docker não pode existir no ambiente: %v", err)
	}
	if out, err := run("which docker || true"); err != nil || strings.TrimSpace(out) != "" {
		t.Errorf("a imagem não pode ter o cliente do Docker: %q %v", out, err)
	}
	if _, err := run("curl -sS -m 3 http://" + docker.ContainerName(other) + ":13337/ >/dev/null"); err == nil {
		t.Error("o agente não pode alcançar a rede de outro app")
	}
	if _, err := run("curl -sS -m 3 http://craftero:8080/ >/dev/null"); err == nil {
		t.Error("o agente não pode alcançar o plano de controle")
	}
	// a interface do agente responde a quem está na rede do app (o proxy do Craftero)
	if out, err := run("curl -fsS -m 5 http://127.0.0.1:13337/global/health"); err != nil || !strings.Contains(out, "healthy") {
		t.Errorf("health = %q %v", out, err)
	}
}
