package tenantexport

import (
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestWalkWorkspacesIgnoresSocketsAndFIFOsAndCountsRealFiles(t *testing.T) {
	src := t.TempDir()
	root := filepath.Join(src, "workspaces", "app00001")
	if err := os.MkdirAll(filepath.Join(root, "home", ".local"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.txt", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	// o caminho do socket precisa caber no limite do sistema; usa um diretório curto
	short, err := os.MkdirTemp("/tmp", "s")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(short)
	ln, err := net.Listen("unix", filepath.Join(short, "x.sock"))
	if err != nil {
		t.Skip("sem socket unix neste sistema:", err)
	}
	defer ln.Close()
	if err := os.Rename(filepath.Join(short, "x.sock"), filepath.Join(root, "home", ".local", "ipc.sock")); err != nil {
		t.Skip("não foi possível mover o socket:", err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "fifo"), 0o600); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	var rep []WorkspaceReport
	go func() {
		defer close(done)
		rep, err = walkWorkspaces(src, []string{"app00001"})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a varredura travou num FIFO")
	}
	if err != nil {
		t.Fatalf("socket e FIFO não podem recusar a origem: %v", err)
	}
	if len(rep) != 1 || rep[0].Files != 2 || rep[0].Bytes != 5 { // a.txt e o link simbólico
		t.Fatalf("relatório = %+v", rep)
	}

	dst := filepath.Join(t.TempDir(), "app00001")
	if err := copyTree(root, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "fifo")); err == nil {
		t.Fatal("o FIFO não deveria ser copiado")
	}
}
