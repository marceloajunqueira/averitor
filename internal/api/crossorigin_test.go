package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCrossOriginWrite(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, origin, upgrade string
		blocked                             bool
	}{
		{"POST da prévia (origem null) à API", "POST", "/api/v1/my/apps/a1/save", "null", "", true},
		{"POST de outro site", "POST", "/api/v1/apps", "https://evil.example", "", true},
		{"PUT da prévia", "PUT", "/api/v1/settings", "null", "", true},
		{"POST da própria SPA", "POST", "/api/v1/apps", "https://averitor.test", "", false},
		{"POST sem Origin (cliente que não é navegador)", "POST", "/api/v1/apps", "", "", false},
		{"GET de outra origem só lê", "GET", "/api/v1/me", "null", "", false},
		{"WebSocket do terminal pela prévia", "GET", "/t/orcamento", "null", "websocket", true},
		{"WebSocket do terminal pela SPA", "GET", "/t/orcamento", "https://averitor.test", "websocket", false},
		{"heartbeat do editor pela prévia", "POST", "/w/orcamento/_heartbeat", "null", "", true},
		{"POST ao editor de outro app pela prévia", "POST", "/w/outro/session", "null", "", true},
		{"POST do próprio app dentro da prévia", "POST", "/w/orcamento/preview/api", "null", "", false},
		{"POST na raiz da prévia", "POST", "/w/orcamento/preview/", "null", "", false},
		{"logout por outra origem", "POST", "/auth/logout", "null", "", true},
		{"webhook", "POST", "/hooks/gitea/abc", "https://git.acme.com", "", false},
		{"retorno do login (form_post do provedor)", "POST", "/auth/callback", "https://idp.acme.com", "", false},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Host = "averitor.test"
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if tc.upgrade != "" {
			r.Header.Set("Upgrade", tc.upgrade)
		}
		if got := crossOriginWrite(r); got != tc.blocked {
			t.Errorf("%s: bloqueado = %v, esperava %v", tc.name, got, tc.blocked)
		}
	}
}

func TestHardenRefusesTheSandboxedPreviewOnAuthenticatedRoutes(t *testing.T) {
	reached := false
	h := harden(true, slog.Default(), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { reached = true }))
	r := httptest.NewRequest("POST", "/api/v1/my/apps/a1/save", nil)
	r.Host = "averitor.test"
	r.Header.Set("Origin", "null")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	if rr.Code != http.StatusForbidden || reached {
		t.Fatalf("status = %d, chegou ao handler = %v", rr.Code, reached)
	}
}
