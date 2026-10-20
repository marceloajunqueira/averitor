package tenantlife

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/jobs"
)

type fakeStopper struct {
	stopped []string
	failFor string
}

func (f *fakeStopper) RequestStop(_ context.Context, _, _, appID, _ string) error {
	if appID == f.failFor {
		return errors.New("docker fora do ar")
	}
	f.stopped = append(f.stopped, appID)
	return nil
}

func TestSuspendCancelsTheQueueAndStopsRunningWorkspaces(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	repo := apps.NewRepo(d)
	var ids []string
	for _, n := range []string{"a1", "a2", "a3"} {
		ids = append(ids, dbtest.SeedApp(t, d, org, n).App)
	}
	for i, state := range []string{apps.StateRunning, apps.StateStopped, apps.StateRunning} {
		w := &apps.Workspace{OrgID: org, AppID: ids[i], DataPath: "/data/workspaces/" + ids[i], State: apps.StateStopped}
		if err := repo.CreateWorkspace(ctx, w); err != nil {
			t.Fatal(err)
		}
		if err := repo.SetWorkspaceRuntime(ctx, w.ID, state, "c", "n"); err != nil {
			t.Fatal(err)
		}
	}
	q := &jobs.Queue{}
	st := &fakeStopper{failFor: ids[2]}
	e := &Env{Queue: q, Apps: repo, Workspaces: st}

	err := e.Hooks().Suspend(ctx, org)
	if err == nil {
		t.Fatal("o ambiente que não desligou deveria aparecer no erro, para repetir")
	}
	if len(st.stopped) != 1 || st.stopped[0] != ids[0] {
		t.Errorf("só o ambiente ligado e que responde deveria ser desligado: %v", st.stopped)
	}
	// repetir desliga o que sobrou
	st.failFor = ""
	if err := e.Hooks().Suspend(ctx, org); err != nil {
		t.Fatal(err)
	}
	if len(st.stopped) != 3 { // a1 de novo (idempotente no serviço real) e a3
		t.Errorf("depois de repetir: %v", st.stopped)
	}
}

func TestRemoveDataDeletesOnlyTheTenantsAppFolders(t *testing.T) {
	ctx := context.Background()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	app := dbtest.SeedApp(t, d, org, "a1").App
	dir := t.TempDir()
	mine, other := filepath.Join(dir, "workspaces", app), filepath.Join(dir, "workspaces", "outro-tenant")
	for _, p := range []string{mine, other} {
		if err := os.MkdirAll(p, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	e := &Env{Apps: apps.NewRepo(d), DataDir: dir}
	if err := e.Hooks().RemoveData(ctx, org); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mine); !os.IsNotExist(err) {
		t.Error("a pasta do app deveria ter sumido")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("a pasta de outro tenant não pode ser tocada")
	}
}
