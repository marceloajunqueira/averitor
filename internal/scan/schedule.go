package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/orgctx"
)

// ErrMemoryLimit indica que o subprocesso de análise passou do teto de memória e foi encerrado.
var ErrMemoryLimit = errors.New("a análise passou do limite de memória")

// SubprocessRunner roda `averitor scan <dir>` como processo filho de vida curta, com teto de memória:
// o limite vai para o runtime do Go (GOMEMLIMIT) e um vigia encerra o processo se a memória residente passar do teto.
type SubprocessRunner struct {
	Exe      string   // padrão: o próprio executável
	Args     []string // padrão: ["scan"]; o diretório é acrescentado
	MemLimit int64    // bytes; padrão 256 MiB
	Timeout  time.Duration
	Poll     time.Duration
}

// Run implementa Runner.
func (r SubprocessRunner) Run(ctx context.Context, dir string) ([]Finding, error) {
	exe := r.Exe
	if exe == "" {
		var err error
		if exe, err = os.Executable(); err != nil {
			return nil, err
		}
	}
	args := r.Args
	if args == nil {
		args = []string{"scan"}
	}
	limit := r.MemLimit
	if limit <= 0 {
		limit = 256 << 20
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	poll := r.Poll
	if poll <= 0 {
		poll = 250 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, exe, append(append([]string{}, args...), dir)...)
	cmd.Env = append(os.Environ(), "GOMEMLIMIT="+strconv.FormatInt(limit*8/10, 10)+"B", "GOGC=50")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	killed := make(chan struct{})
	go func() {
		t := time.NewTicker(poll)
		defer t.Stop()
		for {
			select {
			case <-exited:
				return
			case <-t.C:
				if rss(cmd.Process.Pid) > uint64(limit) {
					_ = cmd.Process.Kill()
					close(killed)
					return
				}
			}
		}
	}()
	err := cmd.Wait()
	close(exited)
	select {
	case <-killed:
		return nil, ErrMemoryLimit
	default:
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String()))
	}
	var findings []Finding
	if err := json.Unmarshal(out.Bytes(), &findings); err != nil {
		return nil, fmt.Errorf("resposta inesperada da análise: %w", err)
	}
	return findings, nil
}

// rss lê a memória residente do processo em /proc (0 se indisponível).
func rss(pid int) uint64 {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				kb, _ := strconv.ParseUint(f[1], 10, 64)
				return kb * 1024
			}
		}
	}
	return 0
}

// Enqueue coloca o app na fila (sem repetir o que já espera); a fila processa um repositório por vez.
func (s *Service) Enqueue(orgID, appID, trigger string) {
	s.init()
	s.mu.Lock()
	if s.pending[appID] {
		s.mu.Unlock()
		return
	}
	s.pending[appID] = true
	s.mu.Unlock()
	select {
	case s.queue <- job{orgID, appID, trigger}:
	default:
		s.mu.Lock()
		delete(s.pending, appID)
		s.mu.Unlock()
	}
}

// Run é o trabalhador da fila: bloqueia até ctx terminar, analisando um repositório por vez.
func (s *Service) Run(ctx context.Context, onError func(job string, err error)) {
	s.init()
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-s.queue:
			err := s.Scan(orgctx.With(ctx, j.orgID), j.orgID, j.appID, j.trigger) // a análise acessa o banco do tenant
			s.mu.Lock()
			delete(s.pending, j.appID)
			s.mu.Unlock()
			if err != nil && onError != nil && ctx.Err() == nil {
				onError(j.appID, err)
			}
		}
	}
}

// Daily é a tarefa do agendador (a cada hora): enfileira os apps sem análise nas últimas 23 h, para que nenhum
// fique mais de 24 h sem ser analisado (SC-010).
func (s *Service) Daily(ctx context.Context) error {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT a.org_id, a.id FROM apps a
		WHERE a.repo_ref != '{}' AND COALESCE((SELECT MAX(scanned_at) FROM scan_results r WHERE r.app_id = a.id), '') < ?`,
		s.now().UTC().Add(-23*time.Hour).Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	defer rows.Close()
	type pair struct{ org, app string }
	var list []pair
	for rows.Next() {
		var p pair
		if err := rows.Scan(&p.org, &p.app); err != nil {
			return err
		}
		list = append(list, p)
	}
	for _, p := range list {
		s.Enqueue(p.org, p.app, TriggerDaily)
	}
	return rows.Err()
}

// EnqueueAll enfileira a análise de todos os apps da organização que já têm repositório e devolve quantos entraram.
func (s *Service) EnqueueAll(ctx context.Context, orgID, trigger string) (int, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT id FROM apps WHERE org_id = ? AND repo_ref != '{}' ORDER BY name`, orgID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		s.Enqueue(orgID, id, trigger)
	}
	return len(ids), nil
}
