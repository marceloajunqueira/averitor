package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// HTTP é o cliente JSON comum dos adaptadores: traduz falhas de rede e de credencial em *Error
// e devolve o status para que cada adaptador trate 404 e 409 conforme a operação.
type HTTP struct {
	Provider string
	BaseURL  string
	Header   http.Header
	Client   *http.Client
	// Auth, se definido, devolve o valor do cabeçalho Authorization a cada requisição (tokens que expiram).
	Auth func(ctx context.Context) (string, error)
}

// Authorize aplica à requisição os cabeçalhos fixos e, se houver, a autorização dinâmica.
func (h *HTTP) Authorize(ctx context.Context, req *http.Request) error {
	for k, v := range h.Header {
		req.Header[k] = v
	}
	if h.Auth == nil {
		return nil
	}
	v, err := h.Auth(ctx)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", v)
	return nil
}

// NewHTTP cria o cliente; header carrega a autorização.
func NewHTTP(provider, baseURL string, header http.Header) *HTTP {
	return &HTTP{
		Provider: provider, BaseURL: strings.TrimRight(baseURL, "/"), Header: header,
		Client: &http.Client{Timeout: 30 * time.Second},
	}
}

// Do envia a requisição. in é codificado em JSON (se não nil) e a resposta 2xx é decodificada em out
// (se não nil). 401 e 403 viram credentials_invalid e falhas de conexão viram unreachable; os demais
// status não 2xx são devolvidos com err nulo para o chamador decidir.
func (h *HTTP) Do(ctx context.Context, op, method, path string, in, out any) (int, error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.BaseURL+path, body)
	if err != nil {
		return 0, &Error{Code: CodeUnreachable, Provider: h.Provider, Op: op, Err: err}
	}
	if err := h.Authorize(ctx, req); err != nil {
		var pe *Error
		if errors.As(err, &pe) {
			return 0, pe
		}
		return 0, &Error{Code: CodeUnreachable, Provider: h.Provider, Op: op, Err: err}
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := h.Client.Do(req)
	if err != nil {
		return 0, &Error{Code: CodeUnreachable, Provider: h.Provider, Op: op, Err: scrub(err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return resp.StatusCode, &Error{Code: CodeCredentialsInvalid, Provider: h.Provider, Op: op}
	}
	if resp.StatusCode >= 500 {
		return resp.StatusCode, &Error{Code: CodeUnreachable, Provider: h.Provider, Op: op, Err: fmt.Errorf("status %d", resp.StatusCode)}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 && out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil && err != io.EOF {
			return resp.StatusCode, &Error{Code: CodeConflict, Provider: h.Provider, Op: op, Err: fmt.Errorf("resposta inesperada")}
		}
	}
	return resp.StatusCode, nil
}

// Expect executa Do e transforma qualquer status fora de ok em *Error (404 vira not_found; o resto, conflict).
func (h *HTTP) Expect(ctx context.Context, op, method, path string, in, out any, ok ...int) error {
	status, err := h.Do(ctx, op, method, path, in, out)
	if err != nil {
		return err
	}
	if status >= 200 && status < 300 && len(ok) == 0 {
		return nil
	}
	for _, s := range ok {
		if s == status {
			return nil
		}
	}
	code := CodeConflict
	if status == http.StatusNotFound {
		code = CodeNotFound
	}
	return &Error{Code: code, Provider: h.Provider, Op: op, Err: fmt.Errorf("status %d", status)}
}

// scrub tira do erro de rede a URL completa, que pode conter parâmetros sensíveis.
func scrub(err error) error {
	if ue, ok := err.(interface{ Unwrap() error }); ok && ue.Unwrap() != nil {
		return ue.Unwrap()
	}
	return err
}
