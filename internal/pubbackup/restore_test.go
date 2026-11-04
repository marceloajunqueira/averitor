package pubbackup

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/settings"
)

// backupThenBreak faz um backup e depois estraga o app: apaga uma pasta de dados, altera outra, muda uma variável, cria uma que não
// estava no backup e remove outra.
func backupThenBreak(t *testing.T, e *env) *Info {
	t.Helper()
	info, err := e.svc.Backup(context.Background(), e.org, "u1", e.app.App, KindManual)
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Hour)
	delete(e.docker.volumes, "/app/uploads")
	e.docker.volumes["/app/data"] = map[string]string{"app.db": "CORROMPIDO", "lixo.tmp": "x"}
	e.pub.env = []providers.EnvVar{
		{Name: "DATABASE_URL", Value: "postgres://outro"},
		{Name: "NOVA_DEPOIS", Value: "nao estava no backup"},
		{Name: "MULTI", Value: "a\nb\n"},
	}
	e.docker.volumes["/app/uploads"] = map[string]string{}
	return info
}

func TestRestoreBringsBackFilesAndMirrorsTheVariables(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info := backupThenBreak(t, e)
	e.pub.calls = nil
	if err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true); err != nil {
		t.Fatal(err)
	}
	if got := e.docker.vol("/app/data"); !reflect.DeepEqual(got, map[string]string{"app.db": "SQLITE-CONTEUDO", "nested/a.txt": "A"}) {
		t.Fatalf("/app/data = %v", got)
	}
	if got := e.docker.vol("/app/uploads"); !reflect.DeepEqual(got, map[string]string{"foto.png": "PNG\x00\x01"}) {
		t.Fatalf("/app/uploads = %v", got)
	}
	// variáveis exatamente como no backup: a que só existia depois foi removida
	want := map[string]providers.EnvVar{
		"DATABASE_URL": {Name: "DATABASE_URL", Value: "postgres://u:SENHA-SECRETA-123@h/db", IsSecret: true},
		"MULTI":        {Name: "MULTI", Value: "a\nb\n"},
		"VAZIA":        {Name: "VAZIA", Value: ""},
	}
	got := map[string]providers.EnvVar{}
	for _, v := range e.pub.env {
		got[v.Name] = v
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("variáveis = %+v", got)
	}
	// sequência: o app é parado, os dados trocados e o app reiniciado (aplicando as variáveis)
	calls := e.pub.called()
	idx := func(c string) int {
		for i, x := range calls {
			if x == c {
				return i
			}
		}
		return -1
	}
	if idx("Stop") < 0 || idx("SyncEnv") < idx("Stop") || idx("Restart") < idx("SyncEnv") || idx("Start") >= 0 {
		t.Fatalf("sequência = %v", calls)
	}
	// cópia de segurança do estado de antes, só no servidor
	var pre []string
	for _, n := range e.localNames() {
		if strings.Contains(n, "pre-restore") {
			pre = append(pre, n)
		}
	}
	if len(pre) != 1 {
		t.Fatalf("pre-restore = %v", pre)
	}
	if a := e.openLocal(pre[0]); len(a.Env) != 3 || a.Env[0].Value != "postgres://outro" {
		t.Fatalf("o pre-restore deveria guardar o estado estragado: %+v", a.Env)
	}
	// histórico, estado e auditoria
	runs, _ := e.svc.Repo.Runs(ctx, e.app.App, 10)
	if len(runs) != 3 || findRun(runs, KindRestore) == nil || findRun(runs, KindRestore).Status != RunOK || findRun(runs, KindPreRestore) == nil {
		t.Fatalf("histórico = %+v", runs)
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.BusyOp != "" || st.LastError != "" {
		t.Fatalf("estado = %+v", st)
	}
	if left, _ := os.ReadDir(filepath.Join(e.docker.root, "tmp")); len(left) != 0 {
		t.Fatalf("pasta temporária deveria estar vazia: %v", left)
	}
	// desfazer: o pre-restore também pode ser restaurado
	e.now = e.now.Add(time.Hour)
	if err := e.svc.Restore(ctx, e.org, "u1", e.app.App, pre[0], true); err != nil {
		t.Fatalf("desfazer: %v", err)
	}
	if got := e.docker.vol("/app/data"); got["app.db"] != "CORROMPIDO" {
		t.Fatalf("depois de desfazer: %v", got)
	}
}

