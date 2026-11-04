package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/instancebackup"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/settings"
)

func TestRestoreCommandBringsTheInstallationBack(t *testing.T) {
	ctx := context.Background()
	master := bytes.Repeat([]byte{0x42}, 32)
	kr, err := secrets.NewKeyring(master)
	if err != nil {
		t.Fatal(err)
	}
	srcDir := t.TempDir()
	plat, err := platformdb.Open(ctx, srcDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plat.Write.ExecContext(ctx, `INSERT INTO platform_settings (key, value) VALUES ('marca', 'ok')`); err != nil {
		t.Fatal(err)
	}
	svc := &instancebackup.Service{DataDir: srcDir, Mode: "standalone", Plat: plat, Key: kr.PlatformKey(), Ctx: ctx,
		Settings: func(context.Context) (*instancebackup.Settings, error) {
			return &instancebackup.Settings{RetentionDays: 7, Hour: 3, Storage: settings.StorageLocal}, nil
		}}
	if _, err := svc.Create(ctx, instancebackup.KindManual); err != nil {
		t.Fatal(err)
	}
	_ = plat.Close()
	files, _ := filepath.Glob(filepath.Join(srcDir, "instance-backups", "*.tar.gz.enc"))
	if len(files) != 1 {
		t.Fatalf("backups = %v", files)
	}
	env := func(key string) func(string) string {
		return func(k string) string {
			if k == "SECRET_KEY" {
				return key
			}
			return ""
		}
	}
	good := base64.StdEncoding.EncodeToString(master)
	dest := filepath.Join(t.TempDir(), "dados")

	var out bytes.Buffer
	for _, bad := range [][]string{nil, {"--force"}, {files[0], "outro"}} {
		if err := runRestore(ctx, bad, &out, env(good)); err == nil || !strings.Contains(err.Error(), "uso:") {
			t.Fatalf("%v deveria mostrar o uso: %v", bad, err)
		}
	}
	if err := runRestore(ctx, []string{files[0], "--data-dir", dest}, &out, env("")); err == nil || !strings.Contains(err.Error(), "SECRET_KEY") {
		t.Fatalf("sem chave: %v", err)
	}
	wrong := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01}, 32))
	if err := runRestore(ctx, []string{files[0], "--data-dir", dest}, &out, env(wrong)); err == nil {
		t.Fatal("a chave errada não pode restaurar")
	}
	if _, err := os.Stat(filepath.Join(dest, "platform.db")); err == nil {
		t.Fatal("a falha não pode deixar um platform.db pela metade")
	}

	// --data-dir antes ou depois do arquivo
	if err := runRestore(ctx, []string{"--data-dir", dest, files[0]}, &out, env(good)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "restaurado") {
		t.Fatalf("saída = %q", out.String())
	}
	plat2, err := platformdb.Open(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer plat2.Close()
	var v string
	if err := plat2.Read.QueryRow(`SELECT value FROM platform_settings WHERE key='marca'`).Scan(&v); err != nil || v != "ok" {
		t.Fatalf("dado restaurado = %q %v", v, err)
	}

	// já existe instalação: recusa sem --force e, com ele, guarda a anterior
	_ = plat2.Close()
	if err := runRestore(ctx, []string{files[0], "--data-dir", dest}, &out, env(good)); err == nil {
		t.Fatal("deveria recusar sobrescrever")
	}
	if err := runRestore(ctx, []string{files[0], "--data-dir", dest, "--force"}, &out, env(good)); err != nil {
		t.Fatal(err)
	}
	if old, _ := filepath.Glob(filepath.Join(dest, "platform.db.pre-restore-*")); len(old) != 1 {
		t.Fatalf("o banco anterior deveria ser guardado: %v", old)
	}
}
