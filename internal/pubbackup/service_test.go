package pubbackup

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/offsite"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/settings"
)

func extractVolume(t *testing.T, a *Reader) []string {
	t.Helper()
	var sums []string
	for {
		var b bytes.Buffer
		e, err := a.NextVolume(&b)
		if err == io.EOF {
			return sums
		}
		if err != nil {
			t.Fatal(err)
		}
		sums = append(sums, e.Mount)
	}
}

func TestBackupFullStoresEncryptedVolumesAndVariablesLocally(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual)
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != KindManual || info.Name != "20261104T030000Z-manual.avpub" || !info.Local || info.External || info.SizeBytes == 0 {
		t.Fatalf("info = %+v", info)
	}
	if got := e.localNames(); len(got) != 1 || got[0] != info.Name {
		t.Fatalf("arquivos locais = %v", got)
	}
	// nenhum temporário sobra, nem no servidor nem na pasta temporária
	entries, _ := os.ReadDir(e.docker.LocalPublishedBackupDir(e.app.App))
	if len(entries) != 1 {
		t.Fatalf("pasta local = %v", entries)
	}
	if left, _ := os.ReadDir(filepath.Join(e.docker.root, "tmp")); len(left) != 0 {
		t.Fatalf("pasta temporária deveria estar vazia: %v", left)
	}

	// o conteúdo: manifesto, variáveis idênticas e volumes por caminho de montagem
	raw, _ := os.ReadFile(filepath.Join(e.docker.LocalPublishedBackupDir(e.app.App), info.Name))
	for _, secret := range []string{"SENHA-SECRETA-123", "SQLITE-CONTEUDO", "DATABASE_URL", "/app/data"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("%q apareceu em texto claro no arquivo guardado", secret)
		}
	}
	a := e.openLocal(info.Name)
	if a.Manifest.AppID != e.app.App || a.Manifest.Kind != KindManual || a.Manifest.EnvCount != 3 || len(a.Manifest.Volumes) != 2 {
		t.Fatalf("manifesto = %+v", a.Manifest)
	}
	if a.Env[0].Value != "postgres://u:SENHA-SECRETA-123@h/db" || !a.Env[0].IsSecret || a.Env[1].Value != "a\nb\n" || a.Env[2].Value != "" {
		t.Fatalf("variáveis = %+v", a.Env)
	}
	if got := extractVolume(t, a); len(got) != 2 || got[0] != "/app/data" || got[1] != "/app/uploads" {
		t.Fatalf("volumes = %v", got)
	}

	// situação, histórico, cobertura e auditoria
	st, _ := e.svc.Repo.State(ctx, e.app.App)
	if st.Coverage != CoverageFull || st.CoverageReason != "" || st.LastOKAt == "" || st.LastError != "" || st.BusyOp != "" || st.VolumesBytes == nil {
		t.Fatalf("estado = %+v", st)
	}
	runs, _ := e.svc.Repo.Runs(ctx, e.app.App, 10)
	if len(runs) != 1 || runs[0].Status != RunOK || runs[0].Kind != KindManual || runs[0].Bytes != info.SizeBytes {
		t.Fatalf("histórico = %+v", runs)
	}
	// o app nunca é parado nem reiniciado pelo backup (SC-006)
	for _, c := range e.pub.called() {
		if c == "Stop" || c == "Restart" || c == "Start" {
			t.Fatalf("o backup não pode chamar %s: %v", c, e.pub.called())
		}
	}
	// nenhum valor de variável nem conteúdo de volume nos logs
	for _, secret := range []string{"SENHA-SECRETA-123", "SQLITE-CONTEUDO", "postgres://"} {
		if strings.Contains(e.log.String(), secret) {
			t.Fatalf("%q apareceu no log: %s", secret, e.log.String())
		}
	}
}

func TestBackupWithoutVolumesOnlyBacksUpTheVariables(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.pub.mounts = nil
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto)
	if err != nil {
		t.Fatal(err)
	}
	a := e.openLocal(info.Name)
	if len(a.Manifest.Volumes) != 0 || a.Manifest.EnvCount != 3 {
		t.Fatalf("manifesto = %+v", a.Manifest)
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageFull {
		t.Fatalf("app sem volumes é protegido por completo: %+v", st)
	}
}

func TestBackupOfAnAppNotOnThisServerKeepsOnlyTheVariables(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.pub.notLocal = true
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto)
	if err != nil {
		t.Fatal(err)
	}
	if a := e.openLocal(info.Name); len(a.Manifest.Volumes) != 0 || len(a.Env) != 3 {
		t.Fatalf("só variáveis: %+v", a.Manifest)
	}
	st, _ := e.svc.Repo.State(ctx, e.app.App)
	if st.Coverage != CoverageOnlyEnv || st.CoverageReason != ReasonNotFoundHere || st.LastOKAt == "" {
		t.Fatalf("estado = %+v", st)
	}
	if e.docker.dumps != 0 {
		t.Fatal("nenhum volume deveria ser copiado")
	}
}

