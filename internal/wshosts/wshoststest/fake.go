// Package wshoststest tem um wshosts.HostRuntime em memória para os testes do agente, do cliente e da central.
package wshoststest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
)

// Fake imita o Docker de um host: ambientes, arquivos, backups e comandos, tudo em memória.
type Fake struct {
	mu       sync.Mutex
	Started  map[string]docker.StartSpec
	Running  map[string]bool
	Execs    []string
	Files    map[string]map[string][]byte // appId → nome → conteúdo (arquivos de run/{app})
	Backups  map[string]map[string]docker.BackupFile
	DataDirs map[string]bool
	Workdirs []string
	Images   map[string]bool
	Down     bool // o Docker está fora do ar
	StartErr error
	ExecFunc func(appID string, cmd []string, stdin []byte) (string, error)
	Info     docker.Status
	TTYs     []*TTY
	// Data guarda, por ambiente, o fluxo tar da pasta de dados (o que ExportData devolve e ImportData grava).
	Data   map[string][]byte
	Staged map[string][]byte // pasta de preparo da importação
	// BackupData e BackupStaged são o equivalente para a pasta de backups (kind=backups).
	BackupData    map[string][]byte
	BackupStaged  map[string][]byte
	WrongManifest bool  // ImportData devolve um manifesto que não confere
	ImportErr     error // se definido, ImportData falha depois de ler tudo
	ExportErr     error
	BlockExport   chan struct{} // se definido, ExportData espera ele abrir (imita uma cópia demorada)
}

// New cria um host falso com imagem do ambiente presente.
func New() *Fake {
	return &Fake{
		Started: map[string]docker.StartSpec{}, Running: map[string]bool{}, Files: map[string]map[string][]byte{},
		Backups: map[string]map[string]docker.BackupFile{}, DataDirs: map[string]bool{}, Images: map[string]bool{}, Data: map[string][]byte{}, BackupData: map[string][]byte{},
		Info: docker.Status{DockerVersion: "27.0", DockerID: "DOCKER-FAKE", Arch: "amd64", MemTotal: 16 << 30, MemAvailable: 12 << 30, DiskTotal: 200 << 30, DiskFree: 150 << 30},
	}
}

var _ wshosts.HostRuntime = (*Fake)(nil)

func (f *Fake) down() error {
	if f.Down {
		return &docker.UnavailableError{Err: errors.New("fora do ar")}
	}
	return nil
}

func (f *Fake) Ping(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.down()
}

func (f *Fake) Status(context.Context) (*docker.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.Info
	return &st, nil
}

func (f *Fake) Start(_ context.Context, s docker.StartSpec) (*docker.Started, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return nil, err
	}
	if f.StartErr != nil {
		return nil, f.StartErr
	}
	files := map[string][]byte{}
	for _, file := range s.Files {
		files[file.Name] = file.Data
	}
	f.Files[s.AppID] = files
	f.Started[s.AppID] = s
	f.Running[s.AppID] = true
	return &docker.Started{ContainerID: "ctr-" + s.AppID, Network: docker.NetworkName(s.AppID), Addr: docker.Addr(s.AppID)}, nil
}

func (f *Fake) Stop(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return err
	}
	delete(f.Running, id)
	delete(f.Files, id)
	return nil
}

func (f *Fake) Attach(context.Context, string) error { return f.Ping(nil) }

func (f *Fake) Reconcile(context.Context) ([]docker.Running, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return nil, err
	}
	var out []docker.Running
	for id := range f.Started {
		out = append(out, docker.Running{AppID: id, ContainerID: "ctr-" + id, Running: f.Running[id]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AppID < out[j].AppID })
	return out, nil
}

func (f *Fake) EnsureDataDir(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return err
	}
	f.DataDirs[id] = true
	return nil
}

func (f *Fake) PrepareWorkdir(_ context.Context, id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return err
	}
	f.Workdirs = append(f.Workdirs, id+"/"+name)
	return nil
}

func (f *Fake) RemoveDataDir(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return err
	}
	delete(f.DataDirs, id)
	delete(f.Data, id)
	return nil
}