func TestPlanListsChangesWithoutValuesAndChangesNothing(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info := backupThenBreak(t, e)
	e.pub.calls = nil
	before := e.docker.vol("/app/data")
	plan, err := e.svc.Plan(ctx, e.org, e.app.App, info.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plan.EnvAdd, []string{"VAZIA"}) || !reflect.DeepEqual(plan.EnvChange, []string{"DATABASE_URL"}) || !reflect.DeepEqual(plan.EnvRemove, []string{"NOVA_DEPOIS"}) {
		t.Fatalf("variáveis = add %v change %v remove %v", plan.EnvAdd, plan.EnvChange, plan.EnvRemove)
	}
	if len(plan.Mounts) != 2 || plan.Mounts[0].Mount != "/app/data" || plan.Mounts[0].Match != "ok" || plan.OverLimit || !plan.CanStop || plan.Backup.Name != info.Name {
		t.Fatalf("plano = %+v", plan)
	}
	// só nomes: nenhum valor aparece no plano
	if strings.Contains(strings.Join(append(append(plan.EnvAdd, plan.EnvChange...), plan.EnvRemove...), " "), "SENHA") {
		t.Fatal("o plano não pode trazer valores")
	}
	if !reflect.DeepEqual(e.docker.vol("/app/data"), before) || e.docker.loads != 0 {
		t.Fatal("o dry run não pode alterar nada")
	}
	for _, c := range e.pub.called() {
		if c != "ListEnv" {
			t.Fatalf("o dry run só lê: %v", e.pub.called())
		}
	}
	if got := e.localNames(); len(got) != 1 {
		t.Fatalf("o dry run não cria cópia de segurança: %v", got)
	}
}

func TestRestoreRequiresExplicitConfirmation(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info := backupThenBreak(t, e)
	if err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, false); !errors.Is(err, ErrConfirm) {
		t.Fatalf("sem confirmação = %v", err)
	}
	if err := e.svc.StartRestore(ctx, e.org, "u1", e.app.App, info.Name, false); !errors.Is(err, ErrConfirm) {
		t.Fatalf("StartRestore sem confirmação = %v", err)
	}
	if e.docker.loads != 0 {
		t.Fatal("nada deveria ser restaurado")
	}
}

func TestRestoreFailureInTheMiddleKeepsThePreRestoreCopyAndStopsTheApp(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info := backupThenBreak(t, e)
	e.pub.calls = nil
	e.docker.loadErr["/app/uploads"] = errors.New("auxiliar caiu")
	err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true)
	if err == nil || !strings.Contains(err.Error(), "auxiliar caiu") {
		t.Fatalf("err = %v", err)
	}
	// a cópia de segurança existe; o app ficou parado (não reiniciou)
	var pre int
	for _, n := range e.localNames() {
		if strings.Contains(n, "pre-restore") {
			pre++
		}
	}
	if pre != 1 {
		t.Fatalf("pre-restore = %d", pre)
	}
	for _, c := range e.pub.called() {
		if c == "Restart" || c == "Start" {
			t.Fatalf("o app não deveria reiniciar depois de uma troca pela metade: %v", e.pub.called())
		}
	}
	st, _ := e.svc.Repo.State(ctx, e.app.App)
	if st.BusyOp != "" || !strings.Contains(st.LastError, "auxiliar caiu") {
		t.Fatalf("estado = %+v", st)
	}
	runs, _ := e.svc.Repo.Runs(ctx, e.app.App, 10)
	if r := findRun(runs, KindRestore); r == nil || r.Status != RunFailed || !strings.Contains(r.Error, "auxiliar caiu") {
		t.Fatalf("histórico = %+v", runs)
	}
	// tentar de novo (a falha foi corrigida) funciona
	delete(e.docker.loadErr, "/app/uploads")
	e.now = e.now.Add(time.Hour)
	if err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true); err != nil {
		t.Fatalf("de novo: %v", err)
	}
}

func TestRestoreOfACorruptArchiveAbortsBeforeTouchingTheApp(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info := backupThenBreak(t, e)
	e.pub.calls = nil
	path := filepath.Join(e.docker.LocalPublishedBackupDir(e.app.App), info.Name)
	b, _ := os.ReadFile(path)
	b[len(b)/2] ^= 0xff
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	before := e.docker.vol("/app/data")
	err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true)
	if err == nil || !errors.Is(err, ErrCorrupt) {
		t.Fatalf("err = %v", err)
	}
	for _, c := range e.pub.called() {
		if c == "Stop" || c == "SyncEnv" || c == "Restart" {
			t.Fatalf("um arquivo ruim não pode tocar no app: %v", e.pub.called())
		}
	}
	if !reflect.DeepEqual(e.docker.vol("/app/data"), before) || e.docker.loads != 0 {
		t.Fatal("os dados atuais deveriam continuar")
	}
	if len(e.localNames()) != 1 {
		t.Fatalf("não deveria criar pre-restore: %v", e.localNames())
	}
}

