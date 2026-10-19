// Package remote reúne testes contra uma instância já instalada do Averitor (por exemplo, a VPS de testes).
//
// Eles só rodam com AVERITOR_TEST_URL definido; sem ela, todos são ignorados e `go test ./...` continua verde.
// Veja o README.md desta pasta para as variáveis e os cuidados.
package remote

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// client fala com uma instância do Averitor com uma sessão de admin aberta pelo token do primeiro acesso.
type client struct {
	base string
	http *http.Client
}

func newClient(base string) (*client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &client{
		base: strings.TrimRight(base, "/"),
		http: &http.Client{Jar: jar, Timeout: 30 * time.Second},
	}, nil
}

// response é uma resposta já lida por inteiro.
type response struct {
	Status int
	Body   []byte
}

// JSON decodifica o corpo em v.
func (r response) JSON(t testing.TB, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("corpo não é JSON (%d): %v\n%.300s", r.Status, err, r.Body)
	}
}

// do envia o pedido. body, se não for nil, vai como JSON. headers sobrescreve os cabeçalhos padrão.
func (c *client) do(method, path string, body any, headers map[string]string) (response, error) {
	var rd io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return response{}, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		return response{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if u, err := url.Parse(c.base); err == nil && method != http.MethodGet {
		req.Header.Set("Origin", u.Scheme+"://"+u.Host) // o que um navegador mandaria
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return response{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return response{Status: resp.StatusCode, Body: raw}, err
}

// mustDo é do com falha imediata em erro de rede.
func (c *client) mustDo(t testing.TB, method, path string, body any) response {
	t.Helper()
	r, err := c.do(method, path, body, nil)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return r
}

// setup abre a sessão do admin com o token do primeiro acesso (BOOTSTRAP_TOKEN). Devolve skip != "" quando o primeiro
// acesso já não está aberto na instância (alguém entrou por um provedor de login).
func (c *client) setup(token string) (skip string, err error) {
	st, err := c.do(http.MethodGet, "/auth/setup", nil, nil)
	if err != nil {
		return "", err
	}
	var avail struct {
		Available bool `json:"available"`
	}
	if st.Status != http.StatusOK || json.Unmarshal(st.Body, &avail) != nil || !avail.Available {
		return "o primeiro acesso por token não está aberto nesta instância (alguém já entrou por um provedor de login): " +
			"use AVERITOR_TEST_SESSION_COOKIE com o cookie de uma sessão de admin", nil
	}
	r, err := c.do(http.MethodPost, "/auth/setup", map[string]string{"token": token}, nil)
	if err != nil {
		return "", err
	}
	if r.Status != http.StatusNoContent {
		return "", fmt.Errorf("POST /auth/setup devolveu %d: %.200s", r.Status, r.Body)
	}
	return "", nil
}

// useCookie usa uma sessão já aberta (valor do cookie averitor_session).
func (c *client) useCookie(value string) error {
	u, err := url.Parse(c.base)
	if err != nil {
		return err
	}
	c.http.Jar.SetCookies(u, []*http.Cookie{{Name: "averitor_session", Value: value, Path: "/"}})
	return nil
}

// config lê as variáveis de ambiente dos testes remotos.
type config struct {
	URL, Token, Cookie, AppID string
	Mutate                    bool
}

func loadConfig() config {
	return config{
		URL:    strings.TrimSpace(os.Getenv("AVERITOR_TEST_URL")),
		Token:  os.Getenv("AVERITOR_TEST_BOOTSTRAP_TOKEN"),
		Cookie: os.Getenv("AVERITOR_TEST_SESSION_COOKIE"),
		AppID:  strings.TrimSpace(os.Getenv("AVERITOR_TEST_APP_ID")),
		Mutate: os.Getenv("AVERITOR_TEST_MUTATE") == "1",
	}
}

// admin devolve um cliente com a sessão de admin aberta; ignora o teste se a instância não foi configurada.
func admin(t *testing.T) (*client, config) {
	t.Helper()
	cfg := loadConfig()
	if cfg.URL == "" {
		t.Skip("defina AVERITOR_TEST_URL para rodar os testes contra uma instância (veja tests/remote/README.md)")
	}
	c, err := newClient(cfg.URL)
	if err != nil {
		t.Fatal(err)
	}
	switch {
	case cfg.Cookie != "":
		if err := c.useCookie(cfg.Cookie); err != nil {
			t.Fatal(err)
		}
	case cfg.Token != "":
		skip, err := c.setup(cfg.Token)
		if err != nil {
			t.Fatal(err)
		}
		if skip != "" {
			t.Skip(skip)
		}
	default:
		t.Skip("defina AVERITOR_TEST_BOOTSTRAP_TOKEN (ou AVERITOR_TEST_SESSION_COOKIE)")
	}
	return c, cfg
}

// mutating ignora o teste quando a instância não foi liberada para receber alterações.
func mutating(t *testing.T, cfg config) {
	t.Helper()
	if !cfg.Mutate {
		t.Skip("este teste altera dados: defina AVERITOR_TEST_MUTATE=1 (use só numa instância descartável)")
	}
}

// uniqueName gera um nome que identifica (e permite limpar) o que os testes criam.
func uniqueName(prefix string) string {
	return fmt.Sprintf("zz-%s-%d", prefix, time.Now().UnixNano()/1e6)
}
