package backups

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/runtime/docker"
)

type fakeRuntime struct{ dir string }

func (f fakeRuntime) LocalBackupDir(appID string) string { return filepath.Join(f.dir, appID) }
func (f fakeRuntime) BackupDataDir(_ context.Context, appID, name string) error {
	if err := os.MkdirAll(f.LocalBackupDir(appID), 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(f.LocalBackupDir(appID), name), []byte("zip"), 0o600)
}
func (f fakeRuntime) RestoreDataDir(context.Context, string, string) error { return nil }
func (f fakeRuntime) ListBackups(_ context.Context, appID string) ([]docker.BackupFile, error) {
	entries, err := os.ReadDir(f.LocalBackupDir(appID))
	if err != nil {
		return nil, err
	}
	var out []docker.BackupFile
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && !e.IsDir() {
			out = append(out, docker.BackupFile{Name: e.Name(), Size: fi.Size(), ModTime: fi.ModTime()})
		}
	}
	return out, nil
}
func (f fakeRuntime) StatBackup(_ context.Context, appID, name string) (docker.BackupFile, error) {
	fi, err := os.Stat(filepath.Join(f.LocalBackupDir(appID), name))
	if err != nil {
		return docker.BackupFile{}, err
	}
	return docker.BackupFile{Name: name, Size: fi.Size(), ModTime: fi.ModTime()}, nil
}
func (f fakeRuntime) RemoveBackup(_ context.Context, appID, name string) error {
	return os.Remove(filepath.Join(f.LocalBackupDir(appID), name))
}
func (f fakeRuntime) RemoveAllBackups(_ context.Context, appID string) error {
	return os.RemoveAll(f.LocalBackupDir(appID))
}
func (f fakeRuntime) OpenBackup(_ context.Context, appID, name string) (io.ReadCloser, error) {
	return os.Open(filepath.Join(f.LocalBackupDir(appID), name))
}
func (f fakeRuntime) WriteBackup(_ context.Context, appID, name string, r io.Reader) error {
	if err := os.MkdirAll(f.LocalBackupDir(appID), 0o700); err != nil {
		return err
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(f.LocalBackupDir(appID), name), b, 0o600)
}

func newSvc(t *testing.T, now time.Time) *Service {
	t.Helper()
	return &Service{Runtime: fakeRuntime{dir: t.TempDir()}, Now: func() time.Time { return now }}
}

func TestParse(t *testing.T) {
	kind, at, ok := parse("20260711T030000Z-auto.tar.gz")
	if !ok || kind != KindAuto || !at.Equal(time.Date(2026, 7, 11, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("parse = %q %v %v", kind, at, ok)
	}
	for _, bad := range []string{"", "x.tar.gz", "../20260711T030000Z-auto.tar.gz", "20260711T030000Z-other.tar.gz", "20260711T030000Z-auto.zip", "20261311T030000Z-auto.tar.gz"} {
		if _, _, ok := parse(bad); ok {
			t.Fatalf("%q não deveria ser aceito", bad)
		}
	}
}

func TestCreateAndListNewestFirst(t *testing.T) {
	s := newSvc(t, time.Date(2026, 7, 10, 3, 0, 0, 0, time.UTC))
	if _, err := s.create(context.Background(), "app1", KindAuto); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Date(2026, 7, 11, 3, 0, 0, 0, time.UTC) }
	b, err := s.create(context.Background(), "app1", KindManual)
	if err != nil || b.Name != "20260711T030000Z-manual.tar.gz" || b.SizeBytes != 3 {
		t.Fatalf("create = %+v %v", b, err)
	}
	list, err := s.list(context.Background(), "app1")
	if err != nil || len(list) != 2 || list[0].Kind != KindManual || list[1].Kind != KindAuto {
		t.Fatalf("list = %+v %v", list, err)
	}
	if empty, err := s.list(context.Background(), "outro"); err != nil || len(empty) != 0 {
		t.Fatalf("sem pasta: %+v %v", empty, err)
	}
}

func TestPruneKeepsRecentAndTheNewest(t *testing.T) {
	now := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	s := newSvc(t, now)
	dir := s.Runtime.(fakeRuntime).LocalBackupDir("app1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"20260701T030000Z-auto.tar.gz", "20260712T030000Z-auto.tar.gz", "20260719T030000Z-auto.tar.gz", "20260720T030000Z-manual.tar.gz"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.prune(context.Background(), "app1", 7, now); err != nil {
		t.Fatal(err)
	}
	list, _ := s.list(context.Background(), "app1")
	if len(list) != 2 || list[0].Name != "20260720T030000Z-manual.tar.gz" || list[1].Name != "20260719T030000Z-auto.tar.gz" {
		t.Fatalf("restaram: %+v", list)
	}
	// Se os backups novos pararem de sair, o último não é apagado mesmo vencido.
	if err := s.prune(context.Background(), "app1", 1, now.AddDate(0, 0, 60)); err != nil {
		t.Fatal(err)
	}
	list, _ = s.list(context.Background(), "app1")
	if len(list) != 1 || list[0].Name != "20260720T030000Z-manual.tar.gz" {
		t.Fatalf("o mais recente deve ficar: %+v", list)
	}
}

func TestPruneRemovesStaleTmp(t *testing.T) {
	now := time.Now()
	s := newSvc(t, now)
	dir := s.Runtime.(fakeRuntime).LocalBackupDir("app1")
	_ = os.MkdirAll(dir, 0o700)
	old, fresh := filepath.Join(dir, ".a.tar.gz.tmp"), filepath.Join(dir, ".b.tar.gz.tmp")
	_ = os.WriteFile(old, nil, 0o600)
	_ = os.WriteFile(fresh, nil, 0o600)
	_ = os.Chtimes(old, now.Add(-48*time.Hour), now.Add(-48*time.Hour))
	if err := s.prune(context.Background(), "app1", 7, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("o temporário antigo deveria sumir")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("o temporário recente pode estar em uso")
	}
}

func TestHasAutoOnUsesLocalDay(t *testing.T) {
	loc := time.FixedZone("BRT", -3*3600)
	list := []Info{{Kind: KindAuto, CreatedAt: "2026-07-11T02:00:00Z"}, {Kind: KindManual, CreatedAt: "2026-07-12T10:00:00Z"}}
	// 02:00Z de 11/07 é 23:00 de 10/07 em BRT.
	if hasAutoOn(list, time.Date(2026, 7, 11, 5, 0, 0, 0, loc)) {
		t.Fatal("o backup é do dia 10 local")
	}
	if !hasAutoOn(list, time.Date(2026, 7, 10, 23, 30, 0, 0, loc)) {
		t.Fatal("o backup é do dia 10 local")
	}
	if hasAutoOn(list, time.Date(2026, 7, 12, 12, 0, 0, 0, loc)) {
		t.Fatal("backup manual não conta como o diário")
	}
}
