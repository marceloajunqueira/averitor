package github

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/providers"
)

func newKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

// verifyJWT confere a assinatura RS256 e devolve o emissor (id do App).
func verifyJWT(t *testing.T, header string, pub *rsa.PublicKey) string {
	t.Helper()
	parts := strings.Split(strings.TrimPrefix(header, "Bearer "), ".")
	if len(parts) != 3 {
		t.Fatalf("JWT malformado: %q", header)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("assinatura inválida: %v", err)
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims struct {
		Iss string `json:"iss"`
		Exp int64  `json:"exp"`
	}
	_ = json.Unmarshal(raw, &claims)
	if claims.Exp <= time.Now().Unix() || claims.Exp > time.Now().Add(10*time.Minute).Unix() {
		t.Fatalf("exp fora da janela de 10 minutos: %d", claims.Exp)
	}
	return claims.Iss
}

func TestGitHubAppAuthDiscoversInstallationAndCachesToken(t *testing.T) {
	key, pemKey := newKey(t)
	var tokens atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/orgs/acme/installation":
			if iss := verifyJWT(t, r.Header.Get("Authorization"), &key.PublicKey); iss != "123" {
				t.Errorf("iss = %q", iss)
			}
			_, _ = w.Write([]byte(`{"id":77}`))
		case "/app/installations/77/access_tokens":
			verifyJWT(t, r.Header.Get("Authorization"), &key.PublicKey)
			tokens.Add(1)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "ghs_inst", "expires_at": time.Now().Add(time.Hour)})
		case "/installation/repositories":
			if got := r.Header.Get("Authorization"); got != "Bearer ghs_inst" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"repositories":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := providers.Config{Name: "gh", BaseURL: srv.URL, Token: pemKey,
		Raw: json.RawMessage(`{"authMode":"app","appId":"123","org":"acme"}`)}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := p.Test(context.Background()); err != nil {
			t.Fatalf("teste %d: %v", i, err)
		}
	}
	if tokens.Load() != 1 {
		t.Fatalf("o token de instalação deve ficar em cache, foram %d pedidos", tokens.Load())
	}
}

func TestGitHubAppRejectsBadKeyAndUserOwner(t *testing.T) {
	_, pemKey := newKey(t)
	base := `{"authMode":"app","appId":"1","org":"acme"`
	for name, cfg := range map[string]providers.Config{
		"chave ruim":  {Name: "g", Token: "não é pem", Raw: json.RawMessage(base + `}`)},
		"sem appId":   {Name: "g", Token: pemKey, Raw: json.RawMessage(`{"authMode":"app","org":"acme"}`)},
		"conta comum": {Name: "g", Token: pemKey, Raw: json.RawMessage(base + `,"ownerType":"user"}`)},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: deveria falhar", name)
		}
	}
}

func TestGitHubAppAcceptsEscapedNewlinesAndPKCS8(t *testing.T) {
	k, _ := newKey(t)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	pk8 := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if _, err := parsePrivateKey(pk8); err != nil {
		t.Fatalf("PKCS#8: %v", err)
	}
	if _, err := parsePrivateKey(strings.ReplaceAll(pk8, "\n", `\n`)); err != nil {
		t.Fatalf("quebras escapadas: %v", err)
	}
}

func TestPersonalTokenModeStillUsesUserEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/user" && r.Header.Get("Authorization") == "Bearer pat" {
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	p, err := New(providers.Config{Name: "gh", BaseURL: srv.URL, Token: "pat", Raw: json.RawMessage(`{"org":"acme"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Test(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestWithoutOrganizationRepositoriesGoToTheTokenOwnersAccount(t *testing.T) {
	var created string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/user" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`{"login":"maria"}`))
		case r.URL.Path == "/repos/maria/orcamento" && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/user/repos" && r.Method == http.MethodPost:
			created = r.URL.Path
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"orcamento","ssh_url":"git@github.com:maria/orcamento.git","owner":{"login":"maria"}}`))
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	p, err := New(providers.Config{Name: "gh", BaseURL: srv.URL, Token: "pat", Raw: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	area, err := p.EnsureArea(context.Background(), providers.AreaRef{})
	if err != nil || area.Org != "maria" {
		t.Fatalf("área = %+v %v", area, err)
	}
	rr, err := p.EnsureRepo(context.Background(), providers.RepoSpec{Name: "orcamento"})
	if err != nil || rr.Owner != "maria" || created != "/user/repos" {
		t.Fatalf("repo = %+v %v created=%q", rr, err, created)
	}
}

func TestPersonalAppCreatesRepositoriesWithTheRefreshedUserToken(t *testing.T) {
	key, pemKey := newKey(t)
	var (
		created, added string
		refreshes      atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bearer := r.Header.Get("Authorization")
		switch {
		case r.URL.Path == "/login/oauth/access_token":
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "refresh_token" || r.Form.Get("refresh_token") != "ghr_old" || r.Form.Get("client_secret") != "csec" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			refreshes.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ghu_new", "refresh_token": "ghr_new", "expires_in": 28800})
		case r.URL.Path == "/users/maria/installation":
			verifyJWT(t, bearer, &key.PublicKey)
			_, _ = w.Write([]byte(`{"id":5}`))
		case r.URL.Path == "/app/installations/5/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "ghs_inst", "expires_at": time.Now().Add(time.Hour)})
		case r.URL.Path == "/repos/maria/orcamento" && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/user/repos" && r.Method == http.MethodPost:
			if bearer != "Bearer ghu_new" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			created = bearer
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":77,"name":"orcamento","ssh_url":"git@github.com:maria/orcamento.git","owner":{"login":"maria"}}`))
		case r.URL.Path == "/user/installations/5/repositories/77" && r.Method == http.MethodPut:
			added = bearer
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/user" && bearer == "Bearer ghu_new":
			_, _ = w.Write([]byte(`{"login":"maria"}`))
		case r.URL.Path == "/installation/repositories" && bearer == "Bearer ghs_inst":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()

	secret := AppSecret{PEM: pemKey, ClientID: "Iv1.x", ClientSecret: "csec", AccessToken: "ghu_old", ExpiresAt: time.Now().Add(-time.Hour), RefreshToken: "ghr_old"}
	var persisted string
	cfg := providers.Config{Name: "gh", ID: "c1", BaseURL: srv.URL, Token: secret.Encode(),
		Raw:     json.RawMessage(`{"authMode":"app","appId":"123","login":"maria"}`),
		Reload:  func(context.Context) (string, error) { return secret.Encode(), nil },
		Persist: func(_ context.Context, v string) error { persisted = v; secret = ParseSecret(v); return nil },
	}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Test(context.Background()); err != nil {
		t.Fatal(err)
	}
	rr, err := p.EnsureRepo(context.Background(), providers.RepoSpec{Name: "orcamento"})
	if err != nil || rr.Owner != "maria" || created != "Bearer ghu_new" || added != "Bearer ghu_new" {
		t.Fatalf("repo = %+v %v created=%q added=%q", rr, err, created, added)
	}
	if refreshes.Load() != 1 {
		t.Fatalf("o token renovado deve ser reaproveitado: %d renovações", refreshes.Load())
	}
	if got := ParseSecret(persisted); got.RefreshToken != "ghr_new" || got.AccessToken != "ghu_new" || got.PEM != pemKey || got.ClientSecret != "csec" {
		t.Fatalf("o par novo deve ser gravado: %+v", got)
	}
}

func TestPersonalAppWithoutAuthorizationAsksForIt(t *testing.T) {
	_, pemKey := newKey(t)
	secret := AppSecret{PEM: pemKey, ClientID: "x", ClientSecret: "y"}
	p, err := New(providers.Config{Name: "gh", Token: secret.Encode(), Raw: json.RawMessage(`{"authMode":"app","appId":"1"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Test(context.Background()); providers.CodeOf(err) != providers.CodeCredentialsInvalid {
		t.Fatalf("sem autorização: %v", err)
	}
}

func TestOrganizationSecretStaysPlainPEM(t *testing.T) {
	_, pemKey := newKey(t)
	if got := (AppSecret{PEM: pemKey}).Encode(); got != pemKey {
		t.Fatal("a credencial de organização deve continuar sendo o PEM puro")
	}
	if ParseSecret(pemKey).PEM != strings.TrimSpace(pemKey) {
		t.Fatal("PEM puro deve ser lido como chave")
	}
}
