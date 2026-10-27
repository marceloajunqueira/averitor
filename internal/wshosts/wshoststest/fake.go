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
}

// New cria um host falso com imagem do ambiente presente.
func New() *Fake {
	return &Fake{
		Started: map[string]docker.StartSpec{}, Running: map[string]bool{}, Files: map[string]map[string][]byte{},
		Backups: map[string]map[string]docker.BackupFile{}, DataDirs: map[string]bool{}, Images: map[string]bool{},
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

func (f *Fake) RemoveAllBackups(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Backups, id)
	return nil
}
