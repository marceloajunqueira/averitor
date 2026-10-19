package settings

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/db/dbtest"
)

func newSvc(t *testing.T) (*Service, string) {
	t.Helper()
	d := dbtest.Open(t)
	return New(d), dbtest.SeedOrg(t, d)
}

func TestDefaultsFromSpec(t *testing.T) {
	s, org := newSvc(t)
	v, err := s.Get(context.Background(), org)
	if err != nil {
		t.Fatal(err)
	}
	if v.TTLMinutes != 240 || v.WindowIdleMinutes != 60 || v.GraceMinutes != 5 || v.MaxRunning != 20 ||
		v.AuditRetentionMonths != 12 || v.MetricsRetentionDays != 7 {
		t.Fatalf("padrões incorretos: %+v", v)
	}
}

func TestSaveFillsZeroWithDefaults(t *testing.T) {
	s, org := newSvc(t)
	v, err := s.Save(context.Background(), org, Settings{MaxRunning: 5})
	if err != nil {
		t.Fatal(err)
	}
	if v.MaxRunning != 5 || v.TTLMinutes != 240 {
		t.Fatalf("view = %+v", v)
	}
	got, _ := s.Get(context.Background(), org)
	if got.MaxRunning != 5 {
		t.Fatalf("não gravou: %+v", got)
	}
}

func TestRejectsNegativeValuesAndReportsTheField(t *testing.T) {
	s, org := newSvc(t)
	_, err := s.Save(context.Background(), org, Settings{TTLMinutes: -1})
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "ttlMinutes" || !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestLegacyAllowedDomains(t *testing.T) {
	s, org := newSvc(t)
	ctx := context.Background()
	if got, err := s.LegacyAllowedDomains(ctx, org); err != nil || got != nil {
		t.Fatalf("sem registro: %v %v", got, err)
	}
	if err := s.store(ctx, org, keyGeneral, []byte(`{"allowedEmailDomains":["acme.com"],"maxRunning":3}`)); err != nil {
		t.Fatal(err)
	}
	got, err := s.LegacyAllowedDomains(ctx, org)
	if err != nil || len(got) != 1 || got[0] != "acme.com" {
		t.Fatalf("legado: %v %v", got, err)
	}
	if v, _ := s.Get(ctx, org); v.MaxRunning != 3 {
		t.Fatalf("campos antigos desconhecidos devem ser ignorados: %+v", v)
	}
}

func TestPublicationDefaultsAndRanges(t *testing.T) {
	s, org := newSvc(t)
	ctx := context.Background()
	v, err := s.Get(ctx, org)
	if err != nil {
		t.Fatal(err)
	}
	if v.AppSessionHours != 8 || v.RevocationMinutes != 5 || v.PublicationLogRetentionDays != 30 ||
		v.PublicationLogMaxKB != 256 || v.PublicationsPerApp != 50 || v.AppLoginConnectionID != "" {
		t.Fatalf("padrões da gestão da publicação: %+v", v)
	}
	for field, in := range map[string]Settings{
		"appSessionHours":             {AppSessionHours: 73},
		"revocationMinutes":           {RevocationMinutes: 16},
		"publicationLogRetentionDays": {PublicationLogRetentionDays: 6},
		"publicationLogMaxKB":         {PublicationLogMaxKB: 2000},
		"publicationsPerApp":          {PublicationsPerApp: 9},
	} {
		_, err := s.Save(ctx, org, in)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != field {
			t.Fatalf("%s: err = %v", field, err)
		}
	}
}

func TestBackupDefaultsAndRanges(t *testing.T) {
	s, org := newSvc(t)
	ctx := context.Background()
	if v, _ := s.Get(ctx, org); v.BackupRetentionDays != 7 || v.BackupHour != 3 {
		t.Fatalf("padrões do backup: %+v", v)
	}
	in := Defaults()
	in.BackupRetentionDays = 0 // desligado
	if v, err := s.Save(ctx, org, in); err != nil || v.BackupRetentionDays != 0 {
		t.Fatalf("backup desligado = %+v %v", v, err)
	}
	for field, mod := range map[string]func(*Settings){
		"backupRetentionDays": func(v *Settings) { v.BackupRetentionDays = 366 },
		"backupHour":          func(v *Settings) { v.BackupHour = 24 },
	} {
		in := Defaults()
		mod(&in)
		_, err := s.Save(ctx, org, in)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != field {
			t.Fatalf("%s: err = %v", field, err)
		}
	}
}

func TestLanguageDefaultsAndValidation(t *testing.T) {
	s, org := newSvc(t)
	if v, _ := s.Get(context.Background(), org); v.Language != "pt-BR" {
		t.Fatalf("padrão = %q", v.Language)
	}
	// JSON antigo, sem o campo, vale pt-BR.
	if err := s.store(context.Background(), org, keyGeneral, []byte(`{"maxRunning":5}`)); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Get(context.Background(), org); v.Language != "pt-BR" || v.MaxRunning != 5 {
		t.Fatalf("legado = %+v", v)
	}
	if v, err := s.Save(context.Background(), org, Settings{Language: "en-US"}); err != nil || v.Language != "en-US" {
		t.Fatalf("en-US = %+v %v", v, err)
	}
	_, err := s.Save(context.Background(), org, Settings{Language: "fr-FR"})
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "language" || !errors.Is(err, ErrInvalid) {
		t.Fatalf("fr-FR = %v", err)
	}
}

func TestDefaultResources(t *testing.T) {
	s, org := newSvc(t)
	v, err := s.Get(context.Background(), org)
	if err != nil {
		t.Fatal(err)
	}
	if v.DefaultMemoryMB != 2048 || v.DefaultCPUs != 1 || v.DefaultDiskMB != 2048 {
		t.Fatalf("padrões de recursos = %+v", v)
	}
	saved, err := s.Save(context.Background(), org, Settings{DefaultMemoryMB: 4096, DefaultCPUs: 2.5})
	if err != nil {
		t.Fatal(err)
	}
	if saved.DefaultMemoryMB != 4096 || saved.DefaultCPUs != 2.5 || saved.DefaultDiskMB != 2048 {
		t.Fatalf("view = %+v", saved)
	}
}

func TestRejectsDefaultResourcesOutOfRange(t *testing.T) {
	s, org := newSvc(t)
	for field, in := range map[string]Settings{
		"defaultMemoryMB": {DefaultMemoryMB: 128},
		"defaultCpus":     {DefaultCPUs: 0.05},
		"defaultDiskMB":   {DefaultDiskMB: 50},
	} {
		_, err := s.Save(context.Background(), org, in)
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Field != field {
			t.Fatalf("%s: err = %v", field, err)
		}
	}
}
