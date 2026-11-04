package docker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	mounttypes "github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"

	"github.com/averitor/averitor/internal/providers"
)

// Backup e monitoramento dos apps publicados (spec 007): o Averitor acha os contêineres do app no Docker local, lê as montagens
// e usa um contêiner auxiliar efêmero (sem rede, volume em somente leitura ao copiar) para medir, copiar e restaurar os dados. O
// auxiliar é o mesmo dos backups de workspace; o proxy do Docker só precisa liberar CONTAINERS e POST.

const (
	// LabelPubBackup marca os auxiliares do backup de apps publicados, para a limpeza dos que sobraram de uma queda.
	LabelPubBackup = "averitor.pubbackup"
	// MeasureTimeout é o prazo da medição do tamanho de uma montagem.
	MeasureTimeout = 30 * time.Second
	pubTmpDir      = ".pubtmp"
	// pubHelperPrefix prefixa o nome dos auxiliares de backup de apps publicados.
	pubHelperPrefix = "averitor-pubbackup-"
)

var runIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ---------- contêineres e consumo ----------

// Containers lista os contêineres do Docker local (inclusive parados) que têm o rótulo "chave=valor" (providers.ContainerSource).
func (c *Client) Containers(ctx context.Context, label string) ([]providers.ContainerInfo, error) {
	list, err := c.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", label)})
	if err != nil {
		return nil, c.reachable(ctx, err)
	}
	out := make([]providers.ContainerInfo, 0, len(list.Items))
	for _, it := range list.Items {
		info := providers.ContainerInfo{ID: it.ID, Labels: it.Labels, Running: string(it.State) == "running"}
		if len(it.Names) > 0 {
			info.Name = strings.TrimPrefix(it.Names[0], "/")
		}
		info.Mounts = convertMounts(it.Mounts)
		out = append(out, info)
	}
	return out, nil
}

func convertMounts(in []container.MountPoint) []providers.Mount {
	out := make([]providers.Mount, 0, len(in))
	for _, m := range in {
		pm := providers.Mount{Destination: m.Destination, Name: m.Name, Source: m.Source, ReadOnly: !m.RW}
		switch m.Type {
		case mounttypes.TypeVolume:
			pm.Type = providers.MountVolume
		case mounttypes.TypeBind:
			pm.Type = providers.MountBind
		default:
			continue // tmpfs, npipe e afins não são dados persistentes
		}
		out = append(out, pm)
	}
	return out
}

// ContainerStats devolve a memória (sem cache de arquivos) e a CPU acumulada (ns) de um contêiner (providers.ContainerSource).
func (c *Client) ContainerStats(ctx context.Context, id string) (uint64, uint64, error) {
	if !containerIDRe.MatchString(id) {
		return 0, 0, errors.New("id de contêiner inválido")
	}
	st, err := c.statsOf(ctx, id)
	if err != nil {
		return 0, 0, c.reachable(ctx, err)
	}
	return st.MemBytes, st.CPUNanos, nil
}

var containerIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// ---------- pasta temporária ----------

// PublishedTmp cria a pasta temporária de uma execução de backup ou restauração (/data/backups/.pubtmp/{runID}) e devolve o caminho
// local e o do host; fica com o dono do Averitor e sem acesso aos outros.
func (c *Client) PublishedTmp(runID string) (local, host string, err error) {
	if !runIDRe.MatchString(runID) {
		return "", "", fmt.Errorf("id de execução inválido: %q", runID)
	}
	local = filepath.Join(c.cfg.DataDir, backupsDir, pubTmpDir, runID)
	if err := os.MkdirAll(local, 0o700); err != nil {
		return "", "", err
	}
	return local, filepath.Join(c.cfg.HostPath, backupsDir, pubTmpDir, runID), nil
}

// RemovePublishedTmp apaga a pasta temporária da execução.
func (c *Client) RemovePublishedTmp(runID string) error {
	if !runIDRe.MatchString(runID) {
		return fmt.Errorf("id de execução inválido: %q", runID)
	}
	return os.RemoveAll(filepath.Join(c.cfg.DataDir, backupsDir, pubTmpDir, runID))
}

