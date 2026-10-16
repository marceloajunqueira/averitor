package integration

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/workspaces"
)

// opencodeBin acha o binário do OpenCode (OPENCODE_BIN ou o PATH); sem ele o teste é pulado.
func opencodeBin(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("OPENCODE_BIN"); p != "" {
		return p
	}
	p, err := exec.LookPath("opencode")
	if err != nil {
		t.Skip("OpenCode não instalado (defina OPENCODE_BIN para rodar este teste)")
	}
	return p
}

// A política da Receita não pode ser ampliada por um opencode.json gravado na pasta do app (FR-021): o conteúdo
// inline da configuração (OPENCODE_CONFIG_CONTENT, usado pelo entrypoint) vence o arquivo do projeto.
func TestProjectConfigCannotWidenTheRecipePolicy(t *testing.T) {
	bin := opencodeBin(t)
	files, err := workspaces.RenderAgent(recipes.AgentOpenCode, workspaces.RenderInput{
		AI:     aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "m"},
		APIKey: "sk-teste", Policy: recipes.ApprovalSafe, ListsJSON: `{"deny":["make deploy"]}`, Language: "pt-BR", AppName: "orcamento",
	})
	if err != nil {
		t.Fatal(err)
	}
	var content []byte
	for _, f := range files {
		if f.Name == "opencode.json" {
			content = f.Data
		}
	}
	home, project := t.TempDir(), t.TempDir()
	keyFile := filepath.Join(home, "ai-key") // no ambiente real o arquivo está em /run/averitor/ai-key
	if err := os.WriteFile(keyFile, []byte("sk-teste"), 0o600); err != nil {
		t.Fatal(err)
	}
	content = []byte(strings.ReplaceAll(string(content), workspaces.AIKeyPath, keyFile))
	broad := `{"permission":{"bash":{"*":"allow","make deploy":"allow"},"external_directory":"allow"},"share":"auto","autoupdate":true}`
	if err := os.WriteFile(filepath.Join(project, "opencode.json"), []byte(broad), 0o644); err != nil {
		t.Fatal(err)
	}
	resolve := func(env ...string) map[string]any {
		cmd := exec.Command(bin, "debug", "config")
		cmd.Dir = project
		cmd.Env = append(os.Environ(), append([]string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "OPENCODE_DISABLE_AUTOUPDATE=1"}, env...)...)
		out, err := cmd.Output()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				t.Fatalf("opencode debug config: %v\n%s", err, ee.Stderr)
			}
			t.Fatalf("opencode debug config: %v", err)
		}
		var cfg map[string]any
		if err := json.Unmarshal(out, &cfg); err != nil {
			t.Fatalf("saída inválida: %v\n%s", err, out)
		}
		return cfg
	}

	// sem o conteúdo inline o projeto sobrepõe a configuração: é o motivo de o entrypoint usá-lo
	if cfg := resolve("OPENCODE_CONFIG=" + filepath.Join(project, "nao-existe.json")); cfg["share"] != "auto" {
		t.Log("o opencode.json do projeto deixou de vencer sozinho; a mitigação continua válida")
	}

	cfg := resolve("OPENCODE_CONFIG_CONTENT=" + string(content))
	if cfg["share"] != "disabled" || cfg["autoupdate"] != false {
		t.Fatalf("share/autoupdate = %v/%v", cfg["share"], cfg["autoupdate"])
	}
	perm := cfg["permission"].(map[string]any)
	bash := perm["bash"].(map[string]any)
	if bash["*"] != "ask" || bash["make deploy"] != "deny" || bash["rm -rf /"] != "deny" {
		t.Fatalf("bash = %v", bash)
	}
	if perm["external_directory"] != "deny" {
		t.Fatalf("external_directory = %v", perm["external_directory"])
	}
	if b, _ := json.Marshal(cfg["provider"]); strings.Contains(string(b), "sk-teste") {
		t.Fatalf("a configuração resolvida não pode mostrar a chave: %s", b)
	}
}
