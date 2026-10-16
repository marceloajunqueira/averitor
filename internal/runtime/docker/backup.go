package docker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// backupTimeout é o prazo do contêiner auxiliar ao compactar ou restaurar: discos grandes demoram mais que os 5 minutos padrão.
const backupTimeout = 45 * time.Minute

var backupNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,80}\.tar\.gz$`)

// LocalBackupDir é a pasta dos backups do app vista pelo Averitor: /data/backups/{appId}.
func (c *Client) LocalBackupDir(appID string) string {
	return filepath.Join(c.cfg.DataDir, "backups", appID)
}

func (c *Client) backupBind() string {
	return filepath.Join(c.cfg.HostPath, "backups") + ":/b"
}

// BackupDataDir compacta /data/workspaces/{appId} em /data/backups/{appId}/{name} (tar.gz). O arquivo fica com o dono do
// Averitor, que o lista e apaga sem privilégios. Escreve num temporário e só renomeia no fim, então não sobra arquivo pela metade.
func (c *Client) BackupDataDir(ctx context.Context, appID, name string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if !backupNameRe.MatchString(name) {
		return fmt.Errorf("nome de backup inválido: %q", name)
	}
	if err := os.MkdirAll(c.LocalBackupDir(appID), 0o700); err != nil {
		return err
	}
	// tar sai com 1 quando um arquivo muda durante a leitura (ambiente ligado); só 2 ou mais é falha de verdade
	script := `set -eu
tmp="/b/$1/.$2.tmp"
rm -f "$tmp"
rc=0
nice -n 19 tar -czf "$tmp" -C "/w/$1" . || rc=$?
if [ "$rc" -gt 1 ]; then rm -f "$tmp"; exit "$rc"; fi
chown "$3:$4" "$tmp"
mv "$tmp" "/b/$1/$2"`
	cmd := []string{"sh", "-c", script, "_", appID, name, strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())}
	return c.reachable(ctx, c.runHelperWith(ctx, helperRun{
		cmd: cmd, caps: []string{"CHOWN", "DAC_OVERRIDE", "FOWNER"}, binds: []string{c.backupBind()}, timeout: backupTimeout,
	}))
}

// RestoreDataDir troca o diretório do app pelo conteúdo do backup. Extrai antes numa pasta temporária: se o arquivo
// estiver ruim, os dados atuais continuam intactos. O ambiente precisa estar desligado.
func (c *Client) RestoreDataDir(ctx context.Context, appID, name string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if !backupNameRe.MatchString(name) {
		return fmt.Errorf("nome de backup inválido: %q", name)
	}
	script := `set -eu
stage="/w/.restore-$1"
rm -rf "$stage"
mkdir "$stage"
if ! tar -xzpf "/b/$1/$2" -C "$stage" --numeric-owner; then rm -rf "$stage"; exit 1; fi
rm -rf "/w/$1"
mv "$stage" "/w/$1"
chown "$3:$3" "/w/$1"`
	cmd := []string{"sh", "-c", script, "_", appID, name, strconv.Itoa(c.cfg.UID)}
	return c.reachable(ctx, c.runHelperWith(ctx, helperRun{
		cmd: cmd, caps: []string{"CHOWN", "DAC_OVERRIDE", "FOWNER"}, binds: []string{c.backupBind()}, timeout: backupTimeout,
	}))
}
