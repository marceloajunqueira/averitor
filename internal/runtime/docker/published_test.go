package docker

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	mounttypes "github.com/moby/moby/api/types/mount"

	"github.com/averitor/averitor/internal/providers"
)

func needTools(t *testing.T) {
	t.Helper()
	for _, bin := range []string{"sh", "tar", "du", "find", "nice"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip("sem " + bin)
		}
	}
}

func runScript(t *testing.T, script string, args ...string) error {
	t.Helper()
	cmd := scriptCmd(script, args...)
	b, err := exec.Command(cmd[0], cmd[1:]...).CombinedOutput()
	if err != nil {
		return errors.New(err.Error() + ": " + string(b))
	}
	return nil
}

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[rel] = string(b)
		return nil
	})
	return out
}

func TestDumpAndLoadRoundTripKeepsHiddenFilesAndReplacesEverythingElse(t *testing.T) {
	needTools(t)
	vol, out := t.TempDir(), t.TempDir()
	write(t, vol, "uploads/a.txt", "AAA")
	write(t, vol, "uploads/sub/b.bin", "B\x00B")
	write(t, vol, ".hidden/secret", "oculto")
	write(t, vol, "app.db", "sqlite")
	want := readTree(t, vol)

	uid, gid := strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	if err := runScript(t, dumpScript, vol, out, "0", uid, gid); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "0.tar")); err != nil {
		t.Fatal("0.tar não foi criado:", err)
	}
	if _, err := os.Stat(filepath.Join(out, ".0.tar.tmp")); err == nil {
		t.Fatal("o temporário não deveria sobrar")
	}

	// estraga o volume: apaga um arquivo, altera outro e cria um que não estava no backup
	_ = os.RemoveAll(filepath.Join(vol, "uploads"))
	write(t, vol, "app.db", "alterado")
	write(t, vol, "novo.txt", "não existia")

	if err := runScript(t, loadScript, vol, out, "0"); err != nil {
		t.Fatal(err)
	}
	got := readTree(t, vol)
	if len(got) != len(want) {
		t.Fatalf("depois da restauração: %v, esperado %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, esperado %q", k, got[k], v)
		}
	}
	if _, err := os.Stat(filepath.Join(vol, ".avrestore-0")); err == nil {
		t.Fatal("a pasta temporária da restauração não deveria sobrar")
	}
}

func TestLoadWithABadArchiveLeavesTheVolumeIntact(t *testing.T) {
	needTools(t)
	vol, in := t.TempDir(), t.TempDir()
	write(t, vol, "dados.txt", "preciosos")
	write(t, in, "3.tar", "isto não é um tar")
	if err := runScript(t, loadScript, vol, in, "3"); err == nil {
		t.Fatal("arquivo ruim deveria falhar")
	}
	got := readTree(t, vol)
	if len(got) != 1 || got["dados.txt"] != "preciosos" {
		t.Fatalf("o volume foi alterado: %v", got)
	}
}

func TestDumpFailsOnAMissingVolumeAndLeavesNoTemp(t *testing.T) {
	needTools(t)
	out := t.TempDir()
	err := runScript(t, dumpScript, filepath.Join(t.TempDir(), "nao-existe"), out, "1", strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid()))
	if err == nil {
		t.Fatal("volume inexistente deveria falhar")
	}
	entries, _ := os.ReadDir(out)
	if len(entries) != 0 {
		t.Fatalf("sobrou arquivo: %v", entries)
	}
}

func TestDumpOfASingleFileMountIsSkipped(t *testing.T) {
	needTools(t)
	dir, out := t.TempDir(), t.TempDir()
	write(t, dir, "config.yml", "a: 1")
	if err := runScript(t, dumpScript, filepath.Join(dir, "config.yml"), out, "4", strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "4.skip")); err != nil {
		t.Fatal("deveria marcar a montagem como pulada:", err)
	}
	if _, err := os.Stat(filepath.Join(out, "4.tar")); err == nil {
		t.Fatal("não deveria gerar tar")
	}
}

func TestMeasureScriptWritesTheSizeInKB(t *testing.T) {
	needTools(t)
	vol, out := t.TempDir(), t.TempDir()
	write(t, vol, "grande.bin", strings.Repeat("x", 300_000))
	if err := runScript(t, measureScript, vol, out, "2"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(out, "size.2"))
	if err != nil {
		t.Fatal(err)
	}
	n, err := parseKB(string(b))
	if err != nil || n < 300_000 || n > 600_000 {
		t.Fatalf("tamanho = %d, %v", n, err)
	}
}

func TestParseKB(t *testing.T) {
	if n, err := parseKB("12\n"); err != nil || n != 12<<10 {
		t.Fatalf("12 = %d, %v", n, err)
	}
	for _, bad := range []string{"", "x", "-1", "1.5"} {
		if _, err := parseKB(bad); err == nil {
			t.Errorf("%q deveria ser recusado", bad)
		}
	}
}

