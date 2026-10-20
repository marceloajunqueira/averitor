package platform

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSlugValidation(t *testing.T) {
	d := openPlatform(t)
	ctx := context.Background()
	_, _ = d.Write.Exec(`INSERT INTO tenants (id, slug, name, state, created_at) VALUES ('t1','acme','Acme','active','x')`)
	s := &Slugs{DB: d, CentralHost: "central.exemplo.com"}

	for _, c := range []struct {
		in   string
		want error
		out  string
	}{
		{"nova-empresa", nil, "nova-empresa"},
		{"  Beta2 ", nil, "beta2"},
		{"abc", nil, "abc"},
		{strings.Repeat("a", 40), nil, strings.Repeat("a", 40)},
		{strings.Repeat("a", 41), ErrSlugInvalid, ""},
		{"ab", ErrSlugInvalid, ""},
		{"-abc", ErrSlugInvalid, ""},
		{"abc-", ErrSlugInvalid, ""},
		{"a_b_c", ErrSlugInvalid, ""},
		{"a.b.c", ErrSlugInvalid, ""},
		{"açaí", ErrSlugInvalid, ""},
		{"", ErrSlugInvalid, ""},
		{"www", ErrSlugReserved, ""},
		{"Admin", ErrSlugReserved, ""},
		{"api", ErrSlugReserved, ""},
		{"central", ErrSlugReserved, ""},
		{"acme", ErrSlugTaken, ""},
	} {
		got, err := s.Check(ctx, c.in, "")
		if !errors.Is(err, c.want) || got != c.out {
			t.Errorf("Check(%q) = %q, %v; quer %q, %v", c.in, got, err, c.out, c.want)
		}
	}
	// o próprio tenant pode manter o slug
	if _, err := s.Check(ctx, "acme", "t1"); err != nil {
		t.Errorf("o próprio slug: %v", err)
	}
}

func TestSlugReservationBlocksOthersUntilExpiry(t *testing.T) {
	d := openPlatform(t)
	ctx := context.Background()
	now := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	s := &Slugs{DB: d, Now: func() time.Time { return now }}
	if err := s.Reserve(ctx, "antigo", "t1", now.Add(30*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Check(ctx, "antigo", "t2"); !errors.Is(err, ErrSlugTaken) {
		t.Errorf("reservado para outro: %v", err)
	}
	if _, err := s.Check(ctx, "antigo", "t1"); err != nil {
		t.Errorf("o dono da reserva pode voltar: %v", err)
	}
	now = now.Add(31 * 24 * time.Hour)
	if _, err := s.Check(ctx, "antigo", "t2"); err != nil {
		t.Errorf("reserva vencida: %v", err)
	}
}
