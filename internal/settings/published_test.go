package settings

import (
	"context"
	"errors"
	"testing"

	"github.com/averitor/averitor/internal/db/dbtest"
)

func TestPublishedBackupMirrorsTheWorkspacesUntilSaved(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	s := New(d)

	in := Defaults()
	in.BackupRetentionDays, in.BackupHour, in.BackupStorage, in.BackupConnectionID = 14, 5, StorageBoth, "drive1"
	if _, err := s.Save(ctx, org, in); err != nil {
		t.Fatal(err)
	}
	pb, err := s.PublishedBackup(ctx, org)
	if err != nil || pb.Custom || pb.RetentionDays != 14 || pb.Hour != 5 || pb.Storage != StorageBoth || pb.ConnectionID != "drive1" {
		t.Fatalf("espelho = %+v %v", pb, err)
	}

	// grava a própria: independe da dos ambientes, nos dois sentidos
	saved, err := s.SavePublishedBackup(ctx, org, PublishedBackup{RetentionDays: 30, Hour: 22, Storage: StorageLocal, ConnectionID: "sobra"})
	if err != nil || !saved.Custom || saved.ConnectionID != "" {
		t.Fatalf("salvar = %+v %v", saved, err)
	}
	in.BackupRetentionDays, in.BackupStorage = 3, StorageLocal
	if _, err := s.Save(ctx, org, in); err != nil { // o PUT /settings regrava o JSON geral e não pode apagar a dos apps publicados
		t.Fatal(err)
	}
	pb, _ = s.PublishedBackup(ctx, org)
	if !pb.Custom || pb.RetentionDays != 30 || pb.Hour != 22 || pb.Storage != StorageLocal {
		t.Fatalf("própria = %+v", pb)
	}
	st, _ := s.Get(ctx, org)
	if st.BackupRetentionDays != 3 {
		t.Fatalf("a dos ambientes não pode mudar: %d", st.BackupRetentionDays)
	}
}

func TestPublishedBackupValidation(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	s := New(d)
	for name, in := range map[string]PublishedBackup{
		"externo sem integração": {Storage: StorageExternal},
		"ambos sem integração":   {Storage: StorageBoth},
		"valor desconhecido":     {Storage: "nuvem"},
		"retenção negativa":      {Storage: StorageLocal, RetentionDays: -1},
		"retenção acima de 365":  {Storage: StorageLocal, RetentionDays: 366},
		"hora 24":                {Storage: StorageLocal, Hour: 24},
	} {
		var fe *FieldError
		if _, err := s.SavePublishedBackup(ctx, org, in); !errors.As(err, &fe) {
			t.Errorf("%s: esperava FieldError, veio %v", name, err)
		}
	}
	if pb, _ := s.PublishedBackup(ctx, org); pb.Custom {
		t.Fatal("nada inválido pode ser gravado")
	}
	// retenção 0 (desliga) e storage vazio (= local) valem
	if pb, err := s.SavePublishedBackup(ctx, org, PublishedBackup{}); err != nil || pb.Storage != StorageLocal || pb.RetentionDays != 0 {
		t.Fatalf("zero = %+v %v", pb, err)
	}
}
