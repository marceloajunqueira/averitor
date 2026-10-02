package docker

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOwnedByWorkspaceOnlyForAnExistingFolderOfThatUser(t *testing.T) {
	dir := t.TempDir()
	if !ownedByWorkspace(dir, os.Getuid()) {
		t.Fatal("a pasta do próprio usuário deveria valer")
	}
	if ownedByWorkspace(dir, os.Getuid()+1) {
		t.Fatal("de outro usuário não pode valer: o editor não conseguiria escrever")
	}
	if ownedByWorkspace(filepath.Join(dir, "nao-existe"), os.Getuid()) {
		t.Fatal("pasta inexistente não vale")
	}
	file := filepath.Join(dir, "arquivo")
	_ = os.WriteFile(file, nil, 0o600)
	if ownedByWorkspace(file, os.Getuid()) {
		t.Fatal("arquivo não é pasta")
	}
}

func TestWorkdirNamesFollowTheAppNameRules(t *testing.T) {
	for name, ok := range map[string]bool{"teste": true, "meu-app_2": true, "": false, "../x": false, "a b": false, "Maiuscula": false, "-x": false} {
		if workdirRe.MatchString(name) != ok {
			t.Errorf("%q: esperava %v", name, ok)
		}
	}
}
