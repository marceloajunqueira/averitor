package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// backupTimeout é o prazo do contêiner auxiliar ao compactar ou restaurar: discos grandes demoram mais que os 5 minutos padrão.
const backupTimeout = 45 * time.Minute

var backupNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,80}\.tar\.gz$`)

// Layout local dos backups (spec 007): /data/backups/workspaces/{appId} guarda os backups dos ambientes de edição e
// /data/backups/apps/{appId}, os dos apps publicados. O backup do próprio Averitor fica fora (instance-backups).
const (
	backupsDir          = "backups"
	workspaceBackupsDir = "workspaces"
	publishedBackupsDir = "apps"
)

// workspaceBackupsRoot é a pasta dos backups dos ambientes de edição vista pelo Averitor: /data/backups/workspaces.
func (c *Client) workspaceBackupsRoot() string {
	return filepath.Join(c.cfg.DataDir, backupsDir, workspaceBackupsDir)
}

// LocalBackupDir é a pasta dos backups do ambiente de edição vista pelo Averitor: /data/backups/workspaces/{appId}.
func (c *Client) LocalBackupDir(appID string) string {
	return filepath.Join(c.workspaceBackupsRoot(), appID)
}

// LocalPublishedBackupDir é a pasta dos backups do app publicado: /data/backups/apps/{appId}.
func (c *Client) LocalPublishedBackupDir(appID string) string {
	return filepath.Join(c.cfg.DataDir, backupsDir, publishedBackupsDir, appID)
}

// backupBind monta, no contêiner auxiliar, a pasta dos backups dos ambientes (/b/{appId}).
func (c *Client) backupBind() string {
	return filepath.Join(c.cfg.HostPath, backupsDir, workspaceBackupsDir) + ":/b"
}

// MigrateLocalLayout leva as pastas dos backups dos ambientes do layout antigo (/data/backups/{appId}) para /data/backups/workspaces/{appId}.
// É idempotente: o que já está no lugar novo não é tocado; se as duas pastas existem, o antigo é mantido e o erro avisa. Devolve quantas
// pastas mudou de lugar.
func (c *Client) MigrateLocalLayout() (int, error) {
	root := filepath.Join(c.cfg.DataDir, backupsDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	moved := 0
	var first error
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || !idPattern.MatchString(name) || name == workspaceBackupsDir || name == publishedBackupsDir {
			continue
		}
		if err := os.MkdirAll(c.workspaceBackupsRoot(), 0o700); err != nil {
			return moved, err
		}
		to := filepath.Join(c.workspaceBackupsRoot(), name)
		if _, err := os.Lstat(to); err == nil {
			if first == nil {
				first = fmt.Errorf("os backups de %s existem nos dois lugares; o antigo foi mantido", name)
			}
			continue
		}
		if err := os.Rename(filepath.Join(root, name), to); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		moved++
	}
	return moved, first
}

// backupExcludes são caminhos (a partir da raiz da pasta do app) que o backup não leva: caches e perfis do navegador que o
// ambiente recria sozinho. Ficam de fora de propósito as conversas dos agentes (.copilot, .local/share/opencode, extensões e
// estado do code-server) e os programas do averitor-apt (.local/apt), que não se recriam sem trabalho ou perda.
var backupExcludes = []string{
	"./.cache",
	"./.config/chromium",
	"./.config/chromium-headless",
	"./.local/share/code-server/User/History",
}

// backupTarArgs devolve os argumentos de exclusão do tar, prontos para o script (os caminhos são fixos e sem espaços).
func backupTarArgs() string {
	args := "--anchored"
	for _, e := range backupExcludes {
		args += " --exclude=" + e
	}
	return args
}

// BackupDataDir compacta /data/workspaces/{appId} (menos backupExcludes) em /data/backups/{appId}/{name} (tar.gz). O arquivo fica com o dono do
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
nice -n 19 tar -czf "$tmp" ` + backupTarArgs() + ` -C "/w/$1" . || rc=$?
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

// BackupFile descreve um arquivo da pasta de backups do app.
type BackupFile struct {
	Name    string
	Size    int64
	ModTime time.Time
}

// ErrBackupNotFound indica que o backup (ou a pasta de backups do app) não existe.
var ErrBackupNotFound = os.ErrNotExist

// backupEntryRe aceita os backups e os temporários (.nome.tmp) que o script de backup cria e que ListBackups devolve.
var backupEntryRe = regexp.MustCompile(`^\.?[A-Za-z0-9][A-Za-z0-9._-]{0,90}$`)

// ListBackups lista os arquivos da pasta de backups do app (inclusive temporários esquecidos, para a limpeza); sem pasta, vazio.
func (c *Client) ListBackups(_ context.Context, appID string) ([]BackupFile, error) {
	if err := checkID(appID); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(c.LocalBackupDir(appID))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]BackupFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, BackupFile{Name: e.Name(), Size: fi.Size(), ModTime: fi.ModTime()})
	}
	return out, nil
}

// StatBackup devolve o tamanho de um backup; ErrBackupNotFound se não existe.
func (c *Client) StatBackup(_ context.Context, appID, name string) (BackupFile, error) {
	if err := checkID(appID); err != nil {
		return BackupFile{}, err
	}
	if !backupEntryRe.MatchString(name) {
		return BackupFile{}, fmt.Errorf("nome de backup inválido: %q", name)
	}
	fi, err := os.Stat(filepath.Join(c.LocalBackupDir(appID), name))
	if err != nil {
		return BackupFile{}, err
	}
	return BackupFile{Name: name, Size: fi.Size(), ModTime: fi.ModTime()}, nil
}

// RemoveBackup apaga um arquivo de backup (ou temporário); ErrBackupNotFound se não existe.
func (c *Client) RemoveBackup(_ context.Context, appID, name string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if !backupEntryRe.MatchString(name) {
		return fmt.Errorf("nome de backup inválido: %q", name)
	}
	return os.Remove(filepath.Join(c.LocalBackupDir(appID), name))
}

// OpenBackup abre o arquivo do backup para leitura (envio ao destino externo); ErrBackupNotFound se não existe.
func (c *Client) OpenBackup(_ context.Context, appID, name string) (io.ReadCloser, error) {
	if err := checkID(appID); err != nil {
		return nil, err
	}
	if !backupNameRe.MatchString(name) {
		return nil, fmt.Errorf("nome de backup inválido: %q", name)
	}
	return os.Open(filepath.Join(c.LocalBackupDir(appID), name))
}

// WriteBackup grava o backup vindo do destino externo (para restaurar). Escreve num temporário e só renomeia no fim,
// então um fluxo cortado não deixa um backup pela metade.
func (c *Client) WriteBackup(_ context.Context, appID, name string, r io.Reader) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if !backupNameRe.MatchString(name) {
		return fmt.Errorf("nome de backup inválido: %q", name)
	}
	dir := c.LocalBackupDir(appID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+name+".tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, name))
}

// RemoveAllBackups apaga a pasta de backups do app.
func (c *Client) RemoveAllBackups(_ context.Context, appID string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	return os.RemoveAll(c.LocalBackupDir(appID))
}
