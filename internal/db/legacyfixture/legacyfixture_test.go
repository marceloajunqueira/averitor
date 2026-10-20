package legacyfixture

import (
	"context"
	"testing"

	"github.com/averitor/averitor/internal/db"
)

func TestBuildCreatesLegacyInstall(t *testing.T) {
	key := make([]byte, 32)
	inst := Build(t, t.TempDir(), key)
	d, err := db.Open(context.Background(), inst.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for table, want := range map[string]int{"orgs": 1, "users": inst.Users, "areas": 2, "apps": 3, "workspaces": 3, "ai_keys": 1, "connections": 2} {
		var n int
		if err := d.Read.QueryRow(`SELECT COUNT(1) FROM ` + table).Scan(&n); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if n != want {
			t.Errorf("%s: %d linhas, esperava %d", table, n, want)
		}
	}
}
