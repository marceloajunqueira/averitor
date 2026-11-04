package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/appenv"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/pushes"
)

// HooksAPI recebe os webhooks de push dos repositórios (sem sessão; autenticados por assinatura).
type HooksAPI struct {
	Apps      *apps.Repo
	MasterKey []byte
	// MasterKeysFor devolve as chaves que valem para o tenant do contexto (multi-tenant: a dele e, se veio de uma instalação
	// standalone, a chave antiga com que os webhooks já cadastrados foram assinados); sem ele vale MasterKey.
	MasterKeysFor func(ctx context.Context) [][]byte
	// Pushes registra o push e a auditoria; Pubs abre e acompanha a publicação; Env detecta as variáveis novas (opcional).
	Pushes *pushes.Service
	Pubs   *publications.Service
	Env    *appenv.Service
	// Gate (opcional) bloqueia a publicação do push quando os dados do app passaram do limite de volumes (spec 007). O gancho de deploy
	// que o Gitea chama direto no destino de publicação não passa pelo Averitor e não é bloqueado.
	Gate publications.VolumeGate
	// OnPush, se definido, roda a cada push válido e novo (enfileira a varredura de segredos).
	OnPush func(ctx context.Context, orgID, appID string)
	// Ctx é o contexto do servidor: o acompanhamento da publicação continua depois da resposta do webhook.
	Ctx context.Context
	Log *slog.Logger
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

// validFor confere a assinatura com cada chave do tenant.
func (h *HooksAPI) validFor(ctx context.Context, appID string, body []byte, r *http.Request) bool {
	keys := [][]byte{h.MasterKey}
	if h.MasterKeysFor != nil {
		keys = h.MasterKeysFor(ctx)
	}
	for _, k := range keys {
		if validSignature(provisioning.HookSecret(k, appID), body, r) {
			return true
		}
	}
	return false
}

// ctxFor devolve o contexto do servidor com o tenant da requisição: o acompanhamento da publicação continua depois da resposta.
func (h *HooksAPI) ctxFor(orgID string) context.Context {
	base := context.Background()
	if h.Ctx != nil {
		base = h.Ctx
	}
	return orgctx.With(base, orgID)
}

func (h *HooksAPI) warn(msg string, args ...any) {
	if h.Log != nil {
		h.Log.Warn(msg, args...)
	}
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
	if !h.validFor(r.Context(), appID, body, r) {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	app, err := h.Apps.Get(r.Context(), orgID, appID)
	if err != nil {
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
	if h.Pushes == nil || h.Pubs == nil {
		if h.OnPush != nil {
			h.OnPush(context.WithoutCancel(r.Context()), orgID, appID)
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	provider := r.PathValue("provider")
	delivery := r.Header.Get("X-GitHub-Delivery")
	if delivery == "" {
		delivery = r.Header.Get("X-Gitea-Delivery")
	}
	var target *publications.Target
	branch := "main"
	if t, err := h.Pubs.Targets.ForApp(r.Context(), app); err == nil {
		target, branch = t, t.PublishedBranch
	}
	res, err := h.Pushes.Handle(r.Context(), pushes.Input{OrgID: orgID, App: app, Provider: provider, DeliveryID: delivery, Body: body, PublishedBranch: branch})
	if err != nil {
		apierr.Write(w, apierr.BadRequest("", nil))
		return
	}
	if res.Duplicate {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if h.OnPush != nil {
		h.OnPush(context.WithoutCancel(r.Context()), orgID, appID)
	}
	if res.Publish && target != nil {
		h.publishPush(r.Context(), app, target, res, provider)
	}
	w.WriteHeader(http.StatusAccepted)
}

// publishPush abre a publicação do push, pede o deploy quando o provedor não chama o gancho do destino (GitHub) e a acompanha.
func (h *HooksAPI) publishPush(ctx context.Context, app *apps.App, t *publications.Target, res *pushes.Result, provider string) {
	if app.PinnedCommit != "" {
		return // versão fixada: o push fica registrado, mas não é publicado
	}
	if h.Env != nil {
		go func() { _, _ = h.Env.Detect(context.WithoutCancel(ctx), app.OrgID, app.ID) }()
	}
	pub, err := h.Pubs.Begin(ctx, publications.Publication{
		OrgID: app.OrgID, AppID: app.ID, Source: publications.SourcePush, PushID: res.Record.ID,
		CommitSHA: res.Push.HeadSHA, CommitMessage: res.Push.HeadMessage,
	}, true)
	if err != nil {
		h.warn("não foi possível abrir a publicação do push", "app", app.ID, "err", err)
		return
	}
	_ = h.Pushes.Repo.SetPublication(ctx, res.Record.ID, pub.ID)
	if h.Gate != nil {
		if err := h.Gate.Check(h.ctxFor(app.OrgID), app.ID); err != nil {
			h.Pubs.Fail(ctx, pub, providers.StageQueued, "Publicação bloqueada: os dados do app passaram do limite de tamanho. Peça aumento do limite à administração.")
			return
		}
	}
	deploy := provider == "github" // o GitHub não chama o gancho de deploy do destino (exige cabeçalho Authorization)
	if deploy && h.Env != nil {
		if names, err := h.Env.MissingRequired(ctx, app.ID); err == nil && len(names) > 0 {
			h.Pubs.Fail(ctx, pub, providers.StageQueued, (&appenv.MissingError{Names: names}).Error())
			return
		}
	}
	bg := h.ctxFor(app.OrgID)
	go func() {
		if deploy {
			if err := t.Publisher.Deploy(bg, t.Remote); err != nil {
				if bg.Err() == nil {
					h.warn("não foi possível pedir a publicação ao destino", "app", app.ID, "err", err)
					h.Pubs.Fail(context.WithoutCancel(bg), pub, providers.StageQueued, "Não foi possível pedir a publicação ao destino: "+providers.Redact(err.Error()))
				}
				return
			}
		}
		if err := h.Pubs.Track(bg, t, pub.ID, false); err != nil && !errors.Is(err, context.Canceled) && bg.Err() == nil {
			h.warn("acompanhamento da publicação terminou com erro", "app", app.ID, "err", err)
		}
	}()
}
