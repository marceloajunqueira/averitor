package integration

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/workspaces"
)

// procLine é uma linha de /proc/net/tcp de uma porta em escuta (loopback = só em localhost).
func procLine(port int, loopback bool) string {
	addr := "00000000"
	if loopback {
		addr = "0100007F"
	}
	return fmt.Sprintf("   0: %s:%04X 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 12345 1 0000000000000000 100 0 0 10 0\n", addr, port)
}

const procHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

// previewEnv liga o ambiente com as portas simuladas: listing é o /proc/net/tcp e open diz quais portas atendem.
func previewEnv(t *testing.T, recipePort int, listing string, open ...int) *actionsEnv {
	t.Helper()
	e := newActionsEnv(t)
	e.setPreview(t, "streamlit run app.py --server.port={{preview.port}}", recipePort)
	rt := e.svc.Runtime.(*localRuntime)
	rt.listing = listing
	e.svc.Probe = func(_ context.Context, addr string) bool {
		for _, p := range open {
			if strings.HasSuffix(addr, fmt.Sprintf(":%d", p)) {
				return true
			}
		}
		return false
	}
	// as portas são simuladas: uma porta aberta vale como app HTTP (os testes trocam Probe conforme o cenário)
	e.svc.Speaks = func(ctx context.Context, addr string) bool {
		if e.svc.Probe != nil {
			return e.svc.Probe(ctx, addr)
		}
		// sem sonda simulada (testes com um servidor de verdade): a sonda HTTP é a real
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/", nil)
		if err != nil {
			return false
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return true
	}
	return e
}

func TestPreviewFollowsThePortTheAppDeclaresOverTheRecipe(t *testing.T) {
	e := previewEnv(t, 8501, procHeader+procLine(13337, false)+procLine(5000, false)+procLine(8501, false), 5000, 8501)
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, false); res.State != workspaces.PreviewRunning {
		t.Fatalf("a porta da Receita está aberta = %+v", res)
	}
	if got := e.svc.PreviewPortFor(e.ctx, e.app); got != 8501 {
		t.Fatalf("sem dica vale a porta da Receita: %d", got)
	}
	write(t, filepath.Join(e.work, ".averitor", "preview.json"), `{"port": 5000}`)
	e.advance(10 * time.Second)
	if got := e.svc.PreviewPortFor(e.ctx, e.app); got != 5000 {
		t.Fatalf("a dica do app vence: %d", got)
	}
}

func TestPreviewFindsTheOnlyListeningPortWhenTheRecipePortIsClosed(t *testing.T) {
	e := previewEnv(t, 8501, procHeader+procLine(13337, false)+procLine(22, false)+procLine(5000, false), 5000)
	res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, false)
	if res.State != workspaces.PreviewRunning || res.URL != "/w/orcamento/preview/" {
		t.Fatalf("um app só em escuta = %+v", res)
	}
	if got := e.svc.PreviewPortFor(e.ctx, e.app); got != 5000 {
		t.Fatalf("porta = %d", got)
	}
}

func TestPreviewIgnoresTheAgentPortAndSystemPorts(t *testing.T) {
	e := previewEnv(t, 8501, procHeader+procLine(13337, false)+procLine(22, false), 13337, 22)
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, false); res.State == workspaces.PreviewRunning {
		t.Fatalf("a porta do agente nunca é a prévia: %+v", res)
	}
	if got := e.svc.PreviewPortFor(e.ctx, e.app); got != 0 {
		t.Fatalf("porta = %d", got)
	}
}

func TestPreviewForwardsAnAppThatListensOnlyOnLocalhost(t *testing.T) {
	e := previewEnv(t, 8501, procHeader+procLine(13337, false)+procLine(8501, true))
	rt := e.svc.Runtime.(*localRuntime)
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, false); res.State != workspaces.PreviewLocalOnly {
		t.Fatalf("sondar não inicia nada = %+v", res)
	}
	if len(rt.forwards) != 0 {
		t.Fatalf("o encaminhador só sobe ao clicar: %v", rt.forwards)
	}
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, true); res.State != workspaces.PreviewStarting || len(rt.forwards) != 1 || rt.forwards[0] != "8501>18501" {
		t.Fatalf("clicar sobe o encaminhador = %+v %v", res, rt.forwards)
	}
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, true); res.State != workspaces.PreviewStarting || len(rt.forwards) != 1 {
		t.Fatalf("não sobe duas vezes enquanto espera = %+v %v", res, rt.forwards)
	}
	// o encaminhador abriu a porta 18501 para a rede do ambiente: a prévia segue por ela
	rt.listing = procHeader + procLine(13337, false) + procLine(8501, true) + procLine(18501, false)
	e.svc.Probe = func(_ context.Context, addr string) bool { return strings.HasSuffix(addr, ":18501") }
	res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, false)
	if res.State != workspaces.PreviewRunning || e.svc.PreviewPortFor(e.ctx, e.app) != 18501 {
		t.Fatalf("depois do encaminhador = %+v porta %d", res, e.svc.PreviewPortFor(e.ctx, e.app))
	}
	// qualquer porta que escute só em localhost, sem dica nem Receita, também é encaminhada
	e2 := previewEnv(t, 0, procHeader+procLine(13337, false)+procLine(5000, true))
	if res, _ := e2.svc.Preview(e2.ctx, e2.maria, e2.app.ID, true); res.State != workspaces.PreviewStarting {
		t.Fatalf("flask em 127.0.0.1 = %+v", res)
	}
	if got := e2.svc.Runtime.(*localRuntime).forwards; len(got) != 1 || got[0] != "5000>15000" {
		t.Fatalf("encaminhador = %v", got)
	}
}

