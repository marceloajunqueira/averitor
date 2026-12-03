package pubbackup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/settings"
)

func seedLocal(t *testing.T, e *env, name string) {
	t.Helper()
	dir := e.docker.LocalPublishedBackupDir(e.app.App)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRunDailyBacksUpOncePerDayAndRespectsTheConfiguredHour(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	// antes da hora configurada (3h): nada
	e.now = time.Date(2026, 11, 4, 2, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.localNames()) != 0 {
		t.Fatalf("antes da hora não deveria haver backup: %v", e.localNames())
	}
	e.now = time.Date(2026, 11, 4, 3, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.localNames(); len(got) != 1 || got[0] != "20261104T030000Z-auto.avpub" {
		t.Fatalf("depois da hora: %v", got)
	}
	// de novo no mesmo dia: já há um automático
	e.now = e.now.Add(5 * time.Hour)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.localNames()) != 1 {
		t.Fatalf("um por dia: %v", e.localNames())
	}
	// no dia seguinte
	e.now = time.Date(2026, 11, 5, 4, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.localNames()) != 2 {
		t.Fatalf("outro dia: %v", e.localNames())
	}
	// um backup manual no mesmo dia não conta como automático
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.LastOKAt == "" || st.Coverage != CoverageFull {
		t.Fatalf("estado = %+v", st)
	}
}

func TestRunDailyAppliesRetentionButNeverDeletesTheLastGoodBackup(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.now = time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	for _, n := range []string{
		"20261101T030000Z-auto.avpub",   // 19 dias: sai
		"20261105T030000Z-manual.avpub", // 15 dias: sai
		"20261115T030000Z-auto.avpub",   // 5 dias: fica
	} {
		seedLocal(t, e, n)
	}
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"20261115T030000Z-auto.avpub", "20261120T030000Z-auto.avpub"}
	if got := e.localNames(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("depois da retenção = %v, esperado %v", got, want)
	}

	// com os backups novos falhando, o último bom (mesmo velho) não some
	e2 := newEnv(t)
	e2.now = time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC)
	e2.pub.listErr = errors.New("coolify fora do ar") // o backup de hoje falha
	seedLocal(t, e2, "20261101T030000Z-auto.avpub")
	seedLocal(t, e2, "20261102T030000Z-auto.avpub")
	if err := e2.svc.RunDaily(ctx); err == nil {
		t.Fatal("a falha do backup deveria ser devolvida")
	}
	if got := e2.localNames(); len(got) != 1 || got[0] != "20261102T030000Z-auto.avpub" {
		t.Fatalf("o último bom deveria ficar: %v", got)
	}
}

func TestRunDailyKeepsOnlyTheThreeNewestPreRestoreCopies(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.now = time.Date(2026, 11, 4, 3, 0, 0, 0, time.UTC)
	for _, n := range []string{
		"20261101T010000Z-pre-restore.avpub", "20261102T010000Z-pre-restore.avpub", "20261103T010000Z-pre-restore.avpub",
		"20261103T020000Z-pre-restore.avpub", "20261103T030000Z-pre-restore.avpub",
	} {
		seedLocal(t, e, n)
	}
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	var pre []string
	for _, n := range e.localNames() {
		if strings.Contains(n, "pre-restore") {
			pre = append(pre, n)
		}
	}
	sort.Strings(pre)
	want := []string{"20261103T010000Z-pre-restore.avpub", "20261103T020000Z-pre-restore.avpub", "20261103T030000Z-pre-restore.avpub"}
	if strings.Join(pre, ",") != strings.Join(want, ",") {
		t.Fatalf("pre-restore = %v", pre)
	}
}

func TestRunDailySkipsDisabledAppsAndRecordsWhy(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	_ = e.svc.Repo.SetEnabled(ctx, e.app.App, false)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.localNames()) != 0 || e.docker.dumps != 0 {
		t.Fatal("nada deveria ser copiado")
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageNone || st.CoverageReason != ReasonDisabled {
		t.Fatalf("estado = %+v", st)
	}
}

func TestRunDailyOneAppFailingDoesNotStopTheOthers(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	other := dbtest.SeedApp(t, e.d, e.org, "outro-app")
	if _, err := e.d.Write.Exec(`UPDATE apps SET publisher_ref = ? WHERE id = ?`, `{"appUuid":"uuid-`+other.App+`","appName":"y"}`, other.App); err != nil {
		t.Fatal(err)
	}
	e.docker.dumpErr["/app/data"] = errors.New("auxiliar caiu")
	e.docker.volumes["/app/data"] = map[string]string{"a": "1"}
	// o mesmo destino falso atende os dois apps; só o ponto de montagem /app/data falha: ambos falham aqui, então tira o volume do segundo
	err := e.svc.RunDaily(ctx)
	if err == nil {
		t.Fatal("deveria devolver a falha")
	}
	// ambos foram tentados (falha de um não impede o outro): os dois têm histórico
	for _, id := range []string{e.app.App, other.App} {
		runs, _ := e.svc.Repo.Runs(ctx, id, 5)
		if len(runs) != 1 || runs[0].Status != RunFailed {
			t.Fatalf("app %s: histórico = %+v", id, runs)
		}
	}
}

func TestRunDailyWithAnUnavailableExternalDestinationDoesNothing(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth)
	e.svc.Dest = backupsWithBrokenRemote(e)
	if err := e.svc.RunDaily(ctx); err == nil {
		t.Fatal("destino indisponível deveria ser erro")
	}
	if len(e.localNames()) != 0 {
		t.Fatalf("sem poder saber o que já existe, nada é feito: %v", e.localNames())
	}
}

