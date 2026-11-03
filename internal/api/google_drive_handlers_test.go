package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type fakeGoogle struct {
	srv     *httptest.Server
	form    url.Values
	refresh string
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	g := &fakeGoogle{refresh: "rt-novo"}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			b, _ := io.ReadAll(r.Body)
			g.form, _ = url.ParseQuery(string(b))
			if g.form.Get("code") == "ruim" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"Bad Request"}`))
				return
			}
			out := map[string]any{"access_token": "at-1", "expires_in": 3600}
			if g.refresh != "" {
				out["refresh_token"] = g.refresh
			}
			_ = json.NewEncoder(w).Encode(out)
		case "/about":
			if r.Header.Get("Authorization") != "Bearer at-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"user":{"emailAddress":"ana@gmail.com"}}`))
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func TestGoogleDriveLoginStoresTheRefreshTokenAndShowsTheAccount(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	g := newFakeGoogle(t)
	e.gdrive.TokenURL, e.gdrive.AboutURL = g.srv.URL+"/token", g.srv.URL+"/about"

	rr := e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "backup", "provider": "gdrive", "name": "Drive", "config": map[string]any{"mode": "google", "clientId": "cid.apps.googleusercontent.com", "folderId": "1AbC_dEf-GhIj"}, "credentials": "chave-secreta"})
	if rr.Code != http.StatusCreated {
		t.Fatalf("criar = %d %s", rr.Code, rr.Body)
	}
	id := decodeJSON[map[string]any](t, rr)["id"].(string)

	// só o admin autoriza
	if rr := e.call("GET", "/api/v1/connections/"+id+"/google/authorize", e.user, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user = %d", rr.Code)
	}
	rr = e.call("GET", "/api/v1/connections/"+id+"/google/authorize", e.admin, nil)
	if rr.Code != http.StatusFound {
		t.Fatalf("authorize = %d %s", rr.Code, rr.Body)
	}
	loc, _ := url.Parse(rr.Header().Get("Location"))
	q := loc.Query()
	if loc.Host != "accounts.google.com" || q.Get("client_id") != "cid.apps.googleusercontent.com" || q.Get("redirect_uri") != "https://averitor.test/api/v1/google-drive/callback" ||
		q.Get("scope") != "https://www.googleapis.com/auth/drive" || q.Get("access_type") != "offline" || q.Get("prompt") != "consent" || q.Get("response_type") != "code" {
		t.Fatalf("endereço de autorização = %s", loc)
	}
	if strings.Contains(loc.String(), "chave-secreta") {
		t.Fatal("a chave secreta nunca vai na URL")
	}
	state := q.Get("state")

	// estado adulterado, de outra pessoa ou vencido não grava nada
	creds := func() string {
		c, _ := e.gdrive.Conns.Credentials(context.Background(), e.org, id)
		return c
	}
	for name, st := range map[string]string{"adulterado": state + "x", "vazio": ""} {
		rr := e.call("GET", "/api/v1/google-drive/callback?code=abc&state="+url.QueryEscape(st), e.admin, nil)
		if rr.Code != http.StatusFound || !strings.HasSuffix(rr.Header().Get("Location"), "google_drive=error") || creds() != "chave-secreta" {
			t.Fatalf("estado %s: %d %s creds=%q", name, rr.Code, rr.Header().Get("Location"), creds())
		}
	}
	other := e.mkUser("outro@acme.com", "admin")
	if rr := e.call("GET", "/api/v1/google-drive/callback?code=abc&state="+url.QueryEscape(state), other, nil); !strings.HasSuffix(rr.Header().Get("Location"), "google_drive=error") || creds() != "chave-secreta" {
		t.Fatalf("estado de outra pessoa: %s", rr.Header().Get("Location"))
	}
	e.gdrive.Now = func() time.Time { return time.Now().Add(time.Hour) }
	if rr := e.call("GET", "/api/v1/google-drive/callback?code=abc&state="+url.QueryEscape(state), e.admin, nil); !strings.HasSuffix(rr.Header().Get("Location"), "google_drive=error") {
		t.Fatalf("estado vencido: %s", rr.Header().Get("Location"))
	}
	e.gdrive.Now = nil

	// o Google nega, recusa o código ou não devolve o refresh token: nada é gravado
	if rr := e.call("GET", "/api/v1/google-drive/callback?error=access_denied&state="+url.QueryEscape(state), e.admin, nil); !strings.HasSuffix(rr.Header().Get("Location"), "google_drive=error") {
		t.Fatalf("acesso negado: %s", rr.Header().Get("Location"))
	}
	if rr := e.call("GET", "/api/v1/google-drive/callback?code=ruim&state="+url.QueryEscape(state), e.admin, nil); !strings.HasSuffix(rr.Header().Get("Location"), "google_drive=error") {
		t.Fatalf("código recusado: %s", rr.Header().Get("Location"))
	}
	g.refresh = ""
	if rr := e.call("GET", "/api/v1/google-drive/callback?code=abc&state="+url.QueryEscape(state), e.admin, nil); !strings.HasSuffix(rr.Header().Get("Location"), "google_drive=error") || creds() != "chave-secreta" {
		t.Fatalf("sem refresh token: %s creds=%q", rr.Header().Get("Location"), creds())
	}
	g.refresh = "rt-novo"

	rr = e.call("GET", "/api/v1/google-drive/callback?code=abc&state="+url.QueryEscape(state), e.admin, nil)
	if rr.Code != http.StatusFound || !strings.HasSuffix(rr.Header().Get("Location"), "/admin/integrations?google_drive=connected") {
		t.Fatalf("callback = %d %s", rr.Code, rr.Header().Get("Location"))
	}
	if g.form.Get("code") != "abc" || g.form.Get("client_secret") != "chave-secreta" || g.form.Get("redirect_uri") != "https://averitor.test/api/v1/google-drive/callback" || g.form.Get("grant_type") != "authorization_code" {
		t.Fatalf("troca de código = %v", g.form)
	}
	var stored map[string]string
	if err := json.Unmarshal([]byte(creds()), &stored); err != nil || stored["refresh_token"] != "rt-novo" || stored["client_id"] != "cid.apps.googleusercontent.com" || stored["client_secret"] != "chave-secreta" {
		t.Fatalf("credenciais gravadas = %q", creds())
	}
	list := e.call("GET", "/api/v1/connections", e.admin, nil)
	body := list.Body.String()
	if strings.Contains(body, "rt-novo") || !strings.Contains(body, `"connected":true`) || !strings.Contains(body, `"account":"ana@gmail.com"`) || !strings.Contains(body, "1AbC_dEf-GhIj") {
		t.Fatalf("a conexão deve mostrar a conta e manter a pasta, sem vazar o token: %s", body)
	}

	// entrar de novo reaproveita o cliente OAuth das credenciais já em JSON
	rr = e.call("GET", "/api/v1/connections/"+id+"/google/authorize", e.admin, nil)
	if loc, _ := url.Parse(rr.Header().Get("Location")); rr.Code != http.StatusFound || loc.Query().Get("client_id") != "cid.apps.googleusercontent.com" {
		t.Fatalf("reautorizar = %d %s", rr.Code, rr.Header().Get("Location"))
	}
}

func TestGoogleDriveAuthorizeRejectsOtherConnectionsAndMissingClient(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})
	repo := decodeJSON[map[string]any](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "Gitea", "config": map[string]any{"baseUrl": "https://g.acme"}, "credentials": "t"}))
	if rr := e.call("GET", "/api/v1/connections/"+repo["id"].(string)+"/google/authorize", e.admin, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("conexão de outro tipo = %d", rr.Code)
	}
	drive := decodeJSON[map[string]any](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "backup", "provider": "gdrive", "name": "Drive", "config": map[string]any{"mode": "google"}, "credentials": "so-a-chave"}))
	if rr := e.call("GET", "/api/v1/connections/"+drive["id"].(string)+"/google/authorize", e.admin, nil); rr.Code != http.StatusBadRequest {
		t.Fatalf("sem o ID do cliente = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("GET", "/api/v1/connections/inexistente/google/authorize", e.admin, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("inexistente = %d", rr.Code)
	}
}