func TestBackupToBothDestinationsAndToExternalOnly(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth)
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Local || !info.External {
		t.Fatalf("info = %+v", info)
	}
	// no layout novo: apps/{app}/{arquivo}, na raiz da integração
	if got := e.remote.names(); len(got) != 1 || got[0] != "apps/"+e.app.App+"/"+info.Name {
		t.Fatalf("destino externo = %v", got)
	}
	ext := e.remote.files["apps/"+e.app.App+"/"+info.Name]
	local, _ := os.ReadFile(filepath.Join(e.docker.LocalPublishedBackupDir(e.app.App), info.Name))
	if !bytes.Equal(ext, local) {
		t.Fatal("o arquivo externo deveria ser idêntico ao do servidor")
	}
	if l, err := e.svc.List(ctx, e.org, e.app.App); err != nil || len(l.Backups) != 1 || !l.Backups[0].Local || !l.Backups[0].External || l.Destination != "S3 da empresa" || l.Storage != settings.StorageBoth {
		t.Fatalf("listagem = %+v %v", l, err)
	}

	// só externo: nada fica no servidor
	e.now = e.now.Add(time.Hour)
	e.useExternal(settings.StorageExternal)
	info, err = e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual)
	if err != nil || info.Local || !info.External {
		t.Fatalf("só externo: %+v %v", info, err)
	}
	if got := e.localNames(); len(got) != 1 {
		t.Fatalf("o servidor só deveria ter o primeiro: %v", got)
	}
	entries, _ := os.ReadDir(e.docker.LocalPublishedBackupDir(e.app.App))
	for _, en := range entries {
		if strings.HasSuffix(en.Name(), ".tmp") {
			t.Fatalf("temporário esquecido: %s", en.Name())
		}
	}
	if len(e.remote.names()) != 2 {
		t.Fatalf("destino externo = %v", e.remote.names())
	}
}

func TestPreRestoreStaysOnTheServerEvenWithAnExternalDestination(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageExternal)
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindPreRestore)
	if err != nil || !info.Local || info.External {
		t.Fatalf("pre-restore: %+v %v", info, err)
	}
	if len(e.remote.names()) != 0 {
		t.Fatalf("pre-restore não vai ao destino externo: %v", e.remote.names())
	}
}

func TestExternalFailureKeepsTheLocalCopyAndAlerts(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth)
	e.remote.putErr = errors.New("cota cheia")
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto)
	if err == nil || !strings.Contains(err.Error(), "cota cheia") {
		t.Fatalf("err = %v", err)
	}
	if info == nil || !info.Local || info.External {
		t.Fatalf("o backup local deveria existir: %+v", info)
	}
	if len(e.localNames()) != 1 {
		t.Fatalf("locais = %v", e.localNames())
	}
	st, _ := e.svc.Repo.State(ctx, e.app.App)
	if st.LastOKAt != "" || !strings.Contains(st.LastError, "cota cheia") || st.LastErrorAt == "" || st.BusyOp != "" {
		t.Fatalf("estado = %+v", st)
	}
	if !contains(e.alertKinds(), alerts.KindPublishedBackupFailed) {
		t.Fatalf("faltou o alerta: %v", e.alertKinds())
	}
	runs, _ := e.svc.Repo.Runs(ctx, e.app.App, 5)
	if len(runs) != 1 || runs[0].Status != RunFailed || !strings.Contains(runs[0].Error, "cota cheia") {
		t.Fatalf("histórico = %+v", runs)
	}
}

func TestExternalOnlyFailureLeavesNothingBehind(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageExternal)
	e.remote.putErr = errors.New("sem rede")
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto); err == nil {
		t.Fatal("deveria falhar")
	}
	if got := e.localNames(); len(got) != 0 {
		t.Fatalf("não deveria sobrar backup local: %v", got)
	}
	entries, _ := os.ReadDir(e.docker.LocalPublishedBackupDir(e.app.App))
	if len(entries) != 0 {
		t.Fatalf("temporário esquecido: %v", entries)
	}
}

