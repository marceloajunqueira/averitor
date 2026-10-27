package agent

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/wshosts/wshoststest"
)

const tok = "token-de-teste-com-tamanho-suficiente"

func req(remote, xff string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	r.RemoteAddr = remote
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	return r
}

func TestParseAllowAcceptsIPsAndCIDRsAndRefusesTheRest(t *testing.T) {
	if got, err := ParseAllow(""); err != nil || got != nil {
		t.Fatalf("vazio desliga: %v %v", got, err)
	}
	got, err := ParseAllow("203.0.113.10, 10.0.0.0/24,2001:db8::1")
	if err != nil || len(got) != 3 || got[0].String() != "203.0.113.10/32" || got[1].String() != "10.0.0.0/24" || got[2].String() != "2001:db8::1/128" {
		t.Fatalf("ParseAllow = %v %v", got, err)
	}
	many := strings.TrimSuffix(strings.Repeat("10.0.0.1,", 17), ",")
	for _, bad := range []string{"abc", "10.0.0.1/33", "10.0.0.1 10.0.0.2", "10.0.0.1,,10.0.0.2", many} {
		if _, err := ParseAllow(bad); err == nil {
			t.Errorf("%q deveria ser recusado", bad)
		}
	}
}

func TestOriginOfUsesTheSocketForPublicPeersAndTheLastForwardedItemBehindAProxy(t *testing.T) {
	cases := []struct{ name, remote, xff, want string }{
		{"pública vale pelo socket, mesmo com cabeçalho forjado", "203.0.113.7:5555", "10.9.9.9", "203.0.113.7"},
		{"proxy privado: vale o último item", "172.18.0.2:4000", "198.51.100.1, 203.0.113.10", "203.0.113.10"},
		{"proxy loopback: item forjado no começo não vale", "127.0.0.1:4000", "10.0.0.5, 203.0.113.10", "203.0.113.10"},
		{"link-local", "169.254.1.1:80", "203.0.113.10", "203.0.113.10"},
		{"sem cabeçalho vale o socket", "172.18.0.2:4000", "", "172.18.0.2"},
		{"ipv6 mapeado", "[::ffff:203.0.113.7]:1", "", "203.0.113.7"},
	}
	for _, c := range cases {
		if got := OriginOf(req(c.remote, c.xff)); got.String() != c.want {
			t.Errorf("%s: %s, esperado %s", c.name, got, c.want)
		}
	}
	if OriginOf(req("172.18.0.2:4000", "lixo")).IsValid() {
		t.Error("cabeçalho ilegível não vale como origem")
	}
}

func newOriginServer(allow string) (*Server, *bytes.Buffer) {
	var logs bytes.Buffer
	prefixes, _ := ParseAllow(allow)
	return &Server{Rt: wshoststest.New(), Token: tok, AgentVersion: "t", Allow: prefixes, Log: slog.New(slog.NewTextHandler(&logs, nil))}, &logs
}

func call(h http.Handler, remote, xff, token string) *httptest.ResponseRecorder {
	r := req(remote, xff)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	return rr
}

func TestAgentRefusesForeignOriginsBeforeTheTokenWithoutSpendingTheFailureQuota(t *testing.T) {
	s, logs := newOriginServer("203.0.113.10")
	h := s.Handler()

	right, wrong := call(h, "198.51.100.9:1", "", tok), call(h, "198.51.100.9:1", "", "token-errado")
	for _, rr := range []*httptest.ResponseRecorder{right, wrong} {
		if rr.Code != http.StatusForbidden || !strings.Contains(rr.Body.String(), agentwire.CodeOriginForbidden) {
			t.Fatalf("origem fora da lista = %d %s", rr.Code, rr.Body)
		}
	}
	if right.Body.String() != wrong.Body.String() {
		t.Fatalf("o corpo não pode revelar se o token estava certo: %q != %q", right.Body, wrong.Body)
	}
	// muito além da cota de falhas: a origem recusada nunca é bloqueada por 429, e a autorizada não herda falhas
	for i := 0; i < 3*maxFailures; i++ {
		if rr := call(h, "198.51.100.9:1", "", "token-errado"); rr.Code != http.StatusForbidden {
			t.Fatalf("tentativa %d = %d", i, rr.Code)
		}
	}
	if rr := call(h, "203.0.113.10:1", "", tok); rr.Code != http.StatusOK {
		t.Fatalf("origem autorizada com token certo = %d %s", rr.Code, rr.Body)
	}
	if rr := call(h, "203.0.113.10:1", "", "token-errado"); rr.Code != http.StatusUnauthorized {
		t.Fatalf("origem autorizada com token errado = %d", rr.Code)
	}
	if strings.Contains(logs.String(), tok) || strings.Contains(logs.String(), "token-errado") {
		t.Fatalf("o log nunca leva token: %s", logs)
	}
	if n := strings.Count(logs.String(), "origem não autorizada"); n != 1 {
		t.Fatalf("o log de origem recusada sai no máximo uma vez por minuto: %d linhas", n)
	}
}

func TestAgentBehindAProxyUsesTheForwardedOrigin(t *testing.T) {
	s, _ := newOriginServer("203.0.113.10")
	h := s.Handler()
	if rr := call(h, "172.18.0.2:1", "198.51.100.1, 203.0.113.10", tok); rr.Code != http.StatusOK {
		t.Fatalf("a origem que o proxy acrescentou está autorizada = %d", rr.Code)
	}
	if rr := call(h, "172.18.0.2:1", "203.0.113.10, 198.51.100.1", tok); rr.Code != http.StatusForbidden {
		t.Fatalf("item forjado no começo não vale = %d", rr.Code)
	}
}

func TestAgentWithoutAllowListAcceptsAnyOriginWithTheRightToken(t *testing.T) {
	s, _ := newOriginServer("")
	h := s.Handler()
	if rr := call(h, "198.51.100.9:1", "", tok); rr.Code != http.StatusOK {
		t.Fatalf("sem lista = %d", rr.Code)
	}
	if rr := call(h, "198.51.100.9:1", "", "x"); rr.Code != http.StatusUnauthorized {
		t.Fatalf("token errado = %d", rr.Code)
	}
}

func TestOriginLogIsRateLimitedPerOrigin(t *testing.T) {
	var l originLog
	now := time.Now()
	if !l.should("a", now) || l.should("a", now.Add(30*time.Second)) || !l.should("b", now.Add(30*time.Second)) || !l.should("a", now.Add(61*time.Second)) {
		t.Fatal("no máximo uma vez por minuto por origem")
	}
	_ = netip.Addr{}
}
