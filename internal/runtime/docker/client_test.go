package docker

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestNamesAndAddr(t *testing.T) {
	id := "0123456789abcdef0123456789abcdef"
	if ContainerName(id) != "averitor-ws-"+id || NetworkName(id) != "averitor-net-"+id {
		t.Fatal("nomes fora do contrato")
	}
	if Addr(id) != "averitor-ws-"+id+":13337" {
		t.Fatalf("Addr = %q", Addr(id))
	}
}

func TestPathsUseHostPathForMounts(t *testing.T) {
	c := &Client{cfg: Config{DataDir: "/data", HostPath: "/srv/averitor"}}
	id := "0123456789abcdef0123456789abcdef"
	if got, want := c.LocalDir(id), filepath.Join("/data", "workspaces", id); got != want {
		t.Fatalf("LocalDir = %q", got)
	}
	if got, want := c.HostDir(id), filepath.Join("/srv/averitor", "workspaces", id); got != want {
		t.Fatalf("HostDir = %q", got)
	}
}

func TestCheckIDBlocksTraversal(t *testing.T) {
	for _, bad := range []string{"", "../etc", "abc", "0123456789abcdef/../..", "ABCDEFGHIJ", "a b c d e f g h", "0123456789abcdef\n"} {
		if err := checkID(bad); !errors.Is(err, ErrBadID) {
			t.Errorf("id %q deveria ser recusado", bad)
		}
	}
	if err := checkID("0123456789abcdef0123456789abcdef"); err != nil {
		t.Errorf("id válido recusado: %v", err)
	}
}

func TestNewAppliesDefaults(t *testing.T) {
	c, err := New(Config{Host: "tcp://127.0.0.1:1", DataDir: "/data"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.cfg.UID != 1000 || c.cfg.HostPath != "/data" {
		t.Fatalf("padrões: %+v", c.cfg)
	}
}

func TestHelperRequiresImage(t *testing.T) {
	c := &Client{cfg: Config{}}
	if err := c.runHelper(t.Context(), []string{"true"}, nil); err == nil {
		t.Fatal("sem imagem do auxiliar deve falhar antes de falar com o Docker")
	}
}

func TestParseDU(t *testing.T) {
	if n, err := parseDU("12345\t/home/averitor\n"); err != nil || n != 12345 {
		t.Fatalf("parseDU = %d, %v", n, err)
	}
	for _, bad := range []string{"", "abc /x", "-5 /x"} {
		if _, err := parseDU(bad); err == nil {
			t.Errorf("%q deveria falhar", bad)
		}
	}
}
