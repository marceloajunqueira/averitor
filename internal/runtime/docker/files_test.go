package docker

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestWriteRunFilesKeepsTheTemporaryFolderPrivate(t *testing.T) {
	c := &Client{cfg: Config{DataDir: t.TempDir(), HostPath: "/srv/averitor", UID: 1000}}
	files := []File{
		{Name: "AGENTS.md", Data: []byte("regras"), Mode: 0o644, ContainerPath: "/home/averitor/app/AGENTS.md"},
		{Name: "ai-key", Data: []byte("sk-x"), Mode: 0o600, ContainerPath: "/run/averitor/ai-key"},
	}
	mounts, err := c.writeRunFiles("app12345", files)
	if err != nil {
		t.Fatal(err)
	}
	if len(mounts) != 2 || mounts[0].HostPath != "/srv/averitor/run/app12345/AGENTS.md" || mounts[1].ContainerPath != "/run/averitor/ai-key" {
		t.Fatalf("montagens = %+v", mounts)
	}
	dir := c.LocalRunDir("app12345")
	if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("a pasta deve ser 0700: %v %v", fi, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f.Name))
		if err != nil || string(b) != string(f.Data) {
			t.Fatalf("%s = %q %v", f.Name, b, err)
		}
	}
	// sem permissão para trocar o dono, o arquivo restrito cai em 0644 (a pasta 0700 o protege)
	if fi, _ := os.Stat(filepath.Join(dir, "ai-key")); fi.Mode().Perm() != 0o644 && fi.Mode().Perm() != 0o600 {
		t.Fatalf("modo do ai-key = %v", fi.Mode().Perm())
	}
	c.removeRunFiles("app12345")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("a pasta temporária precisa sumir ao parar")
	}
}

func TestWriteRunFilesRejectsBadNames(t *testing.T) {
	c := &Client{cfg: Config{DataDir: t.TempDir(), UID: 1000}}
	for _, name := range []string{"../x", "a/b", "", ".oculto", strings.Repeat("a", 90)} {
		if _, err := c.writeRunFiles("app12345", []File{{Name: name, Data: []byte("x")}}); err == nil {
			t.Errorf("nome %q deveria ser recusado", name)
		}
	}
	if _, err := c.writeRunFiles("../x", []File{{Name: "a", Data: []byte("x")}}); err == nil {
		t.Error("id inválido deveria ser recusado")
	}
	if m, err := c.writeRunFiles("app12345", nil); err != nil || m != nil {
		t.Errorf("sem arquivos não grava nada: %v %v", m, err)
	}
}

func TestOpenAndWriteBackup(t *testing.T) {
	c := &Client{cfg: Config{DataDir: t.TempDir()}}
	ctx := context.Background()
	const name = "20261027T100000Z-manual.tar.gz"
	if _, err := c.OpenBackup(ctx, "app12345", name); !os.IsNotExist(err) {
		t.Fatalf("sem arquivo = %v", err)
	}
	if err := c.WriteBackup(ctx, "app12345", name, strings.NewReader("conteudo")); err != nil {
		t.Fatal(err)
	}
	rc, err := c.OpenBackup(ctx, "app12345", name)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if string(b) != "conteudo" {
		t.Fatalf("conteúdo = %q", b)
	}
	if list, _ := c.ListBackups(ctx, "app12345"); len(list) != 1 {
		t.Fatalf("não deve sobrar temporário: %+v", list)
	}
	// fluxo que falha no meio não deixa backup pela metade nem temporário
	cut := io.MultiReader(strings.NewReader("par"), iotest.ErrReader(errors.New("corte")))
	if err := c.WriteBackup(ctx, "app12345", "20261028T100000Z-manual.tar.gz", cut); err == nil {
		t.Fatal("fluxo cortado deveria falhar")
	}
	if list, _ := c.ListBackups(ctx, "app12345"); len(list) != 1 {
		t.Fatalf("depois do corte: %+v", list)
	}
	for _, bad := range []string{"../x.tar.gz", "a/b.tar.gz", "x.zip", ".x.tar.gz.tmp"} {
		if err := c.WriteBackup(ctx, "app12345", bad, strings.NewReader("x")); err == nil {
			t.Errorf("nome %q deveria ser recusado", bad)
		}
		if _, err := c.OpenBackup(ctx, "app12345", bad); err == nil || os.IsNotExist(err) {
			t.Errorf("abrir %q deveria ser recusado: %v", bad, err)
		}
	}
}

func TestBackupFilesListStatAndRemove(t *testing.T) {
	c := &Client{cfg: Config{DataDir: t.TempDir()}}
	ctx := context.Background()
	if list, err := c.ListBackups(ctx, "app12345"); err != nil || len(list) != 0 {
		t.Fatalf("sem pasta a lista é vazia: %v %v", list, err)
	}
	dir := c.LocalBackupDir("app12345")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "20261027T100000Z-manual.tar.gz"), []byte("abcd"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, ".velho.tmp"), []byte("x"), 0o600)
	old := time.Now().Add(-48 * time.Hour)
	_ = os.Chtimes(filepath.Join(dir, ".velho.tmp"), old, old)

	list, err := c.ListBackups(ctx, "app12345")
	if err != nil || len(list) != 2 {
		t.Fatalf("lista = %v %v", list, err)
	}
	st, err := c.StatBackup(ctx, "app12345", "20261027T100000Z-manual.tar.gz")
	if err != nil || st.Size != 4 {
		t.Fatalf("stat = %+v %v", st, err)
	}
	if _, err := c.StatBackup(ctx, "app12345", "../x"); err == nil {
		t.Fatal("nome inválido")
	}
	if err := c.RemoveBackup(ctx, "app12345", ".velho.tmp"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StatBackup(ctx, "app12345", ".velho.tmp"); !os.IsNotExist(err) {
		t.Fatalf("depois de remover: %v", err)
	}
	if err := c.RemoveAllBackups(ctx, "app12345"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("a pasta de backups deveria ter sumido")
	}
}
