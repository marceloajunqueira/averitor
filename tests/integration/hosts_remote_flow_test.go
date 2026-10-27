package integration

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/agent"
	"github.com/averitor/averitor/internal/agentclient"
	"github.com/averitor/averitor/internal/platformdb"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

// Um ambiente num host remoto, de ponta a ponta: central (roteador) → cliente → agente HTTPS → "Docker" do host.
func TestRemoteEnvironmentEndToEndThroughTheAgent(t *testing.T) {
	ctx := context.Background()
	plat, err := platformdb.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer plat.Close()
	store := &wshosts.Store{DB: plat, DefaultLimitPct: 90}
	_ = store.EnsureLocal(ctx)

	remote := wshoststest.New()
	srv := &agent.Server{Rt: remote, Token: hostToken, AgentVersion: "test"}
	ts := httptest.NewTLSServer(srv.Handler())
	defer ts.Close()

	// o "editor" do ambiente: um servidor HTTP no lugar do contêiner
	var seen struct{ path, host, token string }
	editor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.path, seen.host, seen.token = r.URL.RequestURI(), r.Host, r.Header.Get("X-Averitor-Token")
		_, _ = w.Write([]byte("editor-ok"))
	}))
	defer editor.Close()
	eu, _ := url.Parse(editor.URL)
	srv.WebTarget = func(string, int) string { return eu.Host }

	router := &wshosts.Router{Store: store, Local: wshoststest.New()}
	router.Dial = func(h *wshosts.Host) (wshosts.HostRuntime, error) {
		return agentclient.New(h.ID, ts.URL, hostToken, ts.Client().Transport)
	}
	h := &wshosts.Host{Name: "vps-2", Address: ts.URL}
	_ = store.Create(ctx, h)
	_ = store.SetState(ctx, h.ID, wshosts.StateAvailable)
	const app = "remoteapp1"
	if _, err := plat.Write.Exec(`INSERT INTO host_placements (tenant_id, app_id, host_id, running, placed_at, updated_at) VALUES ('t', ?, ?, 0, 'x', 'x')`, app, h.ID); err != nil {
		t.Fatal(err)
	}

	// ligar: os arquivos de execução (com a credencial de IA) vão no pedido e ficam no host do ambiente
	started, err := router.Start(ctx, docker.StartSpec{
		AppID: app, OrgID: "t", Image: "img:1", MemoryB: 512 << 20,
		Files: []docker.File{{Name: "ai-key", Data: []byte("AVT-credencial-do-ambiente"), Mode: 0o600, ContainerPath: "/run/averitor/ai-key"}},
	})
	if err != nil || started.Addr != docker.Addr(app) {
		t.Fatalf("Start = %+v %v", started, err)
	}
	if string(remote.Files[app]["ai-key"]) != "AVT-credencial-do-ambiente" {
		t.Fatal("o arquivo deveria estar no host remoto")
	}

	// o editor: o proxy da central usa o transporte do agente, e o editor vê o Host público e nunca o token
	tr := router.Transport(app)
	if tr == nil {
		t.Fatal("um ambiente remoto precisa de transporte do agente")
	}
	req, _ := http.NewRequest("GET", "http://"+docker.Addr(app)+"/login?x=1", nil)
	req.Host = "averitor.acme.com"
	resp, err := tr.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "editor-ok" || seen.path != "/login?x=1" || seen.host != "averitor.acme.com" || seen.token != "" {
		t.Fatalf("o editor viu %+v (%q)", seen, body)
	}
	if router.Transport("semcoloca1") != nil {
		t.Fatal("o servidor local fala direto pela rede do ambiente")
	}

	// a sonda de porta da prévia roda dentro do host
	_, portStr, _ := net.SplitHostPort(eu.Host)
	if !router.PortOpen(ctx, net.JoinHostPort("averitor-ws-"+app, portStr)) {
		t.Fatal("a porta do editor de teste está aberta")
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	cu, _ := url.Parse(closed.URL)
	closed.Close()
	srv.WebTarget = func(string, int) string { return cu.Host }
	if router.PortOpen(ctx, net.JoinHostPort("averitor-ws-"+app, strconv.Itoa(8080))) {
		t.Fatal("porta fechada")
	}

	// comandos e terminal
	if out, err := router.ExecOutput(ctx, app, "", []string{"echo", "oi"}, nil); err != nil || out != "ok:echo oi" {
		t.Fatalf("exec = %q %v", out, err)
	}
	tty, err := router.OpenTTY(ctx, app, []string{"/bin/bash", "-l"}, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = tty.Write([]byte("ls\n"))
	buf := make([]byte, 32)
	n, _ := tty.Read(buf)
	_ = tty.Close()
	if !strings.HasPrefix(string(buf[:n]), "eco:ls") {
		t.Fatalf("terminal = %q", buf[:n])
	}

	// desligar apaga os arquivos no host; o host cai e a central responde na hora, sem esperar a rede
	if err := router.Stop(ctx, app); err != nil || len(remote.Files[app]) != 0 {
		t.Fatalf("Stop: %v (arquivos %v)", err, remote.Files[app])
	}
	ts.Close()
	_, _ = store.RecordFailure(ctx, h.ID, "caiu", 1)
	var un *wshosts.HostUnavailableError
	if _, err := router.ExecOutput(ctx, app, "", []string{"x"}, nil); !errors.As(err, &un) {
		t.Fatalf("host indisponível = %v", err)
	}
}
