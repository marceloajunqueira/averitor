package contract

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/agent"
	"github.com/averitor/averitor/internal/agentclient"
	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

const agentToken = "token-de-teste-com-tamanho-suficiente"

// agentEnv sobe um agente real (HTTPS de teste) sobre um Docker falso e devolve o cliente que a central usaria.
func agentEnv(t *testing.T) (*agentclient.Client, *wshoststest.Fake, *httptest.Server, *agent.Server) {
	t.Helper()
	fake := wshoststest.New()
	fake.Images["img:1"] = true
	srv := &agent.Server{Rt: fake, Token: agentToken, AgentVersion: "test", AIForward: true}
	ts := httptest.NewTLSServer(srv.Handler())
	t.Cleanup(ts.Close)
	c, err := agentclient.New("host1", ts.URL, agentToken, ts.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	return c, fake, ts, srv
}

const app1 = "app00001a"

func TestAgentRuntimeStatusPingAndDockerDown(t *testing.T) {
	c, fake, _, _ := agentEnv(t)
	ctx := context.Background()
	st, err := c.StatusFull(ctx)
	if err != nil || st.APIVersion != agentwire.Version || st.AgentVersion != "test" || !st.DockerOK || st.DockerID != "DOCKER-FAKE" || st.MemTotal != 16<<30 || !st.AIForward {
		t.Fatalf("status = %+v %v", st, err)
	}
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	fake.Down = true
	var un *docker.UnavailableError
	if err := c.Ping(ctx); !errors.As(err, &un) {
		t.Fatalf("Docker fora do ar deveria ser UnavailableError: %v", err)
	}
	if _, err := c.Reconcile(ctx); !errors.As(err, &un) {
		t.Fatalf("Reconcile com Docker fora do ar: %v", err)
	}
}

func TestAgentReportsTheServersCPUAndAnOldAgentReportsNone(t *testing.T) {
	c, fake, _, _ := agentEnv(t)
	ctx := context.Background()
	st, err := c.StatusFull(ctx)
	if err != nil || st.CPUs != 0 || st.CPUPercent != 0 {
		t.Fatalf("sem leitura de CPU o agente informa zero (a tela mostra \"—\"): %+v %v", st, err)
	}
	fake.Info.CPUs, fake.Info.CPUPercent = 4, 37.5
	st, err = c.StatusFull(ctx)
	if err != nil || st.CPUs != 4 || st.CPUPercent != 37.5 {
		t.Fatalf("cpus = %d, percent = %v (%v)", st.CPUs, st.CPUPercent, err)
	}
	info, err := c.Status(ctx)
	if err != nil || info.CPUs != 4 || info.CPUPercent != 37.5 {
		t.Fatalf("o runtime remoto repassa a CPU: %+v %v", info, err)
	}
}

func TestAgentRuntimeStartStopExecAndFiles(t *testing.T) {
	c, fake, _, _ := agentEnv(t)
	ctx := context.Background()
	spec := docker.StartSpec{
		AppID: app1, OrgID: "org1", Image: "img:1", Env: []string{"A=1"}, MemoryB: 2 << 30, NanoCPUs: 1e9,
		Files:  []docker.File{{Name: "ai-key", Data: []byte("sk-secreta"), Mode: 0o600, ContainerPath: "/run/averitor/ai-key"}},
		Caches: []docker.CacheRef{{Kind: "npm", Key: "area12345", ContainerPath: "/var/cache/averitor/npm", EnvVar: "NPM_CONFIG_CACHE"}},
	}
	got, err := c.Start(ctx, spec)
	if err != nil || got.ContainerID != "ctr-"+app1 || got.Network != docker.NetworkName(app1) || got.Addr != docker.Addr(app1) {
		t.Fatalf("Start = %+v %v", got, err)
	}
	seen := fake.Started[app1]
	if seen.Image != "img:1" || seen.MemoryB != 2<<30 || string(fake.Files[app1]["ai-key"]) != "sk-secreta" || seen.Files[0].Mode != 0o600 || seen.Caches[0].EnvVar != "NPM_CONFIG_CACHE" {
		t.Fatalf("o agente recebeu %+v", seen)
	}
	list, err := c.Reconcile(ctx)
	if err != nil || len(list) != 1 || list[0].AppID != app1 || !list[0].Running {
		t.Fatalf("Reconcile = %+v %v", list, err)
	}
	if out, err := c.ExecOutput(ctx, app1, "", []string{"echo", "oi"}, nil); err != nil || out != "ok:echo oi" {
		t.Fatalf("exec = %q %v", out, err)
	}
	fake.ExecFunc = func(string, []string, []byte) (string, error) {
		return "parcial", errors.New("comando terminou com código 2: falhou")
	}
	if out, err := c.ExecOutput(ctx, app1, "", []string{"false"}, nil); err == nil || out != "parcial" || !strings.Contains(err.Error(), "código 2") {
		t.Fatalf("exec com falha = %q %v", out, err)
	}
	if err := c.EnsureDataDir(ctx, app1); err != nil || !fake.DataDirs[app1] {
		t.Fatalf("EnsureDataDir: %v", err)
	}
	if err := c.PrepareWorkdir(ctx, app1, "orcamento"); err != nil || len(fake.Workdirs) != 1 {
		t.Fatalf("PrepareWorkdir: %v", err)
	}
	if err := c.PrepareWorkdir(ctx, app1, "../x"); err == nil {
		t.Fatal("nome de pasta inválido deveria ser recusado pelo agente")
	}
	if s, err := c.Stats(ctx, app1); err != nil || s.MemBytes != 300<<20 {
		t.Fatalf("Stats = %+v %v", s, err)
	}
	if n, err := c.DiskUsage(ctx, app1); err != nil || n != 42<<20 {
		t.Fatalf("DiskUsage = %d %v", n, err)
	}
	if err := c.Stop(ctx, app1); err != nil || fake.Running[app1] || len(fake.Files[app1]) != 0 {
		t.Fatalf("Stop: %v", err)
	}
	if err := c.Stop(ctx, app1); err != nil {
		t.Fatalf("Stop é idempotente: %v", err)
	}
	if _, err := c.Stats(ctx, app1); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Stats de ambiente parado = %v", err)
	}
}