func TestRestoreRefusedBeforeAnyChangeWhenTheAppNoLongerHasTheBackupFolders(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info := backupThenBreak(t, e)
	e.pub.mounts = e.pub.mounts[:1] // o app não tem mais /app/uploads
	e.pub.calls = nil
	err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true)
	var mm *MountsMissingError
	if !errors.Is(err, ErrMountsMiss) || !errors.As(err, &mm) || !reflect.DeepEqual(mm.Mounts, []string{"/app/uploads"}) {
		t.Fatalf("pastas faltando = %v", err)
	}
	var coded apierr.Coded
	if !errors.As(err, &coded) || coded.APIError().Status != 422 || coded.APIError().Code != "restore.mounts_missing" {
		t.Fatalf("API = %+v", coded)
	}
	if params := coded.APIError().Params["mounts"]; !reflect.DeepEqual(params, []string{"/app/uploads"}) {
		t.Fatalf("params = %v", params)
	}
	if e.docker.loads != 0 || touchedTheApp(e) || len(e.localNames()) != 1 {
		t.Fatalf("nada deveria ser tocado: %v %v", e.pub.called(), e.localNames())
	}
	if plan, err := e.svc.Plan(ctx, e.org, e.app.App, info.Name); err != nil || plan.Mounts[1].Match != "missing" {
		t.Fatalf("o plano mostra a pasta que falta: %+v %v", plan, err)
	}
}

func TestRestoreRefusedBeforeAnyChangeWhenTheDestinationCannotStopTheApp(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info := backupThenBreak(t, e)
	e.pub.calls = nil
	e.svc.Targets = &fakeTargets{pub: &noStopPublisher{fakePublisher: e.pub}}
	if err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true); !errors.Is(err, ErrCannotStop) {
		t.Fatalf("sem Stop = %v", err)
	}
	if e.docker.loads != 0 {
		t.Fatal("nada deveria ser restaurado")
	}
	if got := e.localNames(); len(got) != 1 {
		t.Fatalf("recusar antes não cria cópia de segurança: %v", got)
	}
}

type noStopPublisher struct{ *fakePublisher }

func (n *noStopPublisher) Capabilities() providers.PublisherCapabilities {
	return providers.PublisherCapabilities{Envs: true, Restart: true, Stop: false}
}

func TestRestoreRefusedWhenTheBackupVolumesExceedTheCurrentLimit(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.docker.volumes["/app/data"] = map[string]string{"grande": strings.Repeat("x", 3<<20)}
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual)
	if err != nil {
		t.Fatal(err)
	}
	e.docker.size = map[string]int64{} // a medição real do backup vale
	// o limite caiu abaixo do tamanho do backup (3 MB de dados contra 1 MB de limite)
	e.svc.Limiter = &Limiter{Repo: e.svc.Repo, Source: fakeSource{def: 1 << 20}}
	e.pub.calls = nil
	err = e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true)
	if !errors.Is(err, ErrRestoreOver) {
		t.Fatalf("err = %v", err)
	}
	var coded apierr.Coded
	if !errors.As(err, &coded) || coded.APIError().Code != "restore.volume_limit_exceeded" {
		t.Fatalf("API = %+v", coded)
	}
	if e.docker.loads != 0 || touchedTheApp(e) {
		t.Fatalf("nada deveria ser tocado: %v", e.pub.called())
	}
	if plan, err := e.svc.Plan(ctx, e.org, e.app.App, info.Name); err != nil || !plan.OverLimit {
		t.Fatalf("plano = %+v %v", plan, err)
	}
}

// App apagado e publicado de novo no destino: o uuid e os nomes dos volumes mudam, mas as pastas são casadas por caminho de montagem.
func TestRestoreToARecreatedDestinationMatchesMountsByPath(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual)
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Hour)
	e.pub.mounts = []providers.Mount{
		{Type: providers.MountVolume, Name: "volume_novo_1", Destination: "/app/data"},
		{Type: providers.MountVolume, Name: "volume_novo_2", Destination: "/app/uploads"},
	}
	e.docker.volumes["/app/data"], e.docker.volumes["/app/uploads"] = map[string]string{}, map[string]string{}
	e.pub.env = nil
	if err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true); err != nil {
		t.Fatal(err)
	}
	if got := e.docker.vol("/app/data"); got["app.db"] != "SQLITE-CONTEUDO" {
		t.Fatalf("dados = %v", got)
	}
	if len(e.pub.env) != 3 {
		t.Fatalf("variáveis = %+v", e.pub.env)
	}
}

