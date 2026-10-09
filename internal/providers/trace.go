package providers

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

type traceKey struct{}

// Níveis do registro de depuração.
const (
	TraceDebug = "debug"
	TraceInfo  = "info"
	TraceWarn  = "warn"
	TraceError = "error"
)

// WithTrace faz as chamadas feitas com ctx (HTTP dos adaptadores e etapas) registrarem o que fizeram em f.
func WithTrace(ctx context.Context, f func(level, msg string)) context.Context {
	return context.WithValue(ctx, traceKey{}, f)
}

// Tracef registra uma linha do registro de depuração, se ctx tiver um destino; a linha passa por Redact.
func Tracef(ctx context.Context, level, format string, args ...any) {
	if f, ok := ctx.Value(traceKey{}).(func(level, msg string)); ok {
		f(level, Redact(fmt.Sprintf(format, args...)))
	}
}

var secretPattern = regexp.MustCompile(`(?i)((?:token|secret|password|passwd|private_key|api_key|apikey|authorization|credentials?)["']?\s*[:=]\s*["']?)(?:Bearer\s+)?[^"'\s,}&]+`)
var bearerPattern = regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]+`)
var tokenPrefixes = regexp.MustCompile(`\b(?:gh[pousr]_|github_pat_|sk-|glpat-|xox[abp]-)[A-Za-z0-9_-]{8,}`)
var pemPattern = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)

// pemBase64Pattern pega uma chave privada em base64 ("-----BEGIN" codificado), como o Coolify a imprime ao gravar a chave de acesso.
var pemBase64Pattern = regexp.MustCompile(`LS0tLS1CRUdJTi[A-Za-z0-9+/=]*`)

// Redact esconde segredos conhecidos (valores de token, senha e chave, cabeçalhos Bearer e chaves privadas).
func Redact(s string) string {
	s = pemPattern.ReplaceAllString(s, "[chave privada omitida]")
	s = pemBase64Pattern.ReplaceAllString(s, "[chave privada omitida]")
	s = secretPattern.ReplaceAllString(s, "${1}***")
	s = bearerPattern.ReplaceAllString(s, "Bearer ***")
	return tokenPrefixes.ReplaceAllString(s, "***")
}

// TailSnippet é o Snippet pelo fim do texto: no log de uma falha a causa vem por último. Os segredos saem antes de cortar.
func TailSnippet(body []byte, n int) string {
	s := Redact(strings.Join(strings.Fields(string(body)), " "))
	if r := []rune(s); len(r) > n {
		s = "…" + string(r[len(r)-n:])
	}
	return s
}

// Snippet devolve o início de um corpo de resposta numa só linha, com no máximo n caracteres e sem segredos.
func Snippet(body []byte, n int) string {
	s := strings.Join(strings.Fields(string(body)), " ")
	if len([]rune(s)) > n {
		s = string([]rune(s)[:n]) + "…"
	}
	return Redact(s)
}
