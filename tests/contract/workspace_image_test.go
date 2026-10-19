package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// O ambiente de edição já vem com o Chromium para os testes com cenários reais (a regra do agente depende disso).
func TestWorkspaceBaseImageShipsAWorkingChromium(t *testing.T) {
	dir := filepath.Join("..", "..", "workspace-image")
	df, err := os.ReadFile(filepath.Join(dir, "Dockerfile.base"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"chromium chromium-driver", "chromium-averitor.conf /etc/chromium.d/averitor",
		"/opt/google/chrome/chrome", "/usr/local/bin/google-chrome", "pytest playwright selenium",
		"PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1", "PUPPETEER_SKIP_DOWNLOAD=1", "PUPPETEER_EXECUTABLE_PATH=/usr/bin/chromium", "CHROMEDRIVER_PATH=/usr/bin/chromedriver",
	} {
		if !strings.Contains(string(df), want) {
			t.Errorf("Dockerfile.base precisa conter %q", want)
		}
	}
	conf, err := os.ReadFile(filepath.Join(dir, "chromium-averitor.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--no-sandbox", "--headless=new", "--disable-gpu"} {
		if !strings.Contains(string(conf), want) {
			t.Errorf("chromium-averitor.conf precisa conter %s (sem isso o Chromium não abre no contêiner)", want)
		}
	}
}

// O histórico de chats do Zoo Code não pode ficar no globalStorage do code-server: ele apaga essa pasta quando a extensão é
// removida da pasta do usuário (o que acontecia ao desfazer uma atualização dela a cada religada).
func TestEntrypointKeepsZooCodeChatsOutsideGlobalStorage(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "workspace-image", "entrypoint.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`ZOO_STORAGE="$HOME_DIR/.local/share/zoo-code-storage"`,
		`"zoo-code.customStoragePath": $storage`,
		"averitor_move_zoo_storage",
		"group_by(.identifier.id | ascii_downcase)",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("entrypoint.sh precisa conter %q", want)
		}
	}
	if strings.Contains(string(b), "unique_by(.identifier.id") {
		t.Error("a mescla de extensões não pode voltar ao unique_by: a versão da imagem sempre vencia e desfazia a atualização do usuário")
	}
}