func TestBackupRefusedWhenDisabledUnmanagedOrUnsupported(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	if err := e.svc.Repo.SetEnabled(ctx, e.app.App, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto); !errors.Is(err, ErrDisabled) {
		t.Fatalf("desligado = %v", err)
	}
	if err := e.svc.StartBackup(ctx, e.org, "u1", e.app.App); !errors.Is(err, ErrDisabled) {
		t.Fatalf("StartBackup desligado = %v", err)
	}
	if e.docker.dumps != 0 || len(e.localNames()) != 0 {
		t.Fatal("nada deveria ser copiado")
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageNone || st.CoverageReason != ReasonDisabled {
		t.Fatalf("cobertura = %+v", st)
	}
	_ = e.svc.Repo.SetEnabled(ctx, e.app.App, true)

	e.targets.unmanaged = true
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual); !errors.Is(err, ErrUnmanaged) {
		t.Fatalf("fora do Averitor = %v", err)
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageUnmanaged {
		t.Fatalf("cobertura = %+v", st)
	}
	e.targets.unmanaged = false
	e.pub.noEnvs = true
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual); !errors.Is(err, ErrUnmanaged) {
		t.Fatalf("destino sem variáveis = %v", err)
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageNone || st.CoverageReason != ReasonPublisherNoSuport {
		t.Fatalf("cobertura = %+v", st)
	}
}

func TestTwoBackupsOfTheSameAppDoNotRunTogether(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.docker.gate, e.docker.started = make(chan struct{}), make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() { _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto); done <- err }()
	<-e.docker.started
	if op := e.svc.BusyOp(e.app.App); op != OpBackup {
		t.Fatalf("operação em andamento = %q", op)
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.BusyOp != OpBackup {
		t.Fatalf("estado deveria marcar em andamento: %+v", st)
	}
	if name, _, _ := e.svc.Step(e.app.App); name != "volume" {
		t.Fatalf("etapa = %q", name)
	}
	if _, err := e.svc.Backup(ctx, e.org, "u2", e.app.App, KindManual); !errors.Is(err, ErrBusy) {
		t.Fatalf("segundo backup = %v", err)
	}
	if err := e.svc.StartBackup(ctx, e.org, "u2", e.app.App); !errors.Is(err, ErrBusy) {
		t.Fatalf("StartBackup durante outro = %v", err)
	}
	close(e.docker.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if e.svc.BusyOp(e.app.App) != "" {
		t.Fatal("deveria liberar o app")
	}
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindManual); err != nil {
		t.Fatalf("depois de terminar, outro backup roda: %v", err)
	}
}

func TestBackupOverTheLimitSkipsVolumesButKeepsTheVariables(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.docker.size["/app/data"] = 6 << 30 // acima do padrão de 5 GB
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto)
	if err != nil {
		t.Fatal(err)
	}
	if a := e.openLocal(info.Name); len(a.Manifest.Volumes) != 0 || len(a.Env) != 3 {
		t.Fatalf("só variáveis: %+v", a.Manifest)
	}
	if e.docker.dumps != 0 {
		t.Fatal("nenhum volume deveria ser copiado")
	}
	st, _ := e.svc.Repo.State(ctx, e.app.App)
	if st.Coverage != CoverageOnlyEnv || st.CoverageReason != ReasonOverLimit || st.VolumesBytes == nil || *st.VolumesBytes < 6<<30 {
		t.Fatalf("estado = %+v", st)
	}
	if !contains(e.alertKinds(), alerts.KindPublishedBackupOverLimit) {
		t.Fatalf("faltou o alerta: %v", e.alertKinds())
	}
	// o app com limite maior para ele volta a ser protegido por completo
	lim := int64(10 << 30)
	_ = e.svc.Repo.SetLimit(ctx, e.app.App, &lim)
	e.now = e.now.Add(time.Hour)
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.svc.Repo.State(ctx, e.app.App); st.Coverage != CoverageFull || st.CoverageReason != "" {
		t.Fatalf("depois de subir o limite: %+v", st)
	}
	if e.docker.dumps != 2 {
		t.Fatalf("os dois volumes deveriam ser copiados: %d", e.docker.dumps)
	}
}

func TestBackupRefusedWithoutFreeSpaceBeforeStartingAndLeavesTheAppAlone(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.svc.FreeSpace = func(string) (uint64, error) { return 10 << 20, nil }
	_, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto)
	if !errors.Is(err, ErrNoSpace) {
		t.Fatalf("err = %v", err)
	}
	if e.docker.dumps != 0 || len(e.localNames()) != 0 {
		t.Fatal("nada deveria ter sido copiado")
	}
	if !contains(e.alertKinds(), alerts.KindPublishedBackupFailed) {
		t.Fatalf("faltou o alerta: %v", e.alertKinds())
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.BusyOp != "" || !strings.Contains(st.LastError, "espaço") {
		t.Fatalf("estado = %+v", st)
	}
}

