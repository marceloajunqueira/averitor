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

func TestBackupLayoutPaths(t *testing.T) {
	c := &Client{cfg: Config{DataDir: "/data", HostPath: "/srv/data"}}
	if got := c.LocalBackupDir("abc12345"); got != "/data/backups/workspaces/abc12345" {
		t.Errorf("LocalBackupDir = %s", got)
	}
	if got := c.LocalPublishedBackupDir("abc12345"); got != "/data/backups/apps/abc12345" {
		t.Errorf("LocalPublishedBackupDir = %s", got)
	}
	if got := c.backupBind(); got != "/srv/data/backups/workspaces:/b" {
		t.Errorf("backupBind = %s", got)
	}
}

func TestMigrateLocalLayoutMovesOldFoldersOnceAndKeepsTheRest(t *testing.T) {
	data := t.TempDir()
	c := &Client{cfg: Config{DataDir: data}}
	mk := func(rel, body string) {
		p := filepath.Join(data, "backups", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mk("abc12345/20261101T030000Z-auto.tar.gz", "velho1")
	mk("def67890/20261101T030000Z-auto.tar.gz", "velho2")
	mk("apps/zzz12345/x.avpub", "publicado") // layout novo: não é tocado
	mk("workspaces/ghi11111/a.tar.gz", "novo")
	mk(".pubtmp/run1/0.tar", "temporario")
	mk("NaoEhId/x", "outro") // nome que não é id de app: fica
	if err := os.WriteFile(filepath.Join(data, "backups", "solto.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	moved, err := c.MigrateLocalLayout()
	if err != nil || moved != 2 {
		t.Fatalf("moved=%d err=%v", moved, err)
	}
	for _, rel := range []string{"workspaces/abc12345/20261101T030000Z-auto.tar.gz", "workspaces/def67890/20261101T030000Z-auto.tar.gz",
		"workspaces/ghi11111/a.tar.gz", "apps/zzz12345/x.avpub", ".pubtmp/run1/0.tar", "NaoEhId/x", "solto.txt"} {
		if _, err := os.Stat(filepath.Join(data, "backups", rel)); err != nil {
			t.Errorf("faltou %s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(data, "backups", "abc12345")); err == nil {
		t.Error("a pasta antiga deveria ter saído do lugar")
	}
	// segunda execução: nada a fazer
	if moved, err := c.MigrateLocalLayout(); err != nil || moved != 0 {
		t.Fatalf("2ª vez: moved=%d err=%v", moved, err)
	}
	// as duas pastas existem: mantém a antiga e avisa, sem apagar nada
	mk("abc12345/outro.tar.gz", "de novo")
	if moved, err := c.MigrateLocalLayout(); err == nil || moved != 0 {
		t.Fatalf("conflito: moved=%d err=%v", moved, err)
	}
	if _, err := os.Stat(filepath.Join(data, "backups", "abc12345", "outro.tar.gz")); err != nil {
		t.Error("o antigo deveria continuar")
	}
	// sem pasta de backups não é erro
	if moved, err := (&Client{cfg: Config{DataDir: t.TempDir()}}).MigrateLocalLayout(); err != nil || moved != 0 {
		t.Fatalf("sem pasta: %d %v", moved, err)
	}
}
