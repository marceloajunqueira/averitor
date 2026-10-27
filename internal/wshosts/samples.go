package wshosts

import (
	"context"
	"errors"
	"time"
)

// ErrBadHours: o histórico pede de 1 a 24 horas.
var ErrBadHours = errors.New("host.bad_hours")

// SampleRetention é quanto tempo as amostras ficam guardadas (a tela mostra 24 h; o resto é folga para análise).
const SampleRetention = 7 * 24 * time.Hour

// Sample é uma leitura de memória, disco e CPU de um servidor.
type Sample struct {
	At         string  `json:"ts"`
	MemUsed    int64   `json:"memUsed"`
	MemTotal   int64   `json:"memTotal"`
	DiskUsed   int64   `json:"diskUsed"`
	DiskTotal  int64   `json:"diskTotal"`
	CPUPercent float64 `json:"cpuPercent"`
}

// RecordSample grava a leitura atual do servidor (uma por verificação de saúde).
func (s *Store) RecordSample(ctx context.Context, h *Host) error {
	if h.MemTotal == 0 && h.DiskTotal == 0 {
		return nil
	}
	_, err := s.DB.Write.ExecContext(ctx,
		`INSERT OR REPLACE INTO host_samples (host_id, ts, mem_used, mem_total, disk_used, disk_total, cpu_percent) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		h.ID, s.now(), max(0, h.MemTotal-h.MemAvailable), h.MemTotal, usedDisk(h), h.DiskTotal, h.CPUPercent)
	return err
}

// Samples devolve as leituras das últimas `hours` horas (de 1 a 24), da mais antiga à mais nova.
func (s *Store) Samples(ctx context.Context, hostID string, hours int) ([]Sample, error) {
	if hours < 1 || hours > 24 {
		return nil, ErrBadHours
	}
	t := time.Now()
	if s.Now != nil {
		t = s.Now()
	}
	since := t.UTC().Add(-time.Duration(hours) * time.Hour).Format(time.RFC3339)
	rows, err := s.DB.Read.QueryContext(ctx,
		`SELECT ts, mem_used, mem_total, disk_used, disk_total, cpu_percent FROM host_samples WHERE host_id = ? AND ts >= ? ORDER BY ts`, hostID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sample{}
	for rows.Next() {
		var x Sample
		if err := rows.Scan(&x.At, &x.MemUsed, &x.MemTotal, &x.DiskUsed, &x.DiskTotal, &x.CPUPercent); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// PurgeSamples apaga as leituras anteriores ao limite e devolve quantas apagou.
func (s *Store) PurgeSamples(ctx context.Context, olderThan time.Time) (int64, error) {
	res, err := s.DB.Write.ExecContext(ctx, `DELETE FROM host_samples WHERE ts < ?`, olderThan.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PurgeOldSamples é o job diário: mantém só os últimos SampleRetention.
func (s *Store) PurgeOldSamples(ctx context.Context) error {
	t := time.Now()
	if s.Now != nil {
		t = s.Now()
	}
	_, err := s.PurgeSamples(ctx, t.Add(-SampleRetention))
	return err
}