func (f *Fake) ExecOutput(_ context.Context, id, _ string, cmd []string, stdin []byte) (string, error) {
	f.mu.Lock()
	fn := f.ExecFunc
	err := f.down()
	if err == nil {
		f.Execs = append(f.Execs, id+": "+strings.Join(cmd, " "))
	}
	f.mu.Unlock()
	if err != nil {
		return "", err
	}
	if fn != nil {
		return fn(id, cmd, stdin)
	}
	return "ok:" + strings.Join(cmd, " "), nil
}

// TTY é um terminal falso: o que se escreve volta como eco, e Resize é registrado.
type TTY struct {
	mu      sync.Mutex
	in      chan []byte
	closed  chan struct{}
	Resizes [][2]uint
	buf     []byte
}

func (t *TTY) Read(p []byte) (int, error) {
	if len(t.buf) == 0 {
		select {
		case b := <-t.in:
			t.buf = b
		case <-t.closed:
			return 0, io.EOF
		}
	}
	n := copy(p, t.buf)
	t.buf = t.buf[n:]
	return n, nil
}

func (t *TTY) Write(p []byte) (int, error) {
	select {
	case t.in <- append([]byte("eco:"), p...):
	case <-t.closed:
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}

func (t *TTY) Resize(_ context.Context, cols, rows uint) error {
	t.mu.Lock()
	t.Resizes = append(t.Resizes, [2]uint{cols, rows})
	t.mu.Unlock()
	return nil
}

// Resized devolve os tamanhos pedidos ao terminal.
func (t *TTY) Resized() [][2]uint {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([][2]uint(nil), t.Resizes...)
}

func (t *TTY) Close() error {
	select {
	case <-t.closed:
	default:
		close(t.closed)
	}
	return nil
}

// OpenedTTYs devolve os terminais abertos.
func (f *Fake) OpenedTTYs() []*TTY {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*TTY(nil), f.TTYs...)
}

func (f *Fake) OpenTTY(context.Context, string, []string, uint, uint) (wshosts.TTY, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return nil, err
	}
	t := &TTY{in: make(chan []byte, 16), closed: make(chan struct{})}
	f.TTYs = append(f.TTYs, t)
	return t, nil
}

func (f *Fake) Stats(_ context.Context, id string) (*docker.Stats, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.Running[id] {
		return nil, os.ErrNotExist
	}
	return &docker.Stats{MemBytes: 300 << 20, CPUNanos: 12345}, nil
}

func (f *Fake) DiskUsage(_ context.Context, id string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.Running[id] {
		return 0, os.ErrNotExist
	}
	return 42 << 20, nil
}

func (f *Fake) CheckImage(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return err
	}
	if !f.Images[ref] {
		return fmt.Errorf("imagem %s indisponível", ref)
	}
	return nil
}

func (f *Fake) RefreshImage(_ context.Context, ref string) (bool, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return false, false, err
	}
	return false, f.Images[ref], nil
}

func (f *Fake) BackupDataDir(_ context.Context, id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return err
	}
	if f.Backups[id] == nil {
		f.Backups[id] = map[string]docker.BackupFile{}
	}
	f.Backups[id][name] = docker.BackupFile{Name: name, Size: 1234, ModTime: time.Now()}
	return nil
}

func (f *Fake) RestoreDataDir(_ context.Context, id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.Backups[id][name]; !ok {
		return os.ErrNotExist
	}
	return f.down()
}

func (f *Fake) ListBackups(_ context.Context, id string) ([]docker.BackupFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return nil, err
	}
	var out []docker.BackupFile
	for _, b := range f.Backups[id] {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *Fake) StatBackup(_ context.Context, id, name string) (docker.BackupFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.Backups[id][name]
	if !ok {
		return docker.BackupFile{}, os.ErrNotExist
	}
	return b, nil
}

func (f *Fake) RemoveBackup(_ context.Context, id, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.Backups[id][name]; !ok {
		return os.ErrNotExist
	}
	delete(f.Backups[id], name)
	return nil
}

