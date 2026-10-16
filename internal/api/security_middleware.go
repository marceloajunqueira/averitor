package api

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/averitor/averitor/internal/api/apierr"
)

// MaxAPIBody é o maior corpo aceito nas rotas da API e nos webhooks (o logotipo define o próprio limite, maior).
const MaxAPIBody = 2 << 20

const spaCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
	"connect-src 'self' ws: wss:; frame-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'self'; form-action 'self'"

// harden aplica, a todas as respostas, os cabeçalhos de segurança, o limite de corpo e a recuperação de pânico.
// O editor (/w/) e o terminal (/t/) ficam sem a política de conteúdo do Averitor: o code-server define a sua.
func harden(secure bool, log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Error("pânico ao tratar a requisição", "path", r.URL.Path, "panic", rec) // sem corpo nem cabeçalhos: podem ter segredos
				apierr.Write(w, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, nil))
			}
		}()
		if crossOriginWrite(r) {
			apierr.Write(w, apierr.Forbidden())
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		p := r.URL.Path
		editor := strings.HasPrefix(p, "/w/") || strings.HasPrefix(p, "/t/")
		if !editor {
			h.Set("X-Frame-Options", "DENY")
			h.Set("Content-Security-Policy", spaCSP)
		}
		if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/auth/") || strings.HasPrefix(p, "/hooks/") || strings.HasPrefix(p, "/internal/") {
			h.Set("Cache-Control", "no-store")
			if r.Body != nil && p != "/api/v1/branding/logo" {
				r.Body = http.MaxBytesReader(w, r.Body, MaxAPIBody)
			}
		}
		next.ServeHTTP(w, r)
	})
}