func TestPreviewReportsLocalOnlyWhenTheForwarderCannotStart(t *testing.T) {
	e := previewEnv(t, 8501, procHeader+procLine(13337, false)+procLine(8501, true))
	e.svc.Runtime.(*localRuntime).realForward = true
	t.Setenv("PATH", t.TempDir()) // sem python3 nem sh de verdade: o comando falha
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, true); res.State != workspaces.PreviewLocalOnly {
		t.Fatalf("sem como encaminhar = %+v", res)
	}
}

func TestForwarderReallyRelaysALocalhostOnlyApp(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 não instalado")
	}
	var local int
	for {
		if local = freePort(t); local+10000 <= 65535 {
			break
		}
	}
	app := http.Server{Addr: fmt.Sprintf("127.0.0.1:%d", local), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("oi " + r.URL.Path))
	})}
	go func() { _ = app.ListenAndServe() }()
	t.Cleanup(func() { _ = app.Close() })

	e := previewEnv(t, local, "")
	rt := e.svc.Runtime.(*localRuntime)
	rt.realForward, rt.listing, rt.onlyPorts = true, "", []int{local, local + 10000}
	e.svc.Probe = nil
	t.Cleanup(func() {
		if pid := strings.TrimSpace(e.read(t, fmt.Sprintf(".averitor/forward-%d.pid", local+10000))); pid != "" {
			_ = exec.Command("kill", pid).Run()
		}
	})
	waitFor := func(want string) *workspaces.PreviewResult {
		deadline := time.Now().Add(10 * time.Second)
		for {
			res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, want == "start")
			if res.State == workspaces.PreviewRunning || time.Now().After(deadline) {
				return res
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	if res := waitFor("start"); res.State != workspaces.PreviewRunning {
		t.Fatalf("a prévia não abriu pelo encaminhador: %+v", res)
	}
	port := e.svc.PreviewPortFor(e.ctx, e.app)
	if port != local+10000 {
		t.Fatalf("porta = %d, esperava %d", port, local+10000)
	}
	resp, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/caminho", port))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if string(b) != "oi /caminho" {
		t.Fatalf("o encaminhador devolveu %q", b)
	}
}

// servingEnv liga o ambiente com o app da Receita de pé numa porta (simulada) e anota os comandos de início da prévia.
func servingEnv(t *testing.T) (*actionsEnv, int) {
	t.Helper()
	port := freePort(t)
	e := previewEnv(t, port, procHeader+procLine(13337, false)+procLine(port, false), port)
	e.svc.Runtime.(*localRuntime).recordStarts = true
	return e, port
}

// startFlags devolve a porta a liberar e o sinal de reinício do último comando de início da prévia.
func startFlags(t *testing.T, rt *localRuntime) (port, restart string) {
	t.Helper()
	if len(rt.previewStarts) == 0 {
		t.Fatal("o app da prévia não foi iniciado")
	}
	cmd := rt.previewStarts[len(rt.previewStarts)-1]
	return cmd[len(cmd)-3], cmd[len(cmd)-1]
}

func TestRestartPreviewRestartsAnAppThatIsAlreadyRunning(t *testing.T) {
	e, port := servingEnv(t)
	rt := e.svc.Runtime.(*localRuntime)
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, true); res.State != workspaces.PreviewRunning || len(rt.previewStarts) != 0 {
		t.Fatalf("Pré-visualizar não reinicia o app que já está de pé = %+v %v", res, rt.previewStarts)
	}
	res, err := e.svc.RestartPreview(e.ctx, e.maria, e.app.ID)
	if err != nil || res.State != workspaces.PreviewStarting {
		t.Fatalf("reiniciar = %+v %v", res, err)
	}
	if p, restart := startFlags(t, rt); p != fmt.Sprint(port) || restart != "1" || len(rt.previewStarts) != 1 {
		t.Fatalf("porta liberada %q, reinício %q, inícios %d", p, restart, len(rt.previewStarts))
	}
}

func TestRestartPreviewWithoutStartCommandDoesNothing(t *testing.T) {
	e, _ := servingEnv(t)
	e.setPreview(t, "", 0)
	rt := e.svc.Runtime.(*localRuntime)
	res, err := e.svc.RestartPreview(e.ctx, e.maria, e.app.ID)
	if err != nil || res.State == workspaces.PreviewStarting || len(rt.previewStarts) != 0 {
		t.Fatalf("sem comando de início = %+v %v", res, err)
	}
}

func TestSavingLocalEnvRestartsARunningPreview(t *testing.T) {
	e, _ := servingEnv(t)
	rt := e.svc.Runtime.(*localRuntime)
	res, err := e.svc.SaveLocalEnv(e.ctx, e.maria, e.app.ID, []workspaces.LocalVar{{Name: "API_URL", Value: "https://x"}})
	if err != nil || !res.Restarted || len(rt.previewStarts) != 1 {
		t.Fatalf("salvar com o app rodando = %+v %v inícios %d", res, err, len(rt.previewStarts))
	}
}

func TestSavingLocalEnvDoesNotStartAStoppedPreview(t *testing.T) {
	e := previewEnv(t, 8501, procHeader+procLine(13337, false))
	rt := e.svc.Runtime.(*localRuntime)
	rt.recordStarts = true
	res, err := e.svc.SaveLocalEnv(e.ctx, e.maria, e.app.ID, []workspaces.LocalVar{{Name: "API_URL", Value: "https://x"}})
	if err != nil || res.Restarted || len(rt.previewStarts) != 0 {
		t.Fatalf("salvar com o app parado = %+v %v inícios %d", res, err, len(rt.previewStarts))
	}
}
