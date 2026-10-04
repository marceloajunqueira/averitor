package integration

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/alerts"
	"github.com/craftero/craftero/internal/api"
	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/orgctx"
	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/provisioning"
)

func sign(secret, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return hex.EncodeToString(m.Sum(nil))
}

func TestPushWebhookVerifiesSignatureAndTracksPublication(t *testing.T) {
	e := newProvEnv(t)
	res, _ := e.create(t, "orcamento")
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}

	var pushes atomic.Int32
	h := &api.HooksAPI{
		Apps: e.appsR, MasterKey: e.key, Ctx: e.ctx,
		Tracker: &apps.PublicationTracker{Apps: e.appsR, Recipes: e.engine.Recipes, Providers: fakeProviders{e.repo, e.pub}, Alerts: e.alerts, Poll: time.Millisecond, Timeout: time.Second},
		OnPush:  func(context.Context, string, string) { pushes.Add(1) },
	}
	mux := http.NewServeMux()
	h.MountPublic(mux)
	send := func(secret, event, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/hooks/repo/gitea/"+res.App.ID, strings.NewReader(body))
		req = req.WithContext(orgctx.With(req.Context(), e.org))
		req.Header.Set("X-Gitea-Signature", sign(secret, body))
		req.Header.Set("X-Gitea-Event", event)
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		return rr
	}
	good := provisioning.HookSecret(e.key, res.App.ID)
	body := `{"ref":"refs/heads/main"}`

	if rr := send("segredo-errado", "push", body); rr.Code != http.StatusUnauthorized {
		t.Fatalf("assinatura inválida = %d", rr.Code)
	}
	if pushes.Load() != 0 {
		t.Fatal("assinatura inválida não pode disparar nada")
	}
	if rr := send(good, "issues", body); rr.Code != http.StatusNoContent || pushes.Load() != 0 {
		t.Fatalf("evento que não é push = %d", rr.Code)
	}
	req := httptest.NewRequest("POST", "/hooks/repo/gitea/naoexiste", strings.NewReader(body))
	req = req.WithContext(orgctx.With(req.Context(), e.org))
	req.Header.Set("X-Gitea-Signature", sign(provisioning.HookSecret(e.key, "naoexiste"), body))
	req.Header.Set("X-Gitea-Event", "push")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("app inexistente = %d", rr.Code)
	}

	// push com publicação bem-sucedida
	e.pub.status = providers.DeployStatus{State: "success", FinishedAt: time.Now().Add(time.Hour)}
	if rr := send(good, "push", body); rr.Code != http.StatusAccepted {
		t.Fatalf("push = %d %s", rr.Code, rr.Body)
	}
	waitUntil(t, func() bool {
		a, _ := e.appsR.Get(e.ctx, e.org, res.App.ID)
		return a.LastPublicationStatus == "success" && pushes.Load() == 1
	})

	// push com publicação que falha: status e alerta publication_failed
	e.pub.status = providers.DeployStatus{State: "failed", FinishedAt: time.Now().Add(time.Hour)}
	if rr := send(good, "push", body); rr.Code != http.StatusAccepted {
		t.Fatalf("push 2 = %d", rr.Code)
	}
	waitUntil(t, func() bool { a, _ := e.appsR.Get(e.ctx, e.org, res.App.ID); return a.LastPublicationStatus == "failed" })
	list, _ := e.alerts.List(e.ctx, e.org, true, 10)
	found := false
	for _, a := range list {
		found = found || (a.Kind == alerts.KindPublicationFailed && a.AppID == res.App.ID)
	}
	if !found {
		t.Fatalf("alerta publication_failed ausente: %+v", list)
	}
}

func TestPushFromGitHubTriggersDeployOnlyForGitHub(t *testing.T) {
	e := newProvEnv(t)
	res, _ := e.create(t, "orcamento")
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	h := &api.HooksAPI{
		Apps: e.appsR, MasterKey: e.key, Ctx: e.ctx,
		Tracker: &apps.PublicationTracker{Apps: e.appsR, Recipes: e.engine.Recipes, Providers: fakeProviders{e.repo, e.pub}, Alerts: e.alerts, Poll: time.Millisecond, Timeout: time.Second},
	}
	mux := http.NewServeMux()
	h.MountPublic(mux)
	push := func(provider string) {
		body := `{"ref":"refs/heads/main"}`
		req := httptest.NewRequest("POST", "/hooks/repo/"+provider+"/"+res.App.ID, strings.NewReader(body))
		req = req.WithContext(orgctx.With(req.Context(), e.org))
		req.Header.Set("X-Hub-Signature-256", "sha256="+sign(provisioning.HookSecret(e.key, res.App.ID), body))
		req.Header.Set("X-GitHub-Event", "push")
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusAccepted {
			t.Fatalf("push %s = %d", provider, rr.Code)
		}
	}
	e.pub.status = providers.DeployStatus{State: "success", FinishedAt: time.Now().Add(time.Hour)}

	push("gitea") // o Gitea chama o gancho de deploy sozinho
	time.Sleep(50 * time.Millisecond)
	if n := e.pub.deploys.Load(); n != 0 {
		t.Fatalf("gitea não deve pedir deploy, pediu %d", n)
	}
	push("github")
	waitUntil(t, func() bool { return e.pub.deploys.Load() == 1 })
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condição não atingida a tempo")
}
