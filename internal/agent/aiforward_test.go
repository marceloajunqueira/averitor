package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAIForwarderCarriesOnlyTheCredentialAndTheBody(t *testing.T) {
	var got struct {
		path, auth, cookie, host, body string
	}
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.path, got.auth, got.cookie, got.host, got.body = r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("Cookie"), r.Host, string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: oi\n\n"))
	}))
	defer up.Close()

	h, err := AIForwarder(up.URL+"/", up.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	fw := httptest.NewServer(h)
	defer fw.Close()

	req, _ := http.NewRequest("POST", fw.URL+"/v1/chat/completions?x=1", strings.NewReader(`{"m":1}`))
	req.Header.Set("Authorization", "Bearer AVT-credencial")
	req.Header.Set("Cookie", "averitor_session=segredo")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(out) != "data: oi\n\n" {
		t.Fatalf("resposta = %q", out)
	}
	if got.path != "/v1/chat/completions?x=1" || got.auth != "Bearer AVT-credencial" || got.body != `{"m":1}` {
		t.Fatalf("o proxy de IA recebeu %+v", got)
	}
	if got.cookie != "" {
		t.Fatalf("cookies não devem seguir: %q", got.cookie)
	}
}

func TestAIForwarderNeedsAnHTTPSUpstream(t *testing.T) {
	for _, bad := range []string{"", "http://ai.example.com", "ai.example.com", "https://"} {
		if _, err := AIForwarder(bad); err == nil {
			t.Errorf("%q deveria ser recusado", bad)
		}
	}
}