func TestAgentRuntimeStartFailureKeepsExitCodeAndLog(t *testing.T) {
	c, fake, _, _ := agentEnv(t)
	fake.StartErr = &docker.StartError{ExitCode: 137, Log: "sem memória"}
	_, err := c.Start(context.Background(), docker.StartSpec{AppID: app1, Image: "img:1"})
	var se *docker.StartError
	if !errors.As(err, &se) || se.ExitCode != 137 || se.Log != "sem memória" {
		t.Fatalf("erro = %v", err)
	}
}

func TestAgentRuntimeImagesAndBackups(t *testing.T) {
	c, _, _, _ := agentEnv(t)
	ctx := context.Background()
	if err := c.CheckImage(ctx, "img:1"); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckImage(ctx, "img:2"); err == nil {
		t.Fatal("imagem ausente deveria falhar")
	}
	if up, present, err := c.RefreshImage(ctx, "img:1"); err != nil || up || !present {
		t.Fatalf("RefreshImage = %v %v %v", up, present, err)
	}

	name := "20261027T100000Z-manual.tar.gz"
	if err := c.BackupDataDir(ctx, app1, name); err != nil {
		t.Fatal(err)
	}
	list, err := c.ListBackups(ctx, app1)
	if err != nil || len(list) != 1 || list[0].Name != name || list[0].Size != 1234 {
		t.Fatalf("lista = %+v %v", list, err)
	}
	if b, err := c.StatBackup(ctx, app1, name); err != nil || b.Size != 1234 {
		t.Fatalf("stat = %+v %v", b, err)
	}
	if err := c.RestoreDataDir(ctx, app1, name); err != nil {
		t.Fatal(err)
	}
	// o arquivo do backup passa pelo agente em fluxo, nos dois sentidos (backup externo)
	rc, err := c.OpenBackup(ctx, app1, name)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	rc.Close()
	if string(got) != "fake-backup:"+name {
		t.Fatalf("conteúdo do backup = %q", got)
	}
	if _, err := c.OpenBackup(ctx, app1, "20261028T100000Z-manual.tar.gz"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abrir backup inexistente = %v", err)
	}
	if err := c.WriteBackup(ctx, app1, "20261029T100000Z-manual.tar.gz", strings.NewReader("recebido")); err != nil {
		t.Fatal(err)
	}
	if b, err := c.StatBackup(ctx, app1, "20261029T100000Z-manual.tar.gz"); err != nil || b.Size != int64(len("recebido")) {
		t.Fatalf("stat do recebido = %+v %v", b, err)
	}
	_ = c.RemoveBackup(ctx, app1, "20261029T100000Z-manual.tar.gz")
	if err := c.RemoveBackup(ctx, app1, name); err != nil {
		t.Fatal(err)
	}
	if _, err := c.StatBackup(ctx, app1, name); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("depois de remover = %v", err)
	}
	if err := c.BackupDataDir(ctx, app1, "../x"); err == nil {
		t.Fatal("nome de backup inválido deveria ser recusado")
	}
	_ = c.BackupDataDir(ctx, app1, name)
	if err := c.RemoveAllBackups(ctx, app1); err != nil {
		t.Fatal(err)
	}
	if list, _ := c.ListBackups(ctx, app1); len(list) != 0 {
		t.Fatalf("depois de apagar tudo: %+v", list)
	}
	if err := c.RemoveDataDir(ctx, app1); err != nil {
		t.Fatal(err)
	}
}

