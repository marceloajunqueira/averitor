package proxy

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// A página da prévia roda em sandbox (origem opaca): os módulos JS, as fontes e as chamadas fetch dela são pedidos em
// modo CORS sem credenciais, então o cookie de sessão não vai e o app ficaria em branco. A navegação, que leva o cookie,
// é redirecionada para /w/{slug}/preview/~/{token}/..., e o token (assinado, de curta duração) autentica os pedidos
// seguintes pelo caminho. Ele só dá acesso à prévia daquele app enquanto a mesma pessoa segura o editor.
const (
	previewTokenTTL  = 12 * time.Hour
	previewTokenMark = "~"
)

func (p *Proxy) previewKey() []byte {
	p.keyOnce.Do(func() {
		if len(p.Secret) > 0 {
			m := hmac.New(sha256.New, p.Secret)
			m.Write([]byte("averitor/preview-path-token/v1"))
			p.key = m.Sum(nil)
			return
		}
		p.key = make([]byte, 32) // sem chave mestra (testes), a chave vale só enquanto o processo vive
		_, _ = rand.Read(p.key)
	})
	return p.key
}

func (p *Proxy) signPreview(appID, userID string) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(appID + "|" + userID + "|" + strconv.FormatInt(p.now().Add(previewTokenTTL).Unix(), 10)))
	m := hmac.New(sha256.New, p.previewKey())
	m.Write([]byte(payload))
	return payload + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// verifyPreview confere assinatura e validade e devolve o app e a pessoa a quem o token foi dado.
func (p *Proxy) verifyPreview(token string) (appID, userID string, ok bool) {
	payload, sig, found := strings.Cut(token, ".")
	if !found {
		return "", "", false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return "", "", false
	}
	m := hmac.New(sha256.New, p.previewKey())
	m.Write([]byte(payload))
	if !hmac.Equal(got, m.Sum(nil)) {
		return "", "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 3 {
		return "", "", false
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || p.now().Unix() > exp {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// previewTokenPath separa o token do restante do caminho em "preview/~/{token}/resto".
func previewTokenPath(sub string) (token, tail string, ok bool) {
	rest, found := strings.CutPrefix(sub, "preview/"+previewTokenMark+"/")
	if !found {
		return "", "", false
	}
	token, tail, _ = strings.Cut(rest, "/")
	if token == "" {
		return "", "", false
	}
	return token, "/" + tail, true
}

// isNavigation diz se é uma navegação do navegador (a que leva o cookie de sessão), e não um pedido da página.
func isNavigation(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" {
		return mode == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}
