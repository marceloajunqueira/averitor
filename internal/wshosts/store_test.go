package wshosts

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/platformdb"
)

func newStore(t testing.TB) *Store {
	t.Helper()
	d, err := platformdb.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	now := time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)
	return &Store{DB: d, DefaultLimitPct: 90, Now: func() time.Time { return now }}
}

func TestLocalHostExistsOnDemandWithDefaults(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	for i := 0; i < 2; i++ { // idempotente
		if err := s.EnsureLocal(ctx); err != nil {
			t.Fatal(err)
		}
	}
	h, err := s.Get(ctx, LocalID)
	if err != nil || h.Kind != KindLocal || h.State != StateAvailable || h.MemLimitPct != 90 || h.DiskLimitPct != 90 || len(h.SecretEnc) != 0 {
		t.Fatalf("local = %+v %v", h, err)
	}
	if has, _ := s.HasRemote(ctx); has {
		t.Fatal("sem host remoto cadastrado")
	}
}

func TestStateTransitionsAndDisplay(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	_ = s.EnsureLocal(ctx)
	h := &Host{Name: "vps-1", Address: "https://a.example.com", SecretEnc: []byte("x")}
	if err := s.Create(ctx, h); err != nil || h.State != StateDisabled {
		t.Fatalf("Create = %v (%q)", err, h.State)
	}
	if err := s.Create(ctx, &Host{Name: "vps-1"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("nome repetido = %v", err)
	}
	if err := s.Create(ctx, &Host{Name: "x", MemLimitPct: 49}); !errors.Is(err, ErrLimitRange) {
		t.Fatalf("limite 49 = %v", err)
	}
	if err := s.Create(ctx, &Host{Name: "y", DiskLimitPct: 100}); !errors.Is(err, ErrLimitRange) {
		t.Fatalf("limite 100 = %v", err)
	}

	for _, to := range []string{StateAvailable, StateDraining, StateDisabled, StateAvailable} {
		if err := s.SetState(ctx, h.ID, to); err != nil {
			t.Fatalf("SetState %s = %v", to, err)
		}
	}
	if err := s.SetState(ctx, h.ID, "lost"); !errors.Is(err, ErrBadState) {
		t.Fatalf("perdido só por MarkLost: %v", err)
	}
	if err := s.SetState(ctx, LocalID, StateDraining); !errors.Is(err, ErrLocalFixed) {
		t.Fatalf("o local não pode esvaziar: %v", err)
	}
	if err := s.SetState(ctx, LocalID, StateDisabled); err != nil {
		t.Fatalf("o local pode ser desativado: %v", err)
	}
	if err := s.Update(ctx, LocalID, ptr("outro"), nil, nil, nil); !errors.Is(err, ErrLocalFixed) {
		t.Fatalf("o nome do local é fixo: %v", err)
	}
	m := 70
	if err := s.Update(ctx, LocalID, nil, nil, &m, nil); err != nil {
		t.Fatalf("limites do local: %v", err)
	}

	// indisponibilidade derivada: só depois do limiar de falhas
	for i := 1; i <= 3; i++ {
		became, err := s.RecordFailure(ctx, h.ID, "timeout", 3)
		if err != nil || became != (i == 3) {
			t.Fatalf("falha %d: became=%v err=%v", i, became, err)
		}
	}
	got, _ := s.Get(ctx, h.ID)
	if got.Display() != DisplayUnreachable || got.UnreachableSince == "" || got.LastError != "timeout" {
		t.Fatalf("depois de 3 falhas: %q %+v", got.Display(), got)
	}
	if err := s.RecordStatus(ctx, h.ID, StatusInfo{MemTotal: 8 << 30, DockerID: "D1"}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(ctx, h.ID)
	if got.Display() != StateAvailable || got.FailCount != 0 || got.MemTotal != 8<<30 || got.DockerID != "D1" {
		t.Fatalf("depois de responder: %+v", got)
	}
}

func TestLostIsIrreversibleAndKeepsTheRecord(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	_ = s.EnsureLocal(ctx)
	h := &Host{Name: "vps-2"}
	_ = s.Create(ctx, h)
	if _, err := s.DB.Write.ExecContext(ctx, `INSERT INTO host_placements (tenant_id, app_id, host_id, running, placed_at, updated_at) VALUES ('t', 'app1', ?, 1, 'x', 'x')`, h.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, h.ID); !errors.Is(err, ErrHasPlacements) {
		t.Fatalf("remover com ambientes = %v", err)
	}
	if err := s.MarkLost(ctx, h.ID, "disco morto"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx, h.ID)
	if got.Display() != StateLost || got.LostReason != "disco morto" || got.LostAt == "" {
		t.Fatalf("perdido = %+v", got)
	}
	var state string
	var running int
	_ = s.DB.Read.QueryRow(`SELECT state, running FROM host_placements WHERE app_id = 'app1'`).Scan(&state, &running)
	if state != "lost" || running != 0 {
		t.Fatalf("a colocação deveria ficar perdida: %s %d", state, running)
	}
	if err := s.SetState(ctx, h.ID, StateAvailable); !errors.Is(err, ErrIsLost) {
		t.Fatalf("perdido não volta: %v", err)
	}
	if err := s.MarkLost(ctx, LocalID, "x"); !errors.Is(err, ErrLocalFixed) {
		t.Fatalf("o local não pode ser perdido: %v", err)
	}
	if err := s.Delete(ctx, LocalID); !errors.Is(err, ErrLocalFixed) {
		t.Fatalf("o local não pode ser removido: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }
