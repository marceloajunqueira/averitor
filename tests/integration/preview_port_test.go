package integration

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/workspaces"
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
	write(t, filepath.Join(e.work, ".craftero", "preview.json"), `{"port": 5000}`)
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

func TestPreviewExplainsAnAppThatListensOnlyOnLocalhost(t *testing.T) {
	e := previewEnv(t, 8501, procHeader+procLine(13337, false)+procLine(8501, true))
	for _, start := range []bool{false, true} {
		if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, start); res.State != workspaces.PreviewLocalOnly {
			t.Fatalf("start=%v: %+v", start, res)
		}
	}
	// qualquer porta que escute só em localhost, sem dica nem Receita, também é explicada
	e2 := previewEnv(t, 0, procHeader+procLine(13337, false)+procLine(5000, true))
	if res, _ := e2.svc.Preview(e2.ctx, e2.maria, e2.app.ID, false); res.State != workspaces.PreviewLocalOnly {
		t.Fatalf("flask em 127.0.0.1 = %+v", res)
	}
}
