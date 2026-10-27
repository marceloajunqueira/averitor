package agent

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

const testToken = "TOKEN-SECRETO-ABCDEF-0123456789"

func newServer(t *testing.T, logs *bytes.Buffer) (*Server, *wshoststest.Fake) {
	t.Helper()
	fake := wshoststest.New()
	s := &Server{Rt: fake, Token: testToken, AgentVersion: "t"}
	if logs != nil {
		s.Log = slog.New(slog.NewTextHandler(logs, nil))
	}
	return s, fake
}

func do(h http.Handler, method, path, token, origin string, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = origin + ":4000"
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAgentRejectsMissingAndWrongTokensWithTheSameAnswer(t *testing.T) {
	s, _ := newServer(t, nil)
	h := s.Handler()
	none := do(h, "GET", "/v1/status", "", "10.0.0.1", "")
	wrong := do(h, "GET", "/v1/status", "outro-token", "10.0.0.2", "")
	if none.Code != http.StatusUnauthorized || wrong.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, %d", none.Code, wrong.Code)
	}
	if none.Body.String() != wrong.Body.String() {
		t.Fatalf("respostas diferentes denunciam o motivo: %q x %q", none.Body, wrong.Body)
	}
	if ok := do(h, "GET", "/v1/status", testToken, "10.0.0.3", ""); ok.Code != http.StatusOK {
		t.Fatalf("token certo = %d", ok.Code)
	}
}

func TestAgentBlocksAnOriginAfterRepeatedFailures(t *testing.T) {
	s, _ := newServer(t, nil)
	h := s.Handler()
	for i := 0; i < maxFailures; i++ {
		if w := do(h, "GET", "/v1/status", "errado", "10.0.0.9", ""); w.Code != http.StatusUnauthorized {
			t.Fatalf("tentativa %d = %d", i, w.Code)
		}
	}
	if w := do(h, "GET", "/v1/status", "errado", "10.0.0.9", ""); w.Code != http.StatusTooManyRequests {
		t.Fatalf("depois do limite = %d", w.Code)
	}
	// quem tem o token certo nunca é barrado (a central não pode ser trancada para fora por uma origem forjada)
	if w := do(h, "GET", "/v1/status", testToken, "10.0.0.9", ""); w.Code != http.StatusOK {
		t.Fatalf("token certo na origem bloqueada = %d", w.Code)
	}
}

func TestAgentTokenHeaderWinsAndWebRoutesIgnoreTheAppsAuthorization(t *testing.T) {
	s, _ := newServer(t, nil)
	s.WebTarget = func(string, int) string { return "127.0.0.1:1" }
	h := s.Handler()
	req := func(path, authz, token, xff string) int {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.0.0.20:1"
		if authz != "" {
			r.Header.Set("Authorization", authz)
		}
		if token != "" {
			r.Header.Set("X-Averitor-Token", token)
		}
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	// o app manda o próprio Bearer; o token do agente vem no cabeçalho próprio
	if code := req("/v1/status", "Bearer do-app", testToken, ""); code != http.StatusOK {
		t.Fatalf("X-Averitor-Token com Authorization do app = %d", code)
	}
	if code := req("/v1/apps/app00001a/web/3000/", "Bearer "+testToken, "", ""); code != http.StatusUnauthorized {
		t.Fatalf("/web não aceita o token pelo Authorization = %d", code)
	}
	// 10 falhas com origem forjada no começo do X-Forwarded-For não trancam a central
	for i := 0; i < maxFailures+2; i++ {
		req("/v1/status", "", "errado", "203.0.113.9, 198.51.100.7")
	}
	if code := req("/v1/status", "", testToken, "203.0.113.9, 198.51.100.7"); code != http.StatusOK {
		t.Fatalf("central trancada para fora = %d", code)
	}
	// a origem contada é a que o proxy acrescentou (a última), não a que o cliente informou
	if code := req("/v1/status", "", "errado", "9.9.9.9, 198.51.100.7"); code != http.StatusTooManyRequests {
		t.Fatalf("origem real não foi limitada = %d", code)
	}
}

func TestAgentRefusesMaliciousIDsAndNames(t *testing.T) {
	s, fake := newServer(t, nil)
	h := s.Handler()
	for _, id := range []string{"..%2F..%2Fetc", "ABCDEFGH1234", "curto", strings.Repeat("a", 65), "app%20id%20xx", "a;rm%20-rf%20%2F", "app_0001"} {
		for _, route := range []struct{ method, path string }{
			{"POST", "/v1/apps/" + id + "/stop"},
			{"DELETE", "/v1/apps/" + id + "/data"},
			{"GET", "/v1/apps/" + id + "/backups"},
			{"GET", "/v1/apps/" + id + "/export"},
		} {
			w := do(h, route.method, route.path, testToken, "10.0.0.5", "{}")
			if w.Code != http.StatusBadRequest && w.Code != http.StatusNotFound && w.Code != http.StatusMovedPermanently {
				t.Errorf("%s %s = %d, esperado recusa", route.method, route.path, w.Code)
			}
		}
	}
	for _, name := range []string{"..", "a%2F..%2Fb", "%2Fetc%2Fpasswd", strings.Repeat("x", 120), "-rf"} {
		w := do(h, "DELETE", "/v1/apps/app00001a/backups/"+name, testToken, "10.0.0.5", "")
		if w.Code == http.StatusOK || w.Code == http.StatusNoContent {
			t.Errorf("backup %q aceito (%d)", name, w.Code)
		}
	}
	if len(fake.Running) != 0 || len(fake.DataDirs) != 0 {
		t.Fatalf("alguma operação chegou ao runtime: %v %v", fake.Running, fake.DataDirs)
	}
}

func TestAgentLimitsBodiesAndUnknownRoutes(t *testing.T) {
	s, _ := newServer(t, nil)
	h := s.Handler()
	big := `{"x":"` + strings.Repeat("a", maxBody+10) + `"}`
	if w := do(h, "POST", "/v1/apps/app00001a/exec", testToken, "10.0.0.6", big); w.Code != http.StatusBadRequest && w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("corpo grande = %d", w.Code)
	}
	if w := do(h, "POST", "/v1/apps/app00001a/exec", testToken, "10.0.0.6", "{não é json"); w.Code != http.StatusBadRequest {
		t.Fatalf("corpo inválido = %d", w.Code)
	}
	if w := do(h, "GET", "/v1/docker/containers/json", testToken, "10.0.0.6", ""); w.Code != http.StatusNotFound {
		t.Fatalf("rota inexistente = %d; o agente não pode ser passagem para o Docker", w.Code)
	}
	if w := do(h, "GET", "/v1/nada", "", "10.0.0.7", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("rota inexistente sem token = %d", w.Code)
	}
}

func TestAgentLogsNeverCarryTheTokenOrAuthorization(t *testing.T) {
	var logs bytes.Buffer
	s, fake := newServer(t, &logs)
	fake.Down = true
	h := s.Handler()
	do(h, "GET", "/v1/status", "token-errado-xyz", "10.0.0.8", "")
	do(h, "POST", "/v1/apps/app00001a/exec", testToken, "10.0.0.8", `{"cmd":["ls"]}`)
	do(h, "POST", "/v1/apps/app00001a/stop", testToken, "10.0.0.8", "")
	for _, secret := range []string{testToken, "token-errado-xyz", "Authorization", "Bearer"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("o log contém %q:\n%s", secret, logs.String())
		}
	}
}