func TestRestoreFromTheExternalDestinationWhenThereIsNoLocalCopy(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageExternal)
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual)
	if err != nil || info.Local {
		t.Fatalf("backup externo: %+v %v", info, err)
	}
	e.now = e.now.Add(time.Hour)
	delete(e.docker.volumes, "/app/uploads")
	e.docker.volumes["/app/uploads"] = map[string]string{}
	if err := e.svc.Restore(ctx, e.org, "u1", e.app.App, info.Name, true); err != nil {
		t.Fatal(err)
	}
	if got := e.docker.vol("/app/uploads"); got["foto.png"] == "" {
		t.Fatalf("uploads = %v", got)
	}
	entries, _ := os.ReadDir(e.docker.LocalPublishedBackupDir(e.app.App))
	for _, en := range entries {
		if strings.HasPrefix(en.Name(), ".restore-") {
			t.Fatalf("a cópia baixada deveria ser removida: %s", en.Name())
		}
	}
}

func TestStartRestoreRunsInTheBackgroundAndBlocksOtherOperations(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info := backupThenBreak(t, e)
	if err := e.svc.StartRestore(ctx, e.org, "u1", e.app.App, info.Name, true); err != nil {
		t.Fatal(err)
	}
	// enquanto roda, outro backup ou restauração do mesmo app é recusado
	deadline := time.Now().Add(10 * time.Second)
	for e.svc.BusyOp(e.app.App) != "" {
		if time.Now().After(deadline) {
			t.Fatal("a restauração não terminou")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := e.docker.vol("/app/data"); got["app.db"] != "SQLITE-CONTEUDO" {
		t.Fatalf("depois de terminar: %v", got)
	}
	// backup desconhecido e nome inválido
	if err := e.svc.StartRestore(ctx, e.org, "u1", e.app.App, "20200101T000000Z-auto.avpub", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("desconhecido = %v", err)
	}
	if err := e.svc.StartRestore(ctx, e.org, "u1", e.app.App, "../../etc/passwd", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nome inválido = %v", err)
	}
	// duas ao mesmo tempo
	e.docker.gate, e.docker.started = nil, nil
	if !e.svc.begin(e.app.App, OpBackup) {
		t.Fatal("deveria estar livre")
	}
	if err := e.svc.StartRestore(ctx, e.org, "u1", e.app.App, info.Name, true); !errors.Is(err, ErrBusy) {
		t.Fatalf("durante outra operação = %v", err)
	}
	e.svc.end(e.app.App)
}

func TestDeleteAndOpenBackups(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth)
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual)
	if err != nil {
		t.Fatal(err)
	}
	rc, size, err := e.svc.Open(ctx, e.org, e.app.App, info.Name)
	if err != nil || size != info.SizeBytes {
		t.Fatalf("Open = %d %v", size, err)
	}
	b, _ := io.ReadAll(rc)
	rc.Close()
	if a, err := OpenArchive(strings.NewReader(string(b)), envKey); err != nil || a.Manifest.AppID != e.app.App {
		t.Fatalf("o download é o arquivo cifrado: %v", err)
	}
	if _, _, err := e.svc.Open(ctx, e.org, e.app.App, "../x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nome inválido = %v", err)
	}
	if err := e.svc.Delete(ctx, e.org, "u1", e.app.App, info.Name); err != nil {
		t.Fatal(err)
	}
	if len(e.localNames()) != 0 || len(e.remote.names()) != 0 {
		t.Fatalf("apagar tira dos dois: %v %v", e.localNames(), e.remote.names())
	}
	if err := e.svc.Delete(ctx, e.org, "u1", e.app.App, info.Name); !errors.Is(err, ErrNotFound) {
		t.Fatalf("de novo = %v", err)
	}
	// durante um backup, apagar é recusado
	e.svc.begin(e.app.App, OpBackup)
	if err := e.svc.Delete(ctx, e.org, "u1", e.app.App, info.Name); !errors.Is(err, ErrBusy) {
		t.Fatalf("durante operação = %v", err)
	}
	e.svc.end(e.app.App)
}

func findRun(runs []Run, kind string) *Run {
	for i := range runs {
		if runs[i].Kind == kind {
			return &runs[i]
		}
	}
	return nil
}

// touchedTheApp diz se algo além de ler as variáveis foi pedido ao destino de publicação.
func touchedTheApp(e *env) bool {
	for _, c := range e.pub.called() {
		if c != "ListEnv" {
			return true
		}
	}
	return false
}
