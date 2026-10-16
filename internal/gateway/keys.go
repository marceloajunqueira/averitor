// Package gateway é o plano de dados do acesso aos apps publicados: um processo separado do Averitor (`averitor gateway`),
// sem banco, que decide pelo snapshot de acesso e encaminha as requisições ao destino de publicação. Este arquivo reúne o
// que o Averitor e o gateway compartilham: subchaves, ticket de login, cookie e estado assinados.
package gateway

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// MinKeyBytes é o tamanho mínimo do segredo compartilhado (AVERITOR_GATEWAY_KEY).
const MinKeyBytes = 32

// TicketTTL é a validade do ticket entregue ao navegador no retorno do login; StateTTL, a do pedido de login.
const (
	TicketTTL = 60 * time.Second
	StateTTL  = 10 * time.Minute
)

// Keys são as subchaves derivadas (HKDF) do segredo compartilhado, uma por finalidade.
type Keys struct {
	ticket, cookie, state, console []byte
}

func derive(master []byte, info string) ([]byte, error) {
	return hkdf.Key(sha256.New, master, nil, info, 32)
}

// NewKeys deriva as subchaves; exige ao menos MinKeyBytes.
func NewKeys(master []byte) (*Keys, error) {
	if len(master) < MinKeyBytes {
		return nil, fmt.Errorf("a chave do gateway deve ter ao menos %d bytes", MinKeyBytes)
	}
	k := &Keys{}
	for dst, info := range map[*[]byte]string{&k.ticket: "averitor/gateway/ticket", &k.cookie: "averitor/gateway/cookie",
		&k.state: "averitor/gateway/state", &k.console: "averitor/gateway/console"} {
		v, err := derive(master, info)
		if err != nil {
			return nil, err
		}
		*dst = v
	}
	return k, nil
}

var errBadToken = errors.New("assinatura inválida")

// seal gera "base64url(payload).base64url(HMAC)".
func seal(key []byte, v any) (string, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// open confere a assinatura e decodifica o conteúdo em v.
func open(key []byte, token string, v any) error {
	p, s, ok := strings.Cut(token, ".")
	if !ok {
		return errBadToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(p)
	if err != nil {
		return errBadToken
	}
	sig, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return errBadToken
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return errBadToken
	}
	return json.Unmarshal(payload, v)
}

// ---- ticket (Averitor -> gateway, via navegador) ----

// Ticket é o conteúdo do ticket de login.
type Ticket struct {
	Host  string
	Email string
	Name  string
	ID    string
	Exp   time.Time
}

type ticketClaims struct {
	jwt.Claims
	Name string `json:"name,omitempty"`
}

// IssueTicket assina o ticket (JWS HS256) de uso único para o host.
func (k *Keys) IssueTicket(host, email, name, jti string, now time.Time) (string, error) {
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: k.ticket}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return "", err
	}
	return jwt.Signed(sig).Claims(ticketClaims{
		Claims: jwt.Claims{Audience: jwt.Audience{host}, Subject: email, ID: jti, IssuedAt: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(TicketTTL))},
		Name:   name,
	}).Serialize()
}

// VerifyTicket confere assinatura, host e validade. O uso único (jti) é do chamador.
func (k *Keys) VerifyTicket(token, host string, now time.Time) (*Ticket, error) {
	parsed, err := jwt.ParseSigned(token, []jose.SignatureAlgorithm{jose.HS256})
	if err != nil {
		return nil, errBadToken
	}
	var c ticketClaims
	if err := parsed.Claims(k.ticket, &c); err != nil {
		return nil, errBadToken
	}
	if err := c.Claims.ValidateWithLeeway(jwt.Expected{AnyAudience: jwt.Audience{host}, Time: now}, 5*time.Second); err != nil {
		return nil, errBadToken
	}
	if c.Subject == "" || c.ID == "" || c.Expiry == nil {
		return nil, errBadToken
	}
	return &Ticket{Host: host, Email: strings.ToLower(c.Subject), Name: c.Name, ID: c.ID, Exp: c.Expiry.Time()}, nil
}

// ---- cookie do app (gateway -> navegador) ----

// CookieName é o nome do cookie do app; com cookies seguros usa o prefixo __Host- (somente deste host, sem Domain).
func CookieName(secure bool) string {
	if secure {
		return "__Host-averitor_app"
	}
	return "averitor_app"
}

// Session é a identidade provada pelo cookie; a autorização é reavaliada no snapshot a cada requisição.
type Session struct {
	Host  string    `json:"h"`
	Email string    `json:"e"`
	Name  string    `json:"n,omitempty"`
	IAt   time.Time `json:"i"`
	Exp   time.Time `json:"x"`
}

// SignCookie gera o valor do cookie.
func (k *Keys) SignCookie(s Session) (string, error) { return seal(k.cookie, s) }

// VerifyCookie confere assinatura, host e validade.
func (k *Keys) VerifyCookie(value, host string, now time.Time) (*Session, bool) {
	var s Session
	if err := open(k.cookie, value, &s); err != nil || s.Host != host || s.Email == "" || !now.Before(s.Exp) {
		return nil, false
	}
	return &s, true
}

// ---- estado do pedido de login (gateway -> Averitor, via navegador) ----

// LoginState diz de que host e caminho a pessoa veio.
type LoginState struct {
	Host string    `json:"h"`
	RD   string    `json:"rd"`
	Exp  time.Time `json:"x"`
}

// SignState assina o pedido de login; rd é limpo por SafeRD.
func (k *Keys) SignState(host, rd string, now time.Time) (string, error) {
	return seal(k.state, LoginState{Host: host, RD: SafeRD(rd), Exp: now.Add(StateTTL)})
}

// VerifyState confere assinatura e validade do pedido de login.
func (k *Keys) VerifyState(token string, now time.Time) (*LoginState, error) {
	var s LoginState
	if err := open(k.state, token, &s); err != nil || !now.Before(s.Exp) || s.Host == "" {
		return nil, errBadToken
	}
	s.RD = SafeRD(s.RD)
	return &s, nil
}

// ConsoleCookie é o que o Averitor guarda no navegador entre /apps-auth/start e /apps-auth/callback.
type ConsoleCookie struct {
	State string    `json:"s"`
	Nonce string    `json:"n"`
	Host  string    `json:"h"`
	RD    string    `json:"rd"`
	Exp   time.Time `json:"x"`
}

// SignConsole assina o cookie de console (10 min).
func (k *Keys) SignConsole(c ConsoleCookie) (string, error) { return seal(k.console, c) }

// VerifyConsole confere o cookie de console.
func (k *Keys) VerifyConsole(value string, now time.Time) (*ConsoleCookie, error) {
	var c ConsoleCookie
	if err := open(k.console, value, &c); err != nil || !now.Before(c.Exp) {
		return nil, errBadToken
	}
	return &c, nil
}

// SafeRD aceita só caminho relativo (começa em "/", sem "//", sem barra invertida nem caracteres de controle); o resto
// vira "/". Evita redirecionamento aberto.
func SafeRD(rd string) string {
	if rd == "" || len(rd) > 2048 || rd[0] != '/' || strings.HasPrefix(rd, "//") || strings.HasPrefix(rd, "/\\") {
		return "/"
	}
	for _, r := range rd {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return "/"
		}
	}
	return rd
}