func TestAgentRejectsInvalidIDsAndBadTokens(t *testing.T) {
	c, _, ts, _ := agentEnv(t)
	ctx := context.Background()
	for _, bad := range []string{"../etc", "AB", "app/../x", "a b c d e f g h", ""} {
		if err := c.Stop(ctx, bad); err == nil {
			t.Errorf("id %q deveria ser recusado", bad)
		}
	}
	wrong, _ := agentclient.New("h", ts.URL, "outro-token", ts.Client().Transport)
	if _, err := wrong.StatusFull(ctx); !errors.Is(err, agentclient.ErrBadCredentials) {
		t.Fatalf("token errado = %v", err)
	}
	// depois de muitas falhas, a origem é bloqueada (429); o token certo continua passando (a central não é trancada para fora)
	for i := 0; i < 12; i++ {
		_, _ = wrong.StatusFull(ctx)
	}
	req, _ := http.NewRequest("GET", ts.URL+"/v1/status", nil)
	req.Header.Set("Authorization", "Bearer outro-token")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("origem bloqueada = %d", resp.StatusCode)
	}
	if body, _ := io.ReadAll(resp.Body); strings.Contains(string(body), agentToken) {
		t.Fatal("o corpo de erro não pode conter o token")
	}
}

func TestAgentHostUnreachableIsReportedAsUnavailable(t *testing.T) {
	c, _, ts, _ := agentEnv(t)
	ts.Close()
	var hu *wshosts.HostUnavailableError
	if err := c.Ping(context.Background()); !errors.As(err, &hu) || !errors.Is(err, wshosts.ErrHostUnavailable) {
		t.Fatalf("agente parado = %v", err)
	}
	if strings.Contains(hu.Error(), "127.0.0.1") || strings.Contains(hu.Error(), agentToken) {
		t.Fatalf("o erro não pode expor endereço nem token: %v", hu)
	}
}

func TestAgentWebProxyForwardsHTTPWithOriginalHostAndNeverTheToken(t *testing.T) {
	c, _, ts, srv := agentEnv(t)
	var got struct {
		path, host, token, xff string
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path, got.host, got.token = r.URL.RequestURI(), r.Host, r.Header.Get(agentwire.HeaderToken)
		_, _ = w.Write([]byte("editor"))
	}))
	defer backend.Close()
	bu, _ := url.Parse(backend.URL)
	srv.WebTarget = func(id string, port int) string {
		if id != app1 || port != 13337 {
			t.Errorf("destino inesperado %s:%d", id, port)
		}
		return bu.Host
	}

	rp := c.Transport(app1)
	req, _ := http.NewRequest("GET", "http://"+docker.Addr(app1)+"/login?x=1", nil)
	req.Host = "averitor.example.com"
	resp, err := rp.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "editor" || got.path != "/login?x=1" || got.host != "averitor.example.com" || got.token != "" {
		t.Fatalf("o editor viu %+v (resposta %q)", got, body)
	}

	// sem o token, o proxy recusa
	bad := ts.Client()
	r2, _ := http.NewRequest("GET", ts.URL+"/v1/apps/"+app1+"/web/13337/", nil)
	resp2, err := bad.Do(r2)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("sem token = %d", resp2.StatusCode)
	}
	// porta inválida
	r3, _ := http.NewRequest("GET", ts.URL+"/v1/apps/"+app1+"/web/99999/", nil)
	r3.Header.Set("X-Averitor-Token", agentToken)
	resp3, _ := bad.Do(r3)
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusForbidden {
		t.Fatalf("porta inválida = %d", resp3.StatusCode)
	}
}

