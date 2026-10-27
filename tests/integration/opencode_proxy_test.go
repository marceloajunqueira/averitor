package integration

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/recipes"
)

// Portão G1 com o Go de verdade: o proxy reescreve a interface do OpenCode (binário real, OPENCODE_BIN) para viver sob
// /w/{slug}/. Sem o binário o teste é pulado.
func TestProxyRewritesTheRealOpenCodeInterface(t *testing.T) {
	bin := opencodeBin(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	home := t.TempDir()
	cmd := exec.Command(bin, "web", "--hostname", "127.0.0.1", "--port", fmt.Sprint(port))
	cmd.Dir = home
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home+"/.config", "OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_DISABLE_MODELS_FETCH=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(60 * time.Second)
	client := &http.Client{Timeout: 3 * time.Second}
	for {
		if resp, err := client.Get("http://" + addr + "/global/health"); err == nil {
			_ = resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("o OpenCode não respondeu em 60 s")
		}
		time.Sleep(500 * time.Millisecond)
	}

	e := newProxyEnv(t)
	e.px.Recipes = recipes.NewRepo(e.d)
	e.px.Addr = func(string) string { return addr }
	e.useAgent(t, recipes.AgentOpenCode)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	get := func(path, accept string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Accept", accept)
		r.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		e.px.ServeHTTP(rec, asMaria(e, r))
		return rec
	}

	page := get("/w/orcamento/", "text/html")
	html := page.Body.String()
	if page.Code != 200 || !strings.Contains(html, "var P = '/w/orcamento'") {
		t.Fatalf("página = %d\n%.400s", page.Code, html)
	}
	// o armazenamento do navegador fica separado por app (todos os ambientes dividem a origem)
	if want := `var NS = 'averitor:' + "` + e.app.ID + `" + ':'`; !strings.Contains(html, want) {
		t.Errorf("o shim não separa o armazenamento pelo app: falta %q", want)
	}
	// nenhuma referência de src/href na raiz do domínio sobrou
	var left []string
	for _, ref := range regexp.MustCompile(`\s(?:src|href)="(/[^"]*)"`).FindAllStringSubmatch(html, -1) {
		if !strings.HasPrefix(ref[1], "/w/orcamento/") && !strings.HasPrefix(ref[1], "//") {
			left = append(left, ref[1])
		}
	}
	if len(left) > 0 {
		t.Fatalf("sobraram caminhos absolutos: %v", left)
	}
	if page.Header().Get("Content-Security-Policy") != "" {
		t.Error("a CSP do agente bloquearia o script injetado")
	}
	for _, asset := range regexp.MustCompile(`(?:src|href)="(/w/orcamento/assets/[^"]+\.(?:js|css))"`).FindAllStringSubmatch(html, -1) {
		res := get(asset[1], "*/*")
		if res.Code != 200 {
			t.Errorf("%s = %d", asset[1], res.Code)
		}
		if strings.HasSuffix(asset[1], ".css") {
			var left []string
			for _, ref := range regexp.MustCompile(`url\((['"]?)(/[^'")]*)`).FindAllStringSubmatch(res.Body.String(), -1) {
				if !strings.HasPrefix(ref[2], "/w/orcamento/") && !strings.HasPrefix(ref[2], "//") {
					left = append(left, ref[2])
				}
			}
			if len(left) > 0 {
				t.Errorf("CSS com url(/...) sem prefixo: %v", left[:min(3, len(left))])
			}
		}
	}
	if health := get("/w/orcamento/global/health", "*/*"); health.Code != 200 || !strings.Contains(health.Body.String(), "healthy") {
		t.Errorf("health = %d %s", health.Code, health.Body)
	}
}
