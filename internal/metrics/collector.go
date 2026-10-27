// Package metrics coleta o consumo dos ambientes e do próprio servidor, guarda uma amostra por minuto e
// mantém o histórico dos últimos dias (padrão 7) no SQLite.
package metrics

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/settings"
)

// Stats é o consumo instantâneo de um ambiente (docker.Client.Stats).
type Stats = docker.Stats

// Collector amostra o consumo a cada tick do agendador (30 s) e grava no máximo uma amostra por minuto.
type Collector struct {
	DB       *db.DB
	Apps     *apps.Repo
	Settings *settings.Service
	Stats    func(ctx context.Context, appID string) (*Stats, error)
	Now      func() time.Time
	// ReadServer devolve a memória (RSS) e a CPU acumulada (ns) do processo do Averitor; padrão: /proc.
	ReadServer func() (rss uint64, cpuNanos uint64, err error)

	mu        sync.Mutex
	lastMin   map[string]string    // chave -> minuto da última amostra gravada
	lastCPU   map[string]cpuSample // chave -> última leitura de CPU acumulada
	lastPrune map[string]time.Time
}

type cpuSample struct {
	nanos uint64
	at    time.Time
}

func (c *Collector) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// millicores calcula o uso médio de CPU entre duas leituras acumuladas.
func (c *Collector) millicores(key string, nanos uint64, at time.Time) int64 {
	prev, ok := c.lastCPU[key]
	c.lastCPU[key] = cpuSample{nanos, at}
	if !ok || nanos < prev.nanos || !at.After(prev.at) {
		return 0
	}
	return int64(float64(nanos-prev.nanos) / at.Sub(prev.at).Seconds() / 1e6)
}

// Collect mede o servidor e cada ambiente ligado; falha em um ambiente não impede os demais.
func (c *Collector) Collect(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastMin == nil {
		c.lastMin, c.lastCPU = map[string]string{}, map[string]cpuSample{}
	}
	tenant, _ := orgctx.ID(ctx) // no multi-tenant a amostra do servidor e a poda valem por tenant (cada banco tem as suas)
	now := c.now().UTC()
	minute := now.Format("2006-01-02T15:04")
	ts := now.Format(time.RFC3339Nano)

	read := c.ReadServer
	if read == nil {
		read = readProc
	}
	if rss, cpu, err := read(); err == nil {
		m := c.millicores("server", cpu, now)
		if c.lastMin["server/"+tenant] != minute {
			c.lastMin["server/"+tenant] = minute
			if _, err := c.DB.Write.ExecContext(ctx, `INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes) VALUES (?, 'server', NULL, ?, ?, 0)`, ts, rss, m); err != nil {
				return err
			}
		}
	}

	orgs, err := c.orgs(ctx)
	if err != nil {
		return err
	}
	var firstErr error
	for _, org := range orgs {
		wss, err := c.Apps.Workspaces(ctx, org)
		if err != nil {
			return err
		}
		for _, ws := range wss {
			if ws.State != apps.StateRunning {
				delete(c.lastCPU, ws.ID)
				continue
			}
			st, err := c.Stats(ctx, ws.AppID)
			if err != nil {
				var down interface{ HostDown() bool }
				if errors.As(err, &down) && down.HostDown() {
					continue // host fora do ar: sem amostra, e a rodada dos outros hosts segue
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			m := c.millicores(ws.ID, st.CPUNanos, now)
			if c.lastMin[ws.ID] == minute {
				continue
			}
			c.lastMin[ws.ID] = minute
			if _, err := c.DB.Write.ExecContext(ctx, `INSERT INTO metrics_samples (ts, scope, workspace_id, mem_bytes, cpu_millis, disk_bytes) VALUES (?, 'workspace', ?, ?, ?, 0)`, ts, ws.ID, st.MemBytes, m); err != nil {
				return err
			}
		}
		if err := c.prune(ctx, tenant, org, now); err != nil {
			return err
		}
	}
	return firstErr
}

// prune apaga as amostras mais antigas que a retenção (no máximo uma vez por hora).
func (c *Collector) prune(ctx context.Context, tenant, orgID string, now time.Time) error {
	if now.Sub(c.lastPrune[tenant]) < time.Hour {
		return nil
	}
	st, err := c.Settings.Get(ctx, orgID)
	if err != nil {
		return err
	}
	cutoff := now.Add(-time.Duration(st.MetricsRetentionDays) * 24 * time.Hour).Format(time.RFC3339Nano)
	if _, err := c.DB.Write.ExecContext(ctx, `DELETE FROM metrics_samples WHERE ts < ?`, cutoff); err != nil {
		return err
	}
	if c.lastPrune == nil {
		c.lastPrune = map[string]time.Time{}
	}
	c.lastPrune[tenant] = now
	return nil
}

func (c *Collector) orgs(ctx context.Context) ([]string, error) {
	rows, err := c.DB.Read.QueryContext(ctx, `SELECT id FROM orgs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// readProc lê a memória residente e a CPU acumulada do próprio processo em /proc.
func readProc() (uint64, uint64, error) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, 0, err
	}
	var rss uint64
	for _, line := range strings.Split(string(status), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				kb, _ := strconv.ParseUint(f[1], 10, 64)
				rss = kb * 1024
			}
		}
	}
	stat, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return rss, 0, err
	}
	// o nome do processo (campo 2) pode ter espaços: os campos contados a partir de ")"
	s := string(stat)
	f := strings.Fields(s[strings.LastIndex(s, ")")+1:])
	if len(f) < 13 {
		return rss, 0, nil
	}
	ut, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	const tick = uint64(10_000_000) // 100 Hz em ns
	return rss, (ut + st) * tick, nil
}