// PurgeStalePublishedTmp apaga as pastas temporárias mais velhas que maxAge (execuções interrompidas por queda do Averitor).
func (c *Client) PurgeStalePublishedTmp(maxAge time.Duration, now time.Time) error {
	root := filepath.Join(c.cfg.DataDir, backupsDir, pubTmpDir)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || now.Sub(info.ModTime()) < maxAge {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// RemoveOrphanHelpers remove os auxiliares de backup de apps publicados que sobraram (o Averitor caiu no meio de uma cópia).
func (c *Client) RemoveOrphanHelpers(ctx context.Context) error {
	list, err := c.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", LabelPubBackup)})
	if err != nil {
		return c.reachable(ctx, err)
	}
	var first error
	for _, it := range list.Items {
		if _, err := c.cli.ContainerRemove(ctx, it.ID, client.ContainerRemoveOptions{Force: true}); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// ---------- montagens ----------

// ErrMountForbidden indica uma montagem que o Averitor se recusa a ler ou gravar.
var ErrMountForbidden = errors.New("montagem não permitida para backup")

// forbiddenSources são caminhos do servidor que nunca entram num backup nem numa restauração.
var forbiddenSources = []string{"/proc", "/sys", "/dev", "/run", "/var/run", "/boot", "/etc"}

// mountSpec devolve a origem do contêiner auxiliar (nome do volume ou caminho do host) depois de validar a montagem.
func (c *Client) mountSpec(m providers.Mount) (string, error) {
	if !providers.ValidMountPath(m.Destination) {
		return "", fmt.Errorf("%w: caminho de montagem inválido", ErrMountForbidden)
	}
	switch m.Type {
	case providers.MountVolume:
		if !providers.ValidVolumeName(m.Name) {
			return "", fmt.Errorf("%w: nome de volume inválido", ErrMountForbidden)
		}
		return m.Name, nil
	case providers.MountBind:
		return checkBindSource(m.Source, c.cfg.HostPath)
	}
	return "", fmt.Errorf("%w: tipo %q", ErrMountForbidden, m.Type)
}

// checkBindSource aceita só caminhos absolutos e normalizados, fora da raiz, de pastas do sistema e da pasta de dados do próprio Averitor.
func checkBindSource(src, averitorData string) (string, error) {
	if !filepath.IsAbs(src) || filepath.Clean(src) != src || strings.ContainsAny(src, ":\x00") {
		return "", fmt.Errorf("%w: caminho de origem inválido", ErrMountForbidden)
	}
	if src == "/" {
		return "", fmt.Errorf("%w: raiz do servidor", ErrMountForbidden)
	}
	for _, bad := range forbiddenSources {
		if src == bad || strings.HasPrefix(src, bad+"/") {
			return "", fmt.Errorf("%w: %s", ErrMountForbidden, bad)
		}
	}
	if averitorData != "" {
		d := filepath.Clean(averitorData)
		if src == d || strings.HasPrefix(src, d+"/") || strings.HasPrefix(d, src+"/") {
			return "", fmt.Errorf("%w: dados do próprio Averitor", ErrMountForbidden)
		}
	}
	return src, nil
}

// Os três scripts recebem os diretórios por argumento ($1 = montagem, $2 = pasta temporária) para o teste rodá-los com pastas locais.
const (
	measureScript = `set -eu
v="$1"; out="$2"; idx="$3"
du -sk -x "$v" | { read -r kb _; echo "$kb"; } > "$out/.size.$idx.tmp"
mv "$out/.size.$idx.tmp" "$out/size.$idx"`

	// tar sai com 1 quando um arquivo muda durante a leitura (app ligado); só 2 ou mais é falha de verdade.
	dumpScript = `set -eu
v="$1"; out="$2"; idx="$3"; uid="$4"; gid="$5"
if [ -e "$v" ] && [ ! -d "$v" ]; then : > "$out/$idx.skip"; exit 0; fi
tmp="$out/.$idx.tar.tmp"
rm -f "$tmp"
rc=0
nice -n 19 tar -cf "$tmp" --numeric-owner -C "$v" . || rc=$?
if [ "$rc" -gt 1 ]; then rm -f "$tmp"; exit "$rc"; fi
chown "$uid:$gid" "$tmp"
mv "$tmp" "$out/$idx.tar"`

	// Extrai antes numa pasta temporária dentro do volume; se o arquivo estiver ruim, o conteúdo atual continua intacto. Só depois troca.
	loadScript = `set -eu
v="$1"; in="$2"; idx="$3"
stage="$v/.avrestore-$idx"
rm -rf "$stage"
mkdir "$stage"
if ! tar -xpf "$in/$idx.tar" -C "$stage" --numeric-owner; then rm -rf "$stage"; exit 1; fi
find "$v" -mindepth 1 -maxdepth 1 ! -name ".avrestore-$idx" -exec rm -rf {} +
find "$stage" -mindepth 1 -maxdepth 1 -exec mv {} "$v"/ \;
rmdir "$stage"`
)

func scriptCmd(script string, args ...string) []string {
	return append([]string{"sh", "-c", script, "_"}, args...)
}

func (c *Client) pubHelper(ctx context.Context, runID string, idx int, cmd []string, binds []string, timeout time.Duration, caps []string) error {
	return c.reachable(ctx, c.runHelperWith(ctx, helperRun{
		cmd: cmd, caps: caps, binds: binds, timeout: timeout,
		name:   fmt.Sprintf("%s%s-%d-%d", pubHelperPrefix, runID, idx, time.Now().UnixNano()%1_000_000),
		labels: map[string]string{LabelPubBackup: "1"},
	}))
}

// MeasureMount devolve o tamanho (bytes) dos dados de uma montagem do app publicado.
func (c *Client) MeasureMount(ctx context.Context, runID string, idx int, m providers.Mount) (int64, error) {
	src, err := c.mountSpec(m)
	if err != nil {
		return 0, err
	}
	local, host, err := c.PublishedTmp(runID)
	if err != nil {
		return 0, err
	}
	err = c.pubHelper(ctx, runID, idx, scriptCmd(measureScript, "/v", "/out", strconv.Itoa(idx)),
		[]string{src + ":/v:ro", host + ":/out"}, MeasureTimeout, []string{"DAC_OVERRIDE", "DAC_READ_SEARCH"})
	if err != nil {
		return 0, err
	}
	b, err := os.ReadFile(filepath.Join(local, fmt.Sprintf("size.%d", idx)))
	if err != nil {
		return 0, err
	}
	return parseKB(string(b))
}

func parseKB(s string) (int64, error) {
	kb, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || kb < 0 {
		return 0, fmt.Errorf("medição inválida: %q", strings.TrimSpace(s))
	}
	return kb << 10, nil
}

// ErrNotDirectory indica uma montagem que não é pasta (arquivo único montado no app): não entra no backup dos dados.
var ErrNotDirectory = errors.New("a montagem não é uma pasta")

// DumpMount compacta os dados de uma montagem (somente leitura) em {pasta temporária}/{idx}.tar, com o dono do Averitor.
// Devolve ErrNotDirectory se a origem é um arquivo.
func (c *Client) DumpMount(ctx context.Context, runID string, idx int, m providers.Mount) error {
	src, err := c.mountSpec(m)
	if err != nil {
		return err
	}
	local, host, err := c.PublishedTmp(runID)
	if err != nil {
		return err
	}
	err = c.pubHelper(ctx, runID, idx, scriptCmd(dumpScript, "/v", "/out", strconv.Itoa(idx), strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())),
		[]string{src + ":/v:ro", host + ":/out"}, backupTimeout, []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "DAC_READ_SEARCH"})
	if err != nil {
		return err
	}
	if _, serr := os.Stat(filepath.Join(local, fmt.Sprintf("%d.skip", idx))); serr == nil {
		return ErrNotDirectory
	}
	return nil
}

// LoadMount troca o conteúdo de uma montagem pelo de {pasta temporária}/{idx}.tar. Extrai antes numa pasta temporária dentro do volume:
// se o arquivo estiver ruim, os dados atuais continuam intactos. O app precisa estar parado.
func (c *Client) LoadMount(ctx context.Context, runID string, idx int, m providers.Mount) error {
	if m.ReadOnly {
		return fmt.Errorf("%w: montagem somente leitura", ErrMountForbidden)
	}
	src, err := c.mountSpec(m)
	if err != nil {
		return err
	}
	_, host, err := c.PublishedTmp(runID)
	if err != nil {
		return err
	}
	return c.pubHelper(ctx, runID, idx, scriptCmd(loadScript, "/v", "/in", strconv.Itoa(idx)),
		[]string{src + ":/v", host + ":/in:ro"}, backupTimeout, []string{"CHOWN", "DAC_OVERRIDE", "DAC_READ_SEARCH", "FOWNER", "FSETID", "MKNOD"})
}