func TestCheckBindSource(t *testing.T) {
	ok := []string{"/srv/coolify/data/app1", "/var/lib/docker/volumes/x/_data", "/opt/uploads"}
	bad := []string{"", "relativo/x", "/", "/proc", "/proc/1", "/sys/fs", "/dev/sda", "/run/docker.sock", "/var/run/docker.sock",
		"/etc/shadow", "/boot", "/srv/../etc", "/srv/a:b", "/srv//a", "/srv/a/", "/srv/averitor-data", "/srv/averitor-data/workspaces/x", "/srv"}
	for _, p := range ok {
		if _, err := checkBindSource(p, "/srv/averitor-data"); err != nil {
			t.Errorf("%q deveria ser aceito: %v", p, err)
		}
	}
	for _, p := range bad {
		if _, err := checkBindSource(p, "/srv/averitor-data"); !errors.Is(err, ErrMountForbidden) {
			t.Errorf("%q deveria ser recusado, err=%v", p, err)
		}
	}
}

func TestMountSpec(t *testing.T) {
	c := &Client{cfg: Config{HostPath: "/srv/averitor-data"}}
	if s, err := c.mountSpec(providers.Mount{Type: providers.MountVolume, Name: "vol_1", Destination: "/app/data"}); err != nil || s != "vol_1" {
		t.Fatalf("volume = %q, %v", s, err)
	}
	if s, err := c.mountSpec(providers.Mount{Type: providers.MountBind, Source: "/opt/x", Destination: "/data"}); err != nil || s != "/opt/x" {
		t.Fatalf("bind = %q, %v", s, err)
	}
	for _, m := range []providers.Mount{
		{Type: providers.MountVolume, Name: "a b", Destination: "/d"},
		{Type: providers.MountVolume, Name: "ok", Destination: "relativo"},
		{Type: providers.MountVolume, Name: "ok", Destination: "/a/../b"},
		{Type: providers.MountBind, Source: "/", Destination: "/d"},
		{Type: "tmpfs", Destination: "/d"},
	} {
		if _, err := c.mountSpec(m); !errors.Is(err, ErrMountForbidden) {
			t.Errorf("%+v deveria ser recusado: %v", m, err)
		}
	}
}

func TestConvertMountsKeepsOnlyPersistentOnes(t *testing.T) {
	got := convertMounts([]container.MountPoint{
		{Type: mounttypes.TypeVolume, Name: "v1", Destination: "/data", RW: true},
		{Type: mounttypes.TypeBind, Source: "/srv/x", Destination: "/cfg", RW: false},
		{Type: mounttypes.TypeTmpfs, Destination: "/tmp"},
		{Type: mounttypes.TypeNamedPipe, Destination: "/pipe"},
	})
	if len(got) != 2 {
		t.Fatalf("mounts = %+v", got)
	}
	if got[0].Type != providers.MountVolume || got[0].Name != "v1" || got[0].ReadOnly {
		t.Errorf("volume = %+v", got[0])
	}
	if got[1].Type != providers.MountBind || got[1].Source != "/srv/x" || !got[1].ReadOnly {
		t.Errorf("bind = %+v", got[1])
	}
}

func TestPublishedTmpLifecycle(t *testing.T) {
	data := t.TempDir()
	c := &Client{cfg: Config{DataDir: data, HostPath: "/host/data"}}
	local, host, err := c.PublishedTmp("run1")
	if err != nil {
		t.Fatal(err)
	}
	if local != filepath.Join(data, "backups", ".pubtmp", "run1") || host != "/host/data/backups/.pubtmp/run1" {
		t.Fatalf("caminhos: %s %s", local, host)
	}
	if info, err := os.Stat(local); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("pasta: %v %v", info, err)
	}
	for _, bad := range []string{"", "../x", "a/b", ".oculto", strings.Repeat("a", 65)} {
		if _, _, err := c.PublishedTmp(bad); err == nil {
			t.Errorf("id %q deveria ser recusado", bad)
		}
		if err := c.RemovePublishedTmp(bad); err == nil {
			t.Errorf("remover %q deveria ser recusado", bad)
		}
	}
	// a poda só leva as pastas mais velhas que o prazo
	old := filepath.Join(data, "backups", ".pubtmp", "velha")
	_ = os.MkdirAll(old, 0o700)
	past := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(old, past, past)
	if err := c.PurgeStalePublishedTmp(24*time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("a pasta velha deveria ter sido apagada")
	}
	if _, err := os.Stat(local); err != nil {
		t.Fatal("a pasta recente deveria continuar")
	}
	if err := c.RemovePublishedTmp("run1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(local); err == nil {
		t.Fatal("a pasta deveria ter sido removida")
	}
	if err := (&Client{cfg: Config{DataDir: t.TempDir()}}).PurgeStalePublishedTmp(time.Hour, time.Now()); err != nil {
		t.Fatalf("sem pasta não é erro: %v", err)
	}
}
