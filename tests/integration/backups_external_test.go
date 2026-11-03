package integration

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/averitor/averitor/internal/backups"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/settings"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

type extStore struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (s *extStore) Test(context.Context) error { return nil }
func (s *extStore) Put(_ context.Context, app, name string, _ int64, r io.Reader) error {
	b, err := io.ReadAll(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[app+"/"+name] = b
	return err
}
func (s *extStore) List(_ context.Context, app string) ([]offsite.Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []offsite.Object
	for k, b := range s.files {
		a, n, _ := strings.Cut(k, "/")
		if app == "" || a == app {
			out = append(out, offsite.Object{AppID: a, Name: n, Size: int64(len(b))})
		}
	}
	return out, nil
}
func (s *extStore) Open(_ context.Context, app, name string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.files[app+"/"+name]
	if !ok {
		return nil, offsite.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (s *extStore) Delete(_ context.Context, app, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, app+"/"+name)
	return nil
}

type extRemotes struct {
	store offsite.Store
	err   error
}

func (r *extRemotes) Store(context.Context, string, string) (offsite.Store, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.store, nil
}
func (*extRemotes) Name(context.Context, string, string) string { return "Drive da empresa" }

// Com o destino externo ligado, o backup sobe, sai do servidor (só externo), aparece na lista e na visão central, e dá para
// restaurar e apagar a cópia que só existe lá.
func TestBackupsExternalOnlyUploadsListsRestoresAndDeletes(t *testing.T) {
	e := newWSEnv(t)
	fake := wshoststest.New()
	local := localBackups{hostDock: &hostDock{f: e.dock}, Fake: fake}
	store := &extStore{files: map[string][]byte{}}
	remotes := &extRemotes{store: store}
	svc := &backups.Service{Runtime: local, Stopper: e.svc, Apps: e.apps, Settings: e.set, Alerts: e.al, DB: e.d, Ctx: e.ctx, Remotes: remotes}

	in := settings.Defaults()
	in.BackupStorage, in.BackupConnectionID = settings.StorageExternal, "conn1"
	if _, err := e.set.Save(e.ctx, e.org, in); err != nil {
		t.Fatal(err)
	}

	if err := svc.StartBackup(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc, e, e.app.ID)
	l, err := svc.List(e.ctx, e.org, e.app.ID)
	if err != nil || len(l.Backups) != 1 || l.Backups[0].Local || !l.Backups[0].External || l.Storage != settings.StorageExternal || l.ExternalName != "Drive da empresa" {
		t.Fatalf("lista = %+v %v", l, err)
	}
	if len(fake.Backups[e.app.ID]) != 0 || len(store.files) != 1 {
		t.Fatalf("o backup só vai ao destino externo: local=%v externo=%d", fake.Backups[e.app.ID], len(store.files))
	}
	if l.LocalBytes != 0 || l.ExternalBytes == 0 {
		t.Fatalf("tamanhos = %d/%d", l.LocalBytes, l.ExternalBytes)
	}

	ov, err := svc.Overview(e.ctx, e.org)
	if err != nil || ov.Storage != settings.StorageExternal || ov.ExternalError || ov.Count != 1 {
		t.Fatalf("visão central = %+v %v", ov, err)
	}
	found := false
	for _, a := range ov.Apps {
		if a.AppID == e.app.ID {
			found = a.Count == 1 && a.ExternalBytes > 0 && a.LocalBytes == 0 && a.LastAt != ""
		}
	}
	if !found {
		t.Fatalf("o app deveria aparecer com o backup externo: %+v", ov.Apps)
	}

	// restaurar a cópia que só existe no destino externo: desce, restaura e deixa só a cópia de segurança no servidor
	name := l.Backups[0].Name
	if err := svc.StartRestore(e.ctx, e.org, e.admin.ID, e.app.ID, name); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc, e, e.app.ID)
	l, _ = svc.List(e.ctx, e.org, e.app.ID)
	if len(l.Backups) != 2 {
		t.Fatalf("depois de restaurar: %+v", l.Backups)
	}
	if _, ok := fake.Backups[e.app.ID][name]; ok {
		t.Fatal("a cópia baixada para restaurar deveria sair do servidor (destino só externo)")
	}

	// apagar remove do destino externo
	if err := svc.Delete(e.ctx, e.org, e.admin.ID, e.app.ID, name); err != nil || len(store.files) != 0 {
		t.Fatalf("apagar: %v %v", err, store.files)
	}
	if err := svc.Delete(e.ctx, e.org, e.admin.ID, e.app.ID, name); !errors.Is(err, backups.ErrNotFound) {
		t.Fatalf("apagar de novo = %v", err)
	}

	// destino externo fora do ar: a lista avisa e mostra o que o servidor tem; restaurar o que só está lá é recusado
	remotes.err = errors.New("credenciais recusadas")
	l, err = svc.List(e.ctx, e.org, e.app.ID)
	if err != nil || !l.ExternalError || len(l.Backups) != 1 {
		t.Fatalf("lista com o destino fora = %+v %v", l, err)
	}
	if err := svc.StartRestore(e.ctx, e.org, e.admin.ID, e.app.ID, "20260101T030000Z-auto.tar.gz"); err == nil {
		t.Fatal("restaurar do destino indisponível deveria falhar")
	}

	// o backup que falha no envio deixa o motivo visível na listagem (e o backup do servidor fica)
	if err := svc.StartBackup(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, svc, e, e.app.ID)
	l, _ = svc.List(e.ctx, e.org, e.app.ID)
	if !strings.Contains(l.LastError, "credenciais recusadas") || l.LastErrorAt == "" {
		t.Fatalf("o motivo da falha deveria aparecer: %+v", l)
	}

	// o backup geral cobre todos os apps e, ao dar certo, limpa a falha
	remotes.err = nil
	res, err := svc.StartBackupAll(e.ctx, e.org, e.admin.ID)
	if err != nil || res.Started < 1 {
		t.Fatalf("backup geral = %+v %v", res, err)
	}
	waitIdle(t, svc, e, e.app.ID)
	l, _ = svc.List(e.ctx, e.org, e.app.ID)
	if l.LastError != "" || len(store.files) != 1 {
		t.Fatalf("depois do backup geral: erro=%q externos=%d", l.LastError, len(store.files))
	}
	if res2, err := svc.StartBackupAll(e.ctx, e.org, e.admin.ID); err != nil || res2.Started+res2.Skipped < 1 {
		t.Fatalf("segundo backup geral = %+v %v", res2, err)
	}
	waitIdle(t, svc, e, e.app.ID)
}
