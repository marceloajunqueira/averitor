package proxy

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func chatResp(ct, body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {ct}, "Content-Security-Policy": {"default-src 'self'"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestRewriteChatScopesBrowserStorageByApp(t *testing.T) {
	resp := chatResp("text/html; charset=utf-8", `<html><head><script src="/assets/a.js"></script></head></html>`)
	if err := rewriteChat(resp, "/w/vendas", "01HXAPPVENDAS"); err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	html := string(raw)
	for _, want := range []string{
		`var P = '/w/vendas'`,
		`var NS = 'averitor:' + "01HXAPPVENDAS" + ':'`,
		`src="/w/vendas/assets/a.js"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %q no HTML reescrito", want)
		}
	}
	if strings.Contains(html, "__APP__") || strings.Contains(html, "__PREFIX__") {
		t.Error("sobrou marcador sem substituir")
	}
	if resp.Header.Get("Content-Security-Policy") != "" {
		t.Error("a CSP do agente bloquearia o shim")
	}
}

func TestRewriteChatEscapesAppID(t *testing.T) {
	resp := chatResp("text/html", `<html><head></head></html>`)
	if err := rewriteChat(resp, "/w/x", `a"</script><script>alert(1)//`); err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	if strings.Count(string(raw), "</script>") != 1 {
		t.Errorf("o ID do app escapou do <script>:\n%s", raw)
	}
}