// OpenBackup devolve um conteúdo fixo derivado do nome (o fake não guarda os bytes dos backups).
func (f *Fake) OpenBackup(_ context.Context, id, name string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.Backups[id][name]; !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(strings.NewReader("fake-backup:" + name)), nil
}

func (f *Fake) WriteBackup(_ context.Context, id, name string, r io.Reader) error {
	n, err := io.Copy(io.Discard, r)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.down(); err != nil {
		return err
	}
	if f.Backups[id] == nil {
		f.Backups[id] = map[string]docker.BackupFile{}
	}
	f.Backups[id][name] = docker.BackupFile{Name: name, Size: n, ModTime: time.Now()}
	return nil
}

func (f *Fake) RemoveAllBackups(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Backups, id)
	delete(f.BackupData, id)
	return nil
}

var _ wshosts.Mover = (*Fake)(nil)

// ExportData escreve o fluxo tar guardado (em partes, para o progresso e o cancelamento terem o que observar).
func (f *Fake) ExportData(ctx context.Context, id string, kind docker.Kind, w io.Writer) error {
	f.mu.Lock()
	data, ok := f.Data[id]
	if kind == docker.KindBackups {
		data, ok = f.BackupData[id]
		if !ok { // app sem backups: um tar vazio, como o do contêiner auxiliar
			data, ok = make([]byte, 1024), true
		}
	}
	block, eerr := f.BlockExport, f.ExportErr
	f.mu.Unlock()
	if eerr != nil {
		return eerr
	}
	if !ok {
		return os.ErrNotExist
	}
	const chunk = 512
	for off := 0; off < len(data); off += chunk {
		if block != nil {
			select {
			case <-block:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := w.Write(data[off:min(off+chunk, len(data))]); err != nil {
			return err
		}
	}
	return nil
}

// ImportData lê o fluxo para a pasta de preparo; só CommitImport a torna a pasta do ambiente.
func (f *Fake) ImportData(_ context.Context, id string, kind docker.Kind, r io.Reader) (*docker.Manifest, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	c := docker.NewCounter()
	_, _ = c.Write(data)
	got, err := c.Finish(nil)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ImportErr != nil {
		return nil, f.ImportErr
	}
	if kind == docker.KindBackups {
		if f.BackupStaged == nil {
			f.BackupStaged = map[string][]byte{}
		}
		f.BackupStaged[id] = data
		return &docker.Manifest{Files: got.Files, Bytes: got.Bytes}, nil
	}
	if f.Staged == nil {
		f.Staged = map[string][]byte{}
	}
	f.Staged[id] = data
	if f.WrongManifest {
		return &docker.Manifest{Files: got.Files + 1, Bytes: got.Bytes}, nil
	}
	return &docker.Manifest{Files: got.Files, Bytes: got.Bytes}, nil
}

// CommitImport troca a pasta de preparo pela do ambiente; recusa se o ambiente já tem dados aqui.
func (f *Fake) CommitImport(_ context.Context, id string, kind docker.Kind) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if kind == docker.KindBackups {
		data, ok := f.BackupStaged[id]
		if !ok {
			return errors.New("sem pasta de preparo")
		}
		if len(f.BackupData[id]) > 0 {
			return errors.New("o destino já tem dados")
		}
		if f.BackupData == nil {
			f.BackupData = map[string][]byte{}
		}
		f.BackupData[id] = data
		delete(f.BackupStaged, id)
		return nil
	}
	data, ok := f.Staged[id]
	if !ok {
		return errors.New("sem pasta de preparo")
	}
	if len(f.Data[id]) > 0 {
		return errors.New("o destino já tem dados")
	}
	f.Data[id] = data
	f.DataDirs[id] = true
	delete(f.Staged, id)
	return nil
}

// DiscardImport apaga a pasta de preparo.
func (f *Fake) DiscardImport(_ context.Context, id string, kind docker.Kind) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if kind == docker.KindBackups {
		delete(f.BackupStaged, id)
		return nil
	}
	delete(f.Staged, id)
	return nil
}
