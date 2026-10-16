// Comando devidp: provedor OIDC falso, só para testar o Averitor localmente. NÃO use em produção:
// qualquer pessoa que alcance a porta entra com o e-mail que quiser.
package main

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

func main() {
	addr := env("DEVIDP_LISTEN_ADDR", "127.0.0.1:9090")
	issuer := env("DEVIDP_ISSUER", "http://localhost:9090")
	// endereço pelo qual o navegador chega aqui (pode ser um proxy com prefixo); o servidor usa o issuer
	publicURL := strings.TrimRight(env("DEVIDP_PUBLIC_URL", issuer), "/")
	clientID := env("DEVIDP_CLIENT_ID", "averitor-dev")

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "dev"}}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer": issuer, "authorization_endpoint": publicURL + "/authorize", "token_endpoint": issuer + "/token",
			"jwks_uri": issuer + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "dev", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Method == http.MethodPost {
			_ = r.ParseForm()
			email := strings.TrimSpace(r.PostForm.Get("email"))
			if email == "" {
				http.Error(w, "informe o e-mail", http.StatusBadRequest)
				return
			}
			code := base64.RawURLEncoding.EncodeToString([]byte(email + "\n" + q.Get("nonce")))
			redirect, err := url.Parse(q.Get("redirect_uri"))
			if err != nil {
				http.Error(w, "redirect_uri inválido", http.StatusBadRequest)
				return
			}
			v := redirect.Query()
			v.Set("code", code)
			v.Set("state", q.Get("state"))
			redirect.RawQuery = v.Encode()
			http.Redirect(w, r, redirect.String(), http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><title>Login de teste</title>
<body style="font-family:sans-serif;background:#121212;color:#eee;max-width:24rem;margin:4rem auto">
<h1>Login de teste</h1><p>Provedor falso, só para desenvolvimento.</p>
<form method="post"><label>E-mail<br><input name="email" type="email" required autofocus style="width:100%%;padding:.5rem"></label>
<p><button style="padding:.5rem 1rem">Entrar</button></p></form>`)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw, err := base64.RawURLEncoding.DecodeString(r.PostForm.Get("code"))
		email, nonce, ok := strings.Cut(string(raw), "\n")
		if err != nil || !ok {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		now := time.Now()
		idToken, err := jwt.Signed(signer).Claims(jwt.Claims{
			Issuer: issuer, Subject: email, Audience: jwt.Audience{clientID}, IssuedAt: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(time.Hour)),
		}).Claims(map[string]any{"email": email, "name": strings.Split(email, "@")[0], "nonce": nonce}).Serialize()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"access_token": "dev", "token_type": "Bearer", "expires_in": 3600, "id_token": idToken})
	})

	log.Printf("devidp em %s (issuer %s, client_id %s)", addr, issuer, clientID)
	log.Fatal((&http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}).ListenAndServe())
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
