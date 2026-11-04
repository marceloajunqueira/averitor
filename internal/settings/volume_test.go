package settings

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestVolumeLimitsDefaultAndPersistence(t *testing.T) {
	s, org := newSvc(t)
	ctx := context.Background()
	got, err := s.VolumeLimits(ctx, org)
	if err != nil || got.DefaultBytes != 5<<30 || got.Contact != "" {
		t.Fatalf("padrão = %+v, %v", got, err)
	}
	if _, err := s.SaveVolumeLimits(ctx, org, VolumeLimits{DefaultBytes: 10 << 30, Contact: "ti@empresa.com"}); err != nil {
		t.Fatal(err)
	}
	// o PUT /settings regrava o JSON geral inteiro e não pode apagar o limite
	if _, err := s.Save(ctx, org, Settings{MaxRunning: 3}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.VolumeLimits(ctx, org)
	if got.DefaultBytes != 10<<30 || got.Contact != "ti@empresa.com" {
		t.Fatalf("limite perdido: %+v", got)
	}
}

func TestVolumeLimitsValidation(t *testing.T) {
	s, org := newSvc(t)
	ctx := context.Background()
	for _, in := range []VolumeLimits{
		{DefaultBytes: 50 << 20},
		{DefaultBytes: 3 << 40},
		{DefaultBytes: 1 << 30, Contact: strings.Repeat("é", 201)},
	} {
		_, err := s.SaveVolumeLimits(ctx, org, in)
		var fe *FieldError
		if !errors.As(err, &fe) || !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v deveria ser recusado: %v", in, err)
		}
	}
	if _, err := s.SaveVolumeLimits(ctx, org, VolumeLimits{DefaultBytes: 100 << 20, Contact: strings.Repeat("é", 200)}); err != nil {
		t.Fatalf("limites da faixa deveriam passar: %v", err)
	}
	if _, err := s.SaveVolumeLimits(ctx, org, VolumeLimits{DefaultBytes: 2 << 40}); err != nil {
		t.Fatalf("2 TB deveria passar: %v", err)
	}
}

func TestBackupLayoutPerDestination(t *testing.T) {
	s, org := newSvc(t)
	ctx := context.Background()
	m, err := s.BackupLayout(ctx, org)
	if err != nil || len(m) != 0 {
		t.Fatalf("inicial = %v, %v", m, err)
	}
	if err := s.SetBackupLayout(ctx, org, LayoutStandard, LayoutV2); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBackupLayout(ctx, org, "conn-1", LayoutV1); err != nil {
		t.Fatal(err)
	}
	m, _ = s.BackupLayout(ctx, org)
	if m[LayoutStandard] != LayoutV2 || m["conn-1"] != LayoutV1 {
		t.Fatalf("mapa = %v", m)
	}
	if err := s.SetBackupLayout(ctx, org, "", LayoutV2); err == nil {
		t.Fatal("destino vazio deveria ser recusado")
	}
	if err := s.SetBackupLayout(ctx, org, "x", "v9"); err == nil {
		t.Fatal("versão inválida deveria ser recusada")
	}
	// o PUT /settings não apaga o layout
	_, _ = s.Save(ctx, org, Settings{})
	m, _ = s.BackupLayout(ctx, org)
	if m[LayoutStandard] != LayoutV2 {
		t.Fatalf("layout perdido: %v", m)
	}
}