func TestAgentTerminalOverWebSocket(t *testing.T) {
	c, fake, _, _ := agentEnv(t)
	ctx := context.Background()
	tty, err := c.OpenTTY(ctx, app1, []string{"/bin/bash", "-l"}, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	if _, err := tty.Write([]byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	_ = time.AfterFunc(5*time.Second, func() { _ = tty.Close() })
	n, err := tty.Read(buf)
	if err != nil || string(buf[:n]) != "eco:ls\n" {
		t.Fatalf("eco = %q %v", buf[:n], err)
	}
	if err := tty.Resize(ctx, 120, 40); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ttys := fake.OpenedTTYs(); len(ttys) == 1 {
			if r := ttys[0].Resized(); len(r) == 1 && r[0] == [2]uint{120, 40} {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("o agente não repassou o redimensionamento do terminal")
}

func TestAgentCopiesAFolderBetweenHostsInTwoPhases(t *testing.T) {
	src, srcFake, _, _ := agentEnv(t)
	dst, dstFake, _, _ := agentEnv(t)
	ctx := context.Background()
	var data bytes.Buffer
	tw := tar.NewWriter(&data)
	for _, f := range []struct{ n, b string }{{"a.txt", "codigo"}, {"b/c.txt", "mais"}} {
		_ = tw.WriteHeader(&tar.Header{Name: f.n, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(f.b))})
		_, _ = tw.Write([]byte(f.b))
	}
	_ = tw.Close()
	srcFake.Data[app1] = data.Bytes()

	// a central lê da origem e escreve no destino em streaming, contando o que passa
	pr, pw := io.Pipe()
	counter := docker.NewCounter()
	exportErr := make(chan error, 1)
	go func() {
		err := src.ExportData(ctx, app1, docker.KindData, io.MultiWriter(counter, pw))
		_ = pw.CloseWithError(err)
		exportErr <- err
	}()
	got, err := dst.ImportData(ctx, app1, docker.KindData, pr)
	if err != nil || <-exportErr != nil {
		t.Fatalf("copiar: %v", err)
	}
	want, err := counter.Finish(nil)
	if err != nil || got.Files != want.Files || got.Bytes != want.Bytes || want.Files != 2 || want.Bytes != 10 {
		t.Fatalf("manifesto: destino %+v, origem %+v (%v)", got, want, err)
	}
	// a pasta só vira a do ambiente no commit
	if len(dstFake.Data[app1]) != 0 || len(dstFake.Staged[app1]) == 0 {
		t.Fatal("antes do commit só existe a pasta de preparo")
	}
	if err := dst.CommitImport(ctx, app1, docker.KindData); err != nil || !bytes.Equal(dstFake.Data[app1], data.Bytes()) {
		t.Fatalf("commit: %v", err)
	}
	if err := dst.CommitImport(ctx, app1, docker.KindData); err == nil {
		t.Fatal("sem pasta de preparo o commit deve falhar")
	}
	if err := dst.DiscardImport(ctx, app1, docker.KindData); err != nil {
		t.Fatal(err)
	}

	// uma origem que falha no meio é erro para quem lê (nunca um fluxo "completo")
	srcFake.ExportErr = errors.New("disco ilegível")
	var sink bytes.Buffer
	if err := src.ExportData(ctx, app1, docker.KindData, &sink); err == nil {
		t.Fatal("a falha da origem precisa chegar ao cliente")
	}
}

// A pasta de backups viaja como kind=backups, com o mesmo preparo e commit, sem tocar a pasta de dados; o agente anuncia a capacidade.
func TestAgentCopiesBackupsAsAKindAndAdvertisesIt(t *testing.T) {
	src, srcFake, _, _ := agentEnv(t)
	dst, dstFake, ts, _ := agentEnv(t)
	ctx := context.Background()
	st, err := dst.StatusFull(ctx)
	if err != nil || !slices.Contains(st.Features, agentwire.FeatureCopyKind) {
		t.Fatalf("features = %v %v", st.Features, err)
	}
	var data bytes.Buffer
	tw := tar.NewWriter(&data)
	_ = tw.WriteHeader(&tar.Header{Name: "2026-10-27.tar.gz", Typeflag: tar.TypeReg, Mode: 0o600, Size: 5})
	_, _ = tw.Write([]byte("12345"))
	_ = tw.Close()
	srcFake.BackupData = map[string][]byte{app1: data.Bytes()}
	srcFake.Data[app1] = []byte("não deve ser copiado como backup")

	var sink bytes.Buffer
	if err := src.ExportData(ctx, app1, docker.KindBackups, &sink); err != nil || !bytes.Equal(sink.Bytes(), data.Bytes()) {
		t.Fatalf("exportar backups: %v", err)
	}
	got, err := dst.ImportData(ctx, app1, docker.KindBackups, bytes.NewReader(sink.Bytes()))
	if err != nil || got.Files != 1 || got.Bytes != 5 {
		t.Fatalf("importar backups: %+v %v", got, err)
	}
	if len(dstFake.BackupData[app1]) != 0 || len(dstFake.Data[app1]) != 0 {
		t.Fatal("antes do commit nada é a pasta viva")
	}
	if err := dst.CommitImport(ctx, app1, docker.KindBackups); err != nil || !bytes.Equal(dstFake.BackupData[app1], data.Bytes()) || len(dstFake.Data[app1]) != 0 {
		t.Fatalf("commit dos backups: %v", err)
	}
	// um app sem backups exporta um tar vazio e a conferência conta zero arquivos
	srcFake.BackupData = nil
	sink.Reset()
	if err := src.ExportData(ctx, app1, docker.KindBackups, &sink); err != nil {
		t.Fatal(err)
	}
	c := docker.NewCounter()
	_, _ = c.Write(sink.Bytes())
	if m, err := c.Finish(nil); err != nil || m.Files != 0 {
		t.Fatalf("tar vazio: %+v %v", m, err)
	}

	// kind desconhecido é 400
	req, _ := http.NewRequest("GET", ts.URL+"/v1/apps/"+app1+"/export?kind=banana", nil)
	req.Header.Set("Authorization", "Bearer "+agentToken)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("kind inválido = %d", resp.StatusCode)
	}
}

func TestAgentOriginAllowListIsTranslatedToErrOriginForbidden(t *testing.T) {
	c, _, ts, srv := agentEnv(t)
	ctx := context.Background()
	srv.Allow, _ = agent.ParseAllow("203.0.113.10") // o pedido do teste vem de 127.0.0.1
	if _, err := c.StatusFull(ctx); !errors.Is(err, agentclient.ErrOriginForbidden) {
		t.Fatalf("origem fora da lista deveria virar ErrOriginForbidden: %v", err)
	}
	wrong, _ := agentclient.New("host1", ts.URL, "token-errado-com-tamanho-suficiente", ts.Client().Transport)
	if _, err := wrong.StatusFull(ctx); !errors.Is(err, agentclient.ErrOriginForbidden) {
		t.Fatalf("a origem vale antes do token: %v", err)
	}
	srv.Allow, _ = agent.ParseAllow("127.0.0.1,203.0.113.10")
	if _, err := c.StatusFull(ctx); err != nil {
		t.Fatalf("origem autorizada: %v", err)
	}
	if _, err := wrong.StatusFull(ctx); !errors.Is(err, agentclient.ErrBadCredentials) {
		t.Fatalf("origem autorizada com token errado continua sendo token inválido: %v", err)
	}
}