func TestExternalCopiesFollowTheSameRetention(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth)
	e.now = time.Date(2026, 11, 20, 3, 0, 0, 0, time.UTC)
	for _, n := range []string{"20261101T030000Z-auto.avpub", "20261118T030000Z-auto.avpub"} {
		e.remote.files["apps/"+e.app.App+"/"+n] = []byte("x")
	}
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	got := e.remote.names()
	if len(got) != 2 || !strings.HasSuffix(got[0], "20261118T030000Z-auto.avpub") || !strings.HasSuffix(got[1], "20261120T030000Z-auto.avpub") {
		t.Fatalf("destino externo = %v", got)
	}
}

func TestDeletingTheAppKeepsItsBackups(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth)
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.d.Write.Exec(`DELETE FROM apps WHERE id = ?`, e.app.App); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.remote.names()) != 1 || !strings.HasSuffix(e.remote.names()[0], info.Name) {
		t.Fatalf("o backup externo deveria ficar: %v", e.remote.names())
	}
	if len(e.localNames()) != 1 {
		t.Fatalf("o backup local também: %v", e.localNames())
	}
	// o histórico sobrevive (sem cascata) até a poda de 90 dias
	if runs, _ := e.svc.Repo.Runs(ctx, e.app.App, 5); len(runs) != 1 {
		t.Fatalf("histórico = %+v", runs)
	}
}

func TestRunDailyKeepsTheCoverageUpToDateEvenBeforeTheBackupHour(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.now = time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC) // antes das 3h
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	// o app publicado entra ligado por padrão, sem linha de configuração, e já aparece como protegido
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageFull || st.CoverageReason != "" {
		t.Fatalf("estado inicial = %+v", st)
	}
	e.pub.notLocal = true
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageOnlyEnv || st.CoverageReason != ReasonNotFoundHere {
		t.Fatalf("destino em outro servidor = %+v", st)
	}
	// app publicado fora do Averitor não é protegido
	e.targets.unmanaged = true
	_ = e.svc.RunDaily(ctx)
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageUnmanaged {
		t.Fatalf("fora do Averitor = %+v", st)
	}
	if len(e.localNames()) != 0 {
		t.Fatal("antes da hora nada é copiado")
	}
}

// Os apps publicados têm hora, retenção e destino próprios: a dos ambientes não os afeta depois que a própria é gravada.
func TestRunDailyUsesThePublishedBackupSettings(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	// ambientes às 3h; apps publicados só às 10h
	if _, err := e.set.SavePublishedBackup(ctx, e.org, settings.PublishedBackup{RetentionDays: 7, Hour: 10, Storage: settings.StorageLocal}); err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2026, 11, 4, 5, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.localNames()) != 0 {
		t.Fatalf("antes das 10h não há backup: %v", e.localNames())
	}
	e.now = time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.localNames()) != 1 {
		t.Fatalf("às 10h: %v", e.localNames())
	}
	// retenção 0 nos apps publicados desliga o automático, mesmo com os ambientes ligados
	if _, err := e.set.SavePublishedBackup(ctx, e.org, settings.PublishedBackup{RetentionDays: 0, Hour: 10, Storage: settings.StorageLocal}); err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2026, 11, 5, 11, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.localNames()) != 1 {
		t.Fatalf("retenção 0 desliga: %v", e.localNames())
	}
}

// O destino dos apps publicados é o da configuração deles, não o dos ambientes.
func TestPublishedDestinationFollowsItsOwnSettings(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth) // só os ambientes usam o externo
	if _, err := e.set.SavePublishedBackup(ctx, e.org, settings.PublishedBackup{RetentionDays: 7, Hour: 3, Storage: settings.StorageLocal}); err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2026, 11, 4, 3, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.remote.files) != 0 {
		t.Fatalf("apps publicados em 'local' não vão ao externo: %v", e.remote.files)
	}
	if _, err := e.set.SavePublishedBackup(ctx, e.org, settings.PublishedBackup{RetentionDays: 7, Hour: 3, Storage: settings.StorageBoth, ConnectionID: "conn1"}); err != nil {
		t.Fatal(err)
	}
	e.now = time.Date(2026, 11, 5, 3, 0, 0, 0, time.UTC)
	if err := e.svc.RunDaily(ctx); err != nil {
		t.Fatal(err)
	}
	if len(e.remote.files) == 0 {
		t.Fatal("com a própria em 'both' o backup deve ir ao externo")
	}
}

func TestRunOrgPruneOnlyAppliesRetentionWithoutCreatingBackups(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.now = time.Date(2026, 11, 20, 5, 0, 0, 0, time.UTC) // depois da hora do backup: uma rodada normal criaria um
	seedLocal(t, e, "20261101T030000Z-auto.avpub")
	seedLocal(t, e, "20261115T030000Z-auto.avpub")
	rows, err := e.svc.Repo.DB.Read.QueryContext(ctx, `SELECT id FROM orgs`)
	if err != nil {
		t.Fatal(err)
	}
	var org string
	for rows.Next() {
		_ = rows.Scan(&org)
	}
	rows.Close()
	if err := e.svc.runOrgMode(ctx, org, true); err != nil {
		t.Fatal(err)
	}
	if got := e.localNames(); len(got) != 1 || got[0] != "20261115T030000Z-auto.avpub" {
		t.Fatalf("só o vencido deveria sair, sem backup novo: %v", got)
	}
}