func TestAFailureReadingVariablesOrVolumesFailsTheWholeBackup(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.pub.listErr = errors.New("coolify fora do ar")
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto); err == nil || !strings.Contains(err.Error(), "coolify fora do ar") {
		t.Fatalf("variáveis = %v", err)
	}
	e.pub.listErr = nil
	e.docker.dumpErr["/app/uploads"] = errors.New("auxiliar caiu")
	if _, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto); err == nil || !strings.Contains(err.Error(), "auxiliar caiu") {
		t.Fatalf("volume = %v", err)
	}
	// nenhum backup parcial é apresentado como bom
	if len(e.localNames()) != 0 {
		t.Fatalf("locais = %v", e.localNames())
	}
	if st, _ := e.svc.Repo.State(ctx, e.app.App); st.LastOKAt != "" {
		t.Fatalf("estado = %+v", st)
	}
	// uma montagem que não é pasta (arquivo único) é pulada sem falhar
	e.docker.dumpErr["/app/uploads"] = providers.ErrNotDirectory
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto)
	if err != nil {
		t.Fatal(err)
	}
	if a := e.openLocal(info.Name); len(a.Manifest.Volumes) != 1 || a.Manifest.Volumes[0].Mount != "/app/data" {
		t.Fatalf("manifesto = %+v", a.Manifest)
	}
}

func TestExternalDestinationThatCannotBeMountedFailsAfterKeepingTheLocalCopy(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.useExternal(settings.StorageBoth)
	e.svc.Dest = backupsWithBrokenRemote(e)
	info, err := e.svc.Backup(ctx, e.org, "u1", e.app.App, KindAuto)
	if err == nil || info == nil || !info.Local {
		t.Fatalf("info=%+v err=%v", info, err)
	}
}

func TestCheckAndMeasureUseTheVolumesAndReuseRecentMeasurements(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.docker.size["/app/data"] = 6 << 30
	if err := e.svc.Check(ctx, e.app.App); err == nil {
		t.Fatal("acima do limite deveria recusar")
	} else {
		var le *VolumeLimitError
		if !errors.As(err, &le) || le.UsedBytes < 6<<30 || le.LimitBytes != 5<<30 || !errors.Is(err, ErrVolumeLimit) {
			t.Fatalf("err = %v", err)
		}
	}
	if !contains(e.alertKinds(), alerts.KindPublishedBackupOverLimit) {
		t.Fatalf("a recusa deveria alertar o administrador: %v", e.alertKinds())
	}
	// a medição fica registrada e é reaproveitada por 60 s
	e.docker.size["/app/data"] = 1 << 20
	if err := e.svc.Check(ctx, e.app.App); err == nil {
		t.Fatal("a medição recente deveria ser reaproveitada")
	}
	e.now = e.now.Add(2 * time.Minute)
	if err := e.svc.Check(ctx, e.app.App); err != nil {
		t.Fatalf("depois de 60 s mede de novo e libera: %v", err)
	}
	// o limite do app sobe: libera sem outra medição (FR-024)
	e.docker.size["/app/data"] = 6 << 30
	e.now = e.now.Add(2 * time.Minute)
	lim := int64(8 << 30)
	_ = e.svc.Repo.SetLimit(ctx, e.app.App, &lim)
	if err := e.svc.Check(ctx, e.app.App); err != nil {
		t.Fatalf("com o limite maior deveria liberar: %v", err)
	}
}

func TestCheckNeverBlocksWhenItCannotMeasureOrTheAppIsNotLocal(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.docker.size["/app/data"] = 50 << 30
	e.pub.notLocal = true
	if err := e.svc.Check(ctx, e.app.App); err != nil {
		t.Fatalf("destino remoto não bloqueia: %v", err)
	}
	e.pub.notLocal = false
	e.targets.unmanaged = true
	if err := e.svc.Check(ctx, e.app.App); err != nil {
		t.Fatalf("fora do Averitor não bloqueia: %v", err)
	}
	e.targets.unmanaged = false
	if err := e.svc.Check(ctx, "app-que-nao-existe"); err != nil {
		t.Fatalf("app desconhecido não bloqueia: %v", err)
	}
	// falha de medição: falha abre e é registrada
	e.svc.Docker = brokenMeasure{e.docker}
	e.now = e.now.Add(time.Hour)
	if err := e.svc.Check(ctx, e.app.App); err != nil {
		t.Fatalf("falha de medição não bloqueia: %v", err)
	}
	if !strings.Contains(e.log.String(), "não foi possível medir") {
		t.Fatalf("a falha deveria ser registrada: %s", e.log.String())
	}
	// Stop e leituras nunca passam pelo Gate: o app em execução não é derrubado
	for _, c := range e.pub.called() {
		if c == "Stop" || c == "Restart" {
			t.Fatalf("o limite não derruba o app: %v", e.pub.called())
		}
	}
}

type brokenMeasure struct{ *fakeDocker }

func (brokenMeasure) MeasureMount(context.Context, string, int, providers.Mount) (int64, error) {
	return 0, errors.New("auxiliar sem resposta")
}

var _ = offsite.SectionApps
