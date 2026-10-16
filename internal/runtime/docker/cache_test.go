package docker

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureCacheDirIsPerKeyAndRejectsBadNames(t *testing.T) {
	c := &Client{cfg: Config{DataDir: t.TempDir(), HostPath: "/srv/averitor"}}
	host, err := c.EnsureCacheDir("npm", "area12345")
	if err != nil || host != "/srv/averitor/cache/npm/area12345" {
		t.Fatalf("caminho no host: %q %v", host, err)
	}
	st, err := os.Stat(filepath.Join(c.cfg.DataDir, "cache", "npm", "area12345"))
	if err != nil || st.Mode().Perm() != 0o777 {
		t.Fatalf("a pasta precisa aceitar escrita do usuário do ambiente: %v %v", st, err)
	}
	other, _ := c.EnsureCacheDir("npm", "area67890")
	if other == host {
		t.Fatal("cada área tem a sua pasta")
	}
	for _, bad := range [][2]string{{"npm", "../x"}, {"../npm", "area12345"}, {"npm", "AB"}, {"", "area12345"}, {"npm", ""}} {
		if _, err := c.EnsureCacheDir(bad[0], bad[1]); !errors.Is(err, ErrBadID) {
			t.Errorf("%v: esperava ErrBadID, veio %v", bad, err)
		}
	}
}
