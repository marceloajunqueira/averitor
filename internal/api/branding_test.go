package api

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var pngLogo = append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0}, 32)...)

func (e *adminEnv) raw(method, path string, c *http.Cookie, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if c != nil {
		req.AddCookie(c)
	}
	rr := httptest.NewRecorder()
	e.h.ServeHTTP(rr, req)
	return rr
}

func TestBrandingReadByEveryoneEditedOnlyByAdmin(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	if rr := e.call("GET", "/api/v1/branding", nil, nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("anônimo = %d", rr.Code)
	}
	if rr := e.call("PUT", "/api/v1/branding", e.user, map[string]any{"name": "X"}); rr.Code != http.StatusForbidden {
		t.Fatalf("user editando = %d", rr.Code)
	}
	rr := e.call("PUT", "/api/v1/branding", e.admin, map[string]any{"name": "Acme", "primaryColor": "#ffb4ab", "welcome": "Olá"})
	if rr.Code != 200 {
		t.Fatalf("put = %d %s", rr.Code, rr.Body)
	}
	// a mudança aparece para o user na próxima consulta (SC-012: menos de 1 minuto)
	got := e.call("GET", "/api/v1/branding", e.user, nil)
	if !strings.Contains(got.Body.String(), `"name":"Acme"`) || !strings.Contains(got.Body.String(), `"primaryColor":"#ffb4ab"`) {
		t.Fatalf("user vê = %s", got.Body)
	}
	// o formulário envia só a cor
	if only := e.call("PUT", "/api/v1/branding", e.admin, map[string]any{"primaryColor": "#7fd6c9"}); only.Code != 200 || !strings.Contains(only.Body.String(), "#7fd6c9") {
		t.Fatalf("só a cor = %d %s", only.Code, only.Body)
	}
	if bad := e.call("PUT", "/api/v1/branding", e.admin, map[string]any{"name": "Acme", "primaryColor": "azul"}); bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "branding.invalid") {
		t.Fatalf("cor inválida = %d %s", bad.Code, bad.Body)
	}
}

func TestBrandingLogoUploadServedSafely(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	if rr := e.raw("PUT", "/api/v1/branding/logo", e.user, pngLogo); rr.Code != http.StatusForbidden {
		t.Fatalf("user enviando logo = %d", rr.Code)
	}
	if rr := e.raw("PUT", "/api/v1/branding/logo", e.admin, []byte("<svg><script>alert(1)</script></svg>")); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), "branding.invalid_logo") {
		t.Fatalf("svg = %d %s", rr.Code, rr.Body)
	}
	rr := e.raw("PUT", "/api/v1/branding/logo", e.admin, pngLogo)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "/api/v1/branding/logo?v=") {
		t.Fatalf("png = %d %s", rr.Code, rr.Body)
	}
	img := e.raw("GET", "/api/v1/branding/logo", e.user, nil)
	if img.Code != 200 || img.Header().Get("Content-Type") != "image/png" || img.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(img.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("logo servido = %d %v", img.Code, img.Header())
	}
	if rr := e.raw("DELETE", "/api/v1/branding/logo", e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("remover = %d", rr.Code)
	}
	if rr := e.raw("GET", "/api/v1/branding/logo", e.user, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("sem logo = %d", rr.Code)
	}
}

func TestSecurityHeadersBodyLimitAndPanicRecovery(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	rr := e.call("GET", "/api/v1/me", e.admin, nil)
	h := rr.Header()
	if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Cache-Control") != "no-store" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") || !strings.Contains(h.Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("cabeçalhos da API = %v", h)
	}
	if page := e.call("GET", "/", nil, nil); page.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("o SPA precisa da política de conteúdo")
	}

	// corpo acima do limite é recusado sem estourar a memória
	big := bytes.Repeat([]byte("a"), MaxAPIBody+10)
	if rr := e.raw("POST", "/api/v1/areas", e.admin, append([]byte(`{"name":"`), append(big, []byte(`"}`)...)...)); rr.Code != http.StatusBadRequest {
		t.Fatalf("corpo grande = %d", rr.Code)
	}

	// pânico em um handler vira 500 sem detalhes
	panicking := harden(false, slog.Default(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("segredo-no-pânico") }))
	pr := httptest.NewRecorder()
	panicking.ServeHTTP(pr, httptest.NewRequest("GET", "/api/v1/x", nil))
	if pr.Code != http.StatusInternalServerError || strings.Contains(pr.Body.String(), "segredo") || !strings.Contains(pr.Body.String(), `"code":"internal"`) {
		t.Fatalf("pânico = %d %s", pr.Code, pr.Body)
	}

	// editor e terminal não recebem a política do Averitor
	ed := harden(false, slog.Default(), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	er := httptest.NewRecorder()
	ed.ServeHTTP(er, httptest.NewRequest("GET", "/w/orcamento/", nil))
	if er.Header().Get("Content-Security-Policy") != "" || er.Header().Get("X-Frame-Options") != "" {
		t.Fatalf("o editor não pode receber CSP/XFO do Averitor: %v", er.Header())
	}
}

// Nenhuma resposta da API nem o log pode conter segredos gravados (tokens de conexão, chave de IA).
func TestNoSecretLeaksInResponsesOrAuditOrLogs(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	const canaryToken, canaryAI = "TOKEN-CANARIO-123", "sk-CANARIO-456"
	e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "g", "credentials": canaryToken})
	e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"ai": map[string]any{"baseUrl": "https://llm/v1", "model": "m"}, "aiKey": canaryAI})
	for _, path := range []string{"/api/v1/connections", "/api/v1/settings", "/api/v1/recipes", "/api/v1/apps", "/api/v1/areas", "/api/v1/users", "/api/v1/alerts", "/api/v1/audit", "/api/v1/branding", "/api/v1/operations", "/api/v1/me"} {
		rr := e.call("GET", path, e.admin, nil)
		if strings.Contains(rr.Body.String(), canaryToken) || strings.Contains(rr.Body.String(), canaryAI) {
			t.Errorf("%s vazou um segredo: %s", path, rr.Body)
		}
	}
	var stored string
	_ = e.d.Read.QueryRow(`SELECT COALESCE(group_concat(details, ' '), '') FROM audit_log`).Scan(&stored)
	if strings.Contains(stored, canaryToken) || strings.Contains(stored, canaryAI) {
		t.Fatalf("segredo na auditoria: %s", stored)
	}
	var enc []byte
	_ = e.d.Read.QueryRow(`SELECT credentials_enc FROM connections LIMIT 1`).Scan(&enc)
	if bytes.Contains(enc, []byte(canaryToken)) {
		t.Fatal("credencial em claro no banco")
	}
}
