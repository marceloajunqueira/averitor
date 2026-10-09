package providers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type traceLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *traceLog) add(level, msg string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, level+" "+msg)
}

func (l *traceLog) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func TestHTMLWhereJSONIsExpectedShowsWhatTheServerAnswered(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body>Login do painel</body></html>"))
	}))
	defer srv.Close()
	var log traceLog
	ctx := WithTrace(context.Background(), log.add)
	var out []map[string]any
	err := NewHTTP("coolify", srv.URL, nil).Expect(ctx, "ensure_project", http.MethodGet, "/api/v1/projects", nil, &out)
	if err == nil || !strings.Contains(err.Error(), "resposta inesperada (text/html)") {
		t.Fatalf("erro = %v", err)
	}
	got := log.text()
	for _, want := range []string{"GET " + srv.URL + "/api/v1/projects → 200", "text/html", "Login do painel"} {
		if !strings.Contains(got, want) {
			t.Errorf("o registro deveria ter %q:\n%s", want, got)
		}
	}
}

func TestErrorBodiesAreLoggedWithoutSecrets(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"nome já usado","token":"abc123segredo","key":"ghp_abcdefghijkl1234"}`))
	}))
	defer srv.Close()
	var log traceLog
	ctx := WithTrace(context.Background(), log.add)
	_ = NewHTTP("coolify", srv.URL, nil).Expect(ctx, "ensure_app", http.MethodPost, "/api/v1/applications", map[string]string{"a": "b"}, nil)
	got := log.text()
	if !strings.Contains(got, "422") || !strings.Contains(got, "nome já usado") {
		t.Fatalf("faltou o status ou a mensagem:\n%s", got)
	}
	if strings.Contains(got, "abc123segredo") || strings.Contains(got, "ghp_abcdefghijkl1234") {
		t.Fatalf("segredo vazou no registro:\n%s", got)
	}
}

func TestRedactHidesTokensKeysAndBearerHeaders(t *testing.T) {
	in := "Authorization: Bearer abc.def-123 password=hunter2 \"client_secret\":\"xyz\" -----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----"
	got := Redact(in)
	for _, leak := range []string{"abc.def-123", "hunter2", "xyz", "AAAA"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q vazou: %s", leak, got)
		}
	}
}

func TestRedactHidesAPrivateKeyPrintedAsBase64(t *testing.T) {
	blob := "LS0tLS1CRUdJTiBPUEVOU1NIIFBSSVZBVEUgS0VZLS0tLS0KYjNCbGJuTnphQzFyWlhrdGRqRUFBQUFBQkc1dmJtVUFBQUFFYm05dVpR"
	in := "docker exec c bash -c 'echo '" + blob + "' | base64 -d | tee /root/.ssh/id_rsa'"
	got := Redact(in)
	if strings.Contains(got, "LS0tLS1CRUdJTi") || !strings.Contains(got, "| base64 -d | tee /root/.ssh/id_rsa") {
		t.Fatalf("a chave vazou ou o texto em volta se perdeu: %s", got)
	}
}

func TestTailSnippetKeepsTheEndWhereTheCauseIs(t *testing.T) {
	long := strings.Repeat("x", 3000) + " fatal: Remote branch main not found in upstream origin"
	got := TailSnippet([]byte(long), 200)
	if !strings.HasSuffix(got, "Remote branch main not found in upstream origin") || !strings.HasPrefix(got, "…") {
		t.Fatalf("snippet = %q", got)
	}
}
