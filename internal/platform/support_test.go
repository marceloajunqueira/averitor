package platform

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/platformdb"
)

func supportEnv(t *testing.T) (*Support, *time.Time) {
	t.Helper()
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plat.Close() })
	for id, state := range map[string]string{"t1": "active", "t2": "active", "susp": "suspended"} {
		if _, err := plat.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at) VALUES (?, ?, ?, ?, ?)`, id, id+"aaa", id, state, db.Now()); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 10, 21, 10, 0, 0, 0, time.UTC)
	return &Support{DB: plat, Now: func() time.Time { return now }}, &now
}

func TestSupportTicketIsSingleUseAndBoundToTheTenant(t *testing.T) {
	s, now := supportEnv(t)
	ctx := context.Background()
	id, ticket, exp, err := s.Start(ctx, "t1", "root@acme.com", "ajudar com o login")
	if err != nil || id == "" || ticket == "" || !exp.Equal(now.Add(4*time.Hour)) {
		t.Fatalf("Start = %q %q %v %v", id, ticket, exp, err)
	}
	if _, _, _, err := s.Redeem(ctx, "t2", ticket); !errors.Is(err, ErrSupportTicketInvalid) {
		t.Errorf("o ticket de t1 em t2 = %v", err)
	}
	sid, email, _, err := s.Redeem(ctx, "t1", ticket)
	if err != nil || sid != id || email != "root@acme.com" {
		t.Fatalf("Redeem = %q %q %v", sid, email, err)
	}
	if _, _, _, err := s.Redeem(ctx, "t1", ticket); !errors.Is(err, ErrSupportTicketInvalid) {
		t.Errorf("segundo uso do ticket = %v", err)
	}
	var stored string
	_ = s.DB.Read.QueryRow(`SELECT ticket_hash FROM support_sessions WHERE id = ?`, id).Scan(&stored)
	if stored == ticket || stored == "" {
		t.Error("o ticket não pode ser guardado em claro")
	}
}

func TestSupportTicketExpiresAfterTwoMinutes(t *testing.T) {
	s, now := supportEnv(t)
	ctx := context.Background()
	_, ticket, _, _ := s.Start(ctx, "t1", "root@acme.com", "x")
	*now = now.Add(121 * time.Second)
	if _, _, _, err := s.Redeem(ctx, "t1", ticket); !errors.Is(err, ErrSupportTicketInvalid) {
		t.Errorf("ticket vencido = %v", err)
	}
}

func TestSupportSessionExpiresByInactivityAndByTotalTime(t *testing.T) {
	s, now := supportEnv(t)
	ctx := context.Background()
	id, ticket, _, _ := s.Start(ctx, "t1", "root@acme.com", "x")
	if _, _, _, err := s.Redeem(ctx, "t1", ticket); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Alive(ctx, "t2", id); ok {
		t.Error("a sessão não vale em outro tenant")
	}
	// atividade a cada 20 minutos mantém a sessão viva até o limite de 4 horas
	for i := 0; i < 11; i++ {
		*now = now.Add(20 * time.Minute)
		if _, ok := s.Alive(ctx, "t1", id); !ok {
			t.Fatalf("a sessão ativa caiu após %d min", (i+1)*20)
		}
	}
	*now = now.Add(20 * time.Minute) // 4 h desde o início
	if _, ok := s.Alive(ctx, "t1", id); ok {
		t.Error("a sessão deveria vencer em 4 horas")
	}

	id2, ticket2, _, _ := s.Start(ctx, "t1", "root@acme.com", "y")
	_, _, _, _ = s.Redeem(ctx, "t1", ticket2)
	*now = now.Add(31 * time.Minute)
	if _, ok := s.Alive(ctx, "t1", id2); ok {
		t.Error("a sessão parada por 31 minutos deveria vencer")
	}
}

func TestSupportCanBeEndedAndOnlyStartsOnActiveTenants(t *testing.T) {
	s, _ := supportEnv(t)
	ctx := context.Background()
	if _, _, _, err := s.Start(ctx, "susp", "root@acme.com", "x"); !errors.Is(err, ErrSupportTenantState) {
		t.Errorf("tenant suspenso = %v", err)
	}
	if _, _, _, err := s.Start(ctx, "nao-existe", "root@acme.com", "x"); !errors.Is(err, ErrTenantNotFound) {
		t.Errorf("tenant inexistente = %v", err)
	}
	id, ticket, _, _ := s.Start(ctx, "t1", "root@acme.com", "x")
	_, _, _, _ = s.Redeem(ctx, "t1", ticket)
	tenant, err := s.End(ctx, id, "outro@acme.com")
	if err != nil || tenant != "t1" {
		t.Fatalf("End = %q %v", tenant, err)
	}
	if _, ok := s.Alive(ctx, "t1", id); ok {
		t.Error("a sessão encerrada não pode valer")
	}
	if _, err := s.End(ctx, id, "outro@acme.com"); err != nil {
		t.Errorf("encerrar de novo deve ser inofensivo: %v", err)
	}
}
