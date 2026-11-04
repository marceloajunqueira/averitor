package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Kind diz o que uma cópia leva: a pasta de dados do app ou a pasta de backups dele.
type Kind string

const (
	// KindData é workspaces/{id}.
	KindData Kind = "data"
	// KindBackups é backups/{id}.
	KindBackups Kind = "backups"
)

// ParseKind aceita "data", "backups" ou vazio (= data); qualquer outro valor é erro.
func ParseKind(s string) (Kind, error) {
	switch Kind(s) {
	case "", KindData:
		return KindData, nil
	case KindBackups:
		return KindBackups, nil
	}
	return "", fmt.Errorf("tipo de cópia desconhecido: %q", s)
}

// base é a pasta, dentro do contêiner auxiliar, onde ficam as pastas dos apps desse tipo.
func (k Kind) base() string {
	if k == KindBackups {
		return "/b"
	}
	return "/w"
}

// binds devolve a montagem do auxiliar para o tipo; a pasta de backups é criada aqui para o Docker não criá-la como root.
func (c *Client) kindBinds(k Kind, ro bool) ([]string, error) {
	suffix := ""
	if ro {
		suffix = ":ro"
	}
	if k == KindBackups {
		if err := os.MkdirAll(c.workspaceBackupsRoot(), 0o700); err != nil {
			return nil, err
		}
		return []string{filepath.Join(c.cfg.HostPath, backupsDir, workspaceBackupsDir) + ":/b" + suffix}, nil
	}
	return []string{filepath.Join(c.cfg.HostPath, "workspaces") + ":/w" + suffix}, nil
}

// transferTimeout é o prazo do contêiner auxiliar ao copiar a pasta de um app: discos grandes demoram.
const transferTimeout = 4 * time.Hour

// Manifest descreve o conteúdo de uma pasta copiada (arquivos comuns e bytes), usado para conferir a cópia.
type Manifest struct {
	Files  int64  `json:"files"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// Counter conta, em um fluxo tar, os arquivos comuns e os bytes e calcula o sha256 do fluxo, sem guardar nada. Escreva nele os
// mesmos bytes que seguem para a cópia e chame Finish no fim.
type Counter struct {
	pw   *io.PipeWriter
	done chan struct{}
	hash interface {
		io.Writer
		Sum([]byte) []byte
	}
	files, bytes int64
	tarErr       error
	// OnBytes (opcional) recebe o total de bytes do fluxo copiados até agora.
	OnBytes func(n int64)
	n       int64
}

// NewCounter começa a contar um fluxo tar.
func NewCounter() *Counter {
	pr, pw := io.Pipe()
	c := &Counter{pw: pw, done: make(chan struct{}), hash: sha256.New()}
	go func() {
		defer close(c.done)
		tr := tar.NewReader(pr)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				_, _ = io.Copy(io.Discard, pr) // o preenchimento final do tar
				return
			}
			if err != nil {
				c.tarErr = err
				_, _ = io.Copy(io.Discard, pr)
				return
			}
			if h.Typeflag == tar.TypeReg {
				c.files++
				c.bytes += h.Size
			}
		}
	}()
	return c
}

// Write recebe os bytes do fluxo tar.
func (c *Counter) Write(p []byte) (int, error) {
	_, _ = c.hash.Write(p)
	c.n += int64(len(p))
	if c.OnBytes != nil {
		c.OnBytes(c.n)
	}
	return c.pw.Write(p)
}

// Finish encerra a contagem e devolve o manifesto; err é o erro do fluxo, se houve.
func (c *Counter) Finish(err error) (*Manifest, error) {
	_ = c.pw.CloseWithError(err)
	<-c.done
	if err != nil {
		return nil, err
	}
	if c.tarErr != nil {
		return nil, fmt.Errorf("fluxo tar inválido: %w", c.tarErr)
	}
	return &Manifest{Files: c.files, Bytes: c.bytes, SHA256: hex.EncodeToString(c.hash.Sum(nil))}, nil
}

// exportScript escreve a pasta do app como tar; sem a pasta (um app sem backups), escreve um tar vazio.
const exportScript = `if [ -d "$1/$2" ]; then exec tar -c -p --numeric-owner -C "$1/$2" .; else exec tar -c -T /dev/null; fi`

// ExportData escreve em w a pasta de dados (ou de backups, conforme kind) do app como um fluxo tar, lida por um contêiner auxiliar de vida curta (os arquivos
// pertencem ao uid do ambiente). O ambiente precisa estar desligado.
func (c *Client) ExportData(ctx context.Context, appID string, kind Kind, w io.Writer) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if _, err := ParseKind(string(kind)); err != nil {
		return err
	}
	binds, err := c.kindBinds(kind, true)
	if err != nil {
		return err
	}
	if c.cfg.HelperImage == "" {
		return errors.New("imagem do contêiner auxiliar não configurada")
	}
	if err := c.ensureImage(ctx, c.cfg.HelperImage); err != nil {
		return err
	}
	resp, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image: c.cfg.HelperImage, Entrypoint: []string{"sh"}, Cmd: []string{"-c", exportScript, "_", kind.base(), appID},
			User: "0", NetworkDisabled: true, AttachStdout: true, AttachStderr: true, Labels: map[string]string{"averitor.helper": "1"},
		},
		HostConfig: &container.HostConfig{
			Binds:          binds,
			CapDrop:        []string{"ALL"},
			CapAdd:         []string{"DAC_OVERRIDE", "DAC_READ_SEARCH", "FOWNER"},
			ReadonlyRootfs: true,
			SecurityOpt:    []string{"no-new-privileges"},
		},
	})
	if err != nil {
		return c.reachable(ctx, err)
	}
	defer func() {
		_, _ = c.cli.ContainerRemove(context.WithoutCancel(ctx), resp.ID, client.ContainerRemoveOptions{Force: true})
	}()
	att, err := c.cli.ContainerAttach(ctx, resp.ID, client.ContainerAttachOptions{Stream: true, Stdout: true, Stderr: true})
	if err != nil {
		return err
	}
	defer att.Close()
	if _, err := c.cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		return err
	}
	var errBuf bytes.Buffer
	if _, err := stdcopy.StdCopy(w, &limitedBuffer{b: &errBuf, max: 4 << 10}, att.Reader); err != nil {
		return err
	}
	return c.waitHelper(ctx, resp.ID, &errBuf)
}

// ImportData extrai o fluxo tar de r numa pasta de preparo (/data/workspaces/.import-{id}), sem tocar na pasta do app, e devolve
// o que de fato foi extraído (arquivos comuns e bytes), para a central conferir com o que saiu da origem. Se a extração falha,
// a pasta de preparo é apagada. CommitImport troca a pasta de preparo pela do app; DiscardImport a apaga.
func (c *Client) ImportData(ctx context.Context, appID string, kind Kind, r io.Reader) (*Manifest, error) {
	if err := checkID(appID); err != nil {
		return nil, err
	}
	if _, err := ParseKind(string(kind)); err != nil {
		return nil, err
	}
	binds, err := c.kindBinds(kind, false)
	if err != nil {
		return nil, err
	}
	const script = `set -eu
stage="$2/.import-$1"
rm -rf "$stage"
mkdir "$stage"
trap 'rm -rf "$stage"' EXIT
tar -x -p --numeric-owner -C "$stage"
# cada arquivo conta uma vez, mesmo com vários nomes (hard links), como o tar da origem os emite
single=$(find "$stage" -type f -links 1 -printf '%s\n' | awk '{n++; s+=$1} END {print n+0, s+0}')
multi=$(find "$stage" -type f -links +1 -printf '%i %s\n' | sort -u | awk '{n++; s+=$2} END {print n+0, s+0}')
echo "MANIFEST $(echo "$single $multi" | awk '{print $1+$3, $2+$4}')"
trap - EXIT`
	out, err := c.streamHelper(ctx, []string{"sh", "-c", script, "_", appID, kind.base()}, []string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID", "MKNOD", "SETGID", "SETUID"}, binds, r)
	if err != nil {
		return nil, err
	}
	got := parseManifestLine(out)
	return &got, nil
}

// CommitImport troca a pasta de preparo pela pasta do app (ou pela de backups); recusa se já há dados no destino.
func (c *Client) CommitImport(ctx context.Context, appID string, kind Kind) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if _, err := ParseKind(string(kind)); err != nil {
		return err
	}
	const script = `set -eu
base="$2"
stage="$base/.import-$1"
[ -d "$stage" ] || { echo "sem pasta de preparo" >&2; exit 5; }
if [ -e "$base/$1" ] && [ -n "$(ls -A "$base/$1" 2>/dev/null)" ]; then echo "o destino já tem dados" >&2; exit 4; fi
rm -rf "$base/$1"
mv "$stage" "$base/$1"
if [ "$base" = "/b" ]; then chown -R "$3:$4" "$base/$1"; chmod 700 "$base/$1"; else chown "$3:$3" "$base/$1"; fi`
	owner := []string{strconv.Itoa(c.cfg.UID), strconv.Itoa(c.cfg.UID)}
	var binds []string
	if kind == KindBackups { // os backups ficam com o dono do Averitor, que os lista e apaga sem privilégios
		owner = []string{strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())}
		bb, err := c.kindBinds(kind, false)
		if err != nil {
			return err
		}
		binds = bb
	}
	return c.reachable(ctx, c.runHelperWith(ctx, helperRun{
		cmd: append([]string{"sh", "-c", script, "_", appID, kind.base()}, owner...), caps: []string{"CHOWN", "DAC_OVERRIDE", "FOWNER"}, binds: backupOnly(binds, kind), timeout: 10 * time.Minute,
	}))
}

// backupOnly devolve as montagens extras do auxiliar: só os backups precisam de uma além da de dados, que sempre existe.
func backupOnly(binds []string, kind Kind) []string {
	if kind == KindBackups {
		return binds
	}
	return nil
}

// DiscardImport apaga a pasta de preparo (sem efeito se não existe).
func (c *Client) DiscardImport(ctx context.Context, appID string, kind Kind) error {
	if err := checkID(appID); err != nil {
		return err
	}
	if _, err := ParseKind(string(kind)); err != nil {
		return err
	}
	var binds []string
	if kind == KindBackups {
		bb, err := c.kindBinds(kind, false)
		if err != nil {
			return err
		}
		binds = bb
	}
	return c.reachable(ctx, c.runHelperWith(ctx, helperRun{
		cmd: []string{"rm", "-rf", kind.base() + "/.import-" + appID}, caps: []string{"DAC_OVERRIDE", "FOWNER"}, binds: binds,
	}))
}

// streamHelper roda um contêiner auxiliar com r na entrada padrão e devolve o começo da saída; o código de saída diferente de
// zero é erro, com o começo do stderr.
func (c *Client) streamHelper(ctx context.Context, cmd, caps, binds []string, r io.Reader) (string, error) {
	if c.cfg.HelperImage == "" {
		return "", errors.New("imagem do contêiner auxiliar não configurada")
	}
	if err := c.ensureImage(ctx, c.cfg.HelperImage); err != nil {
		return "", err
	}
	resp, err := c.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image: c.cfg.HelperImage, Entrypoint: cmd[:1], Cmd: cmd[1:], User: "0", NetworkDisabled: true,
			OpenStdin: true, StdinOnce: true, AttachStdin: true, AttachStdout: true, AttachStderr: true, Labels: map[string]string{"averitor.helper": "1"},
		},
		HostConfig: &container.HostConfig{
			Binds:          binds,
			CapDrop:        []string{"ALL"},
			CapAdd:         caps,
			ReadonlyRootfs: true,
			SecurityOpt:    []string{"no-new-privileges"},
		},
	})
	if err != nil {
		return "", c.reachable(ctx, err)
	}
	defer func() {
		_, _ = c.cli.ContainerRemove(context.WithoutCancel(ctx), resp.ID, client.ContainerRemoveOptions{Force: true})
	}()
	att, err := c.cli.ContainerAttach(ctx, resp.ID, client.ContainerAttachOptions{Stream: true, Stdin: true, Stdout: true, Stderr: true})
	if err != nil {
		return "", err
	}
	defer att.Close()
	if _, err := c.cli.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		return "", err
	}
	var out, errBuf bytes.Buffer
	outDone := make(chan error, 1)
	go func() {
		_, err := stdcopy.StdCopy(&limitedBuffer{b: &out, max: 4 << 10}, &limitedBuffer{b: &errBuf, max: 4 << 10}, att.Reader)
		outDone <- err
	}()
	_, copyErr := io.Copy(att.Conn, r)
	_ = att.CloseWrite()
	<-outDone
	if copyErr != nil {
		return "", copyErr
	}
	if err := c.waitHelper(ctx, resp.ID, &errBuf); err != nil {
		return "", err
	}
	return out.String(), nil
}

func parseManifestLine(s string) Manifest {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) == 3 && f[0] == "MANIFEST" {
			n, _ := strconv.ParseInt(f[1], 10, 64)
			b, _ := strconv.ParseInt(f[2], 10, 64)
			return Manifest{Files: n, Bytes: b}
		}
	}
	return Manifest{}
}

func (c *Client) waitHelper(ctx context.Context, id string, stderr *bytes.Buffer) error {
	waitCtx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	wait := c.cli.ContainerWait(waitCtx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case err := <-wait.Error:
		return err
	case st := <-wait.Result:
		if st.StatusCode != 0 {
			return fmt.Errorf("contêiner auxiliar terminou com código %d: %s", st.StatusCode, strings.TrimSpace(stderr.String()))
		}
	}
	return nil
}

// limitedBuffer guarda só o começo do que recebe (a saída de erro do auxiliar não pode crescer sem limite).
type limitedBuffer struct {
	b   *bytes.Buffer
	max int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := l.max - l.b.Len(); room > 0 {
		l.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
