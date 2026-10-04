package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/craftero/craftero/internal/api/apierr"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/orgctx"
	"github.com/craftero/craftero/internal/provisioning"
)

// HooksAPI recebe os webhooks de push dos repositórios (sem sessão; autenticados por assinatura).
type HooksAPI struct {
	Apps      *apps.Repo
	MasterKey []byte
	Tracker   *apps.PublicationTracker
	// OnPush, se definido, roda a cada push válido (enfileira a varredura de segredos).
	OnPush func(ctx context.Context, orgID, appID string)
	// Ctx é o contexto do servidor: o acompanhamento da publicação continua depois da resposta do webhook.
	Ctx context.Context
	Log *slog.Logger
	Now func() time.Time
}

// MountPublic registra as rotas públicas (fora de /api/v1).
func (h *HooksAPI) MountPublic(mux *http.ServeMux) {
	mux.HandleFunc("POST /hooks/repo/{provider}/{appId}", h.repoHook)
}

func validSignature(secret string, body []byte, r *http.Request) bool {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	want := m.Sum(nil)
	for _, hdr := range []string{"X-Gitea-Signature", "X-Hub-Signature-256"} {
		got := strings.TrimPrefix(r.Header.Get(hdr), "sha256=")
		if got == "" {
			continue
		}
		if b, err := hex.DecodeString(got); err == nil && hmac.Equal(b, want) {
			return true
		}
	}
	return false
}

func (h *HooksAPI) repoHook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		apierr.Write(w, apierr.BadRequest("", nil))
		return
	}
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	appID := r.PathValue("appId")
	if !validSignature(provisioning.HookSecret(h.MasterKey, appID), body, r) {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	if _, err := h.Apps.Get(r.Context(), orgID, appID); err != nil {
		apierr.Write(w, apierr.NotFound())
		return
	}
	event := r.Header.Get("X-Gitea-Event")
	if event == "" {
		event = r.Header.Get("X-GitHub-Event")
	}
	if event != "push" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	now := time.Now
	if h.Now != nil {
		now = h.Now
	}
	since := now()
	if h.OnPush != nil {
		h.OnPush(context.WithoutCancel(r.Context()), orgID, appID)
	}
	if h.Tracker != nil {
		ctx := h.Ctx
		if ctx == nil {
			ctx = context.Background()
		}
		// o GitHub não chama o gancho de deploy do Coolify (exige cabeçalho Authorization): o Craftero pede a publicação
		deploy := r.PathValue("provider") == "github"
		go func() {
			if deploy {
				if err := h.Tracker.Deploy(ctx, orgID, appID); err != nil {
					if ctx.Err() == nil && h.Log != nil {
						h.Log.Warn("não foi possível pedir a publicação ao destino", "app", appID, "err", err)
					}
					return
				}
			}
			if err := h.Tracker.Track(ctx, orgID, appID, since); err != nil && ctx.Err() == nil && h.Log != nil {
				h.Log.Warn("acompanhamento da publicação terminou com erro", "app", appID, "err", err)
			}
		}()
	}
	w.WriteHeader(http.StatusAccepted)
}
