package docker

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestBackupExcludesCachesButKeepsChatsAndCode(t *testing.T) {
	if _, err := exec.LookPath("tar"); err != nil {
		t.Skip("sem tar")
	}
	root := t.TempDir()
	files := map[string]bool{ // caminho -> deve entrar no backup
		"app/app.py":                                    true,
		"app/.cache/pip/x":                              true, // .cache dentro do projeto não é o da home
		".copilot/session-state/s1/events.jsonl":        true,
		".local/share/opencode/opencode.db":             true,
		".local/share/code-server/User/globalStorage/a": true,
		".local/apt/root/usr/bin/tool":                  true,
		".ssh/id_ed25519":                               true,
		".cache/averitor-apt/archives/x.deb":            false,
		".cache/copilot/pkg":                            false,
		".config/chromium/Default/Cookies":              false,
		".config/chromium-headless/x":                   false,
		".local/share/code-server/User/History/h1":      false,
	}
	for rel := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "b.tar.gz")
	cmd := "tar -czf " + out + " " + backupTarArgs() + " -C " + root + " ."
	if b, err := exec.Command("sh", "-c", cmd).CombinedOutput(); err != nil {
		t.Fatalf("tar: %v\n%s", err, b)
	}
	list, err := exec.Command("tar", "-tzf", out).Output()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, l := range strings.Split(string(list), "\n") {
		got[strings.TrimPrefix(l, "./")] = true
	}
	var wrong []string
	for rel, want := range files {
		if got[rel] != want {
			wrong = append(wrong, rel)
		}
	}
	sort.Strings(wrong)
	if len(wrong) > 0 {
		t.Errorf("entrada errada no backup (esperado x presente/ausente): %v", wrong)
	}
}
