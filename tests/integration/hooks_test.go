package integration

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api"
	"github.com/averitor/averitor/internal/appenv"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/provisioning"
	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/pushes"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
)

func sign(secret, body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return hex.EncodeToString(m.Sum(nil))
}

// hookEnv monta o webhook de push com os serviços reais de publicações e pushes sobre os dublês de provedor.
type hookEnv struct {
	*provEnv
	app      *apps.App
	pubs     *publications.Service
	pushes   *pushes.Service
	envs     *appenv.Service
	mux      *http.ServeMux
	scans    atomic.Int32
	bot      string
	seq      atomic.Int32
	userRepo *users.Store
	hooks    *api.HooksAPI
}

func newHookEnv(t *testing.T) *hookEnv {
	t.Helper()
	e := newProvEnv(t)
	res, err := e.create(t, "orcamento")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.engine.Process(e.ctx, res.RunID); err != nil {
		t.Fatal(err)
	}
	h := &hookEnv{provEnv: e, app: res.App, userRepo: users.New(e.d)}
	targets := &publications.Resolver{Apps: e.appsR, Recipes: e.engine.Recipes, Providers: fakeProviders{e.repo, e.pub}}
	envRepo := appenv.NewRepo(e.d, e.sealer)
	h.pubs = &publications.Service{
		Repo: publications.NewRepo(e.d), Targets: targets, Apps: e.appsR, Audit: audit.New(e.d), Alerts: e.alerts,
		SecretValues: envRepo.SecretValues, Poll: time.Millisecond, RestartWait: 5 * time.Millisecond, Timeout: time.Second, Ctx: e.ctx,
	}
	h.envs = &appenv.Service{Repo: envRepo, Targets: targets, Pubs: h.pubs, Audit: audit.New(e.d), Alerts: e.alerts}
	h.pushes = &pushes.Service{
		Repo: pushes.NewRepo(e.d), Users: h.userRepo, Locks: &workspaces.Lock{DB: e.d}, Apps: e.appsR, Audit: audit.New(e.d),
		Bot: func(context.Context, string, *apps.App) string { return h.bot },
	}
	hooks := &api.HooksAPI{Apps: e.appsR, MasterKey: e.key, Pushes: h.pushes, Pubs: h.pubs, Env: h.envs, Ctx: e.ctx,
		OnPush: func(context.Context, string, string) { h.scans.Add(1) }}
	h.hooks = hooks
	h.mux = http.NewServeMux()
	hooks.MountPublic(h.mux)
	return h
}

func (h *hookEnv) successAt(ref, commit string) {
	h.pub.mu.Lock()
	defer h.pub.mu.Unlock()
	h.pub.deployments = []providers.Deployment{{Ref: ref, State: "success", Stage: providers.StageLive, Commit: commit, StartedAt: time.Now(), FinishedAt: time.Now()}}
	h.pub.logs = map[string]string{ref: "Rolling update completed."}
}

// push envia um aviso de push; delivery vazio gera um identificador novo, e o corpo muda a cada envio.
func (h *hookEnv) push(provider, secret, event, delivery string, fields map[string]string) *httptest.ResponseRecorder {
	n := h.seq.Add(1)
	if delivery == "" {
		delivery = fmt.Sprintf("entrega-%d", n)
	}
	f := map[string]string{"ref": "refs/heads/main", "pusher": "pessoa", "email": "", "msg": "ajuste " + fmt.Sprint(n), "sha": fmt.Sprintf("sha%05d", n)}
	for k, v := range fields {
		f[k] = v
	}
	body := fmt.Sprintf(`{"ref":%q,"after":%q,"pusher":{"login":%q,"email":%q},"sender":{"login":%q},"head_commit":{"id":%q,"message":%q,"author":{"name":"Autor","email":"autor@acme.com"}},"commits":[{"id":%q}]}`,
		f["ref"], f["sha"], f["pusher"], f["email"], f["pusher"], f["sha"], f["msg"], f["sha"])
	req := httptest.NewRequest("POST", "/hooks/repo/"+provider+"/"+h.app.ID, strings.NewReader(body))
	req = req.WithContext(orgctx.With(req.Context(), h.org))
	if secret == "" {
		secret = provisioning.HookSecret(h.key, h.app.ID)
	}
	req.Header.Set("X-Hub-Signature-256", "sha256="+sign(secret, body))
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", delivery)
	rr := httptest.NewRecorder()
	h.mux.ServeHTTP(rr, req)
	return rr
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

func (h *hookEnv) appStatus() string {
	a, _ := h.appsR.Get(h.ctx, h.org, h.app.ID)
	return a.LastPublicationStatus
}

func TestPushWebhookVerifiesSignatureAndTracksPublication(t *testing.T) {
	h := newHookEnv(t)

	if rr := h.push("gitea", "segredo-errado", "push", "", nil); rr.Code != http.StatusUnauthorized {
		t.Fatalf("assinatura inválida = %d", rr.Code)
	}
	if h.scans.Load() != 0 {
		t.Fatal("assinatura inválida não pode disparar nada")
	}
	if rr := h.push("gitea", "", "issues", "", nil); rr.Code != http.StatusNoContent || h.scans.Load() != 0 {
		t.Fatalf("evento que não é push = %d", rr.Code)
	}
	req := httptest.NewRequest("POST", "/hooks/repo/gitea/naoexiste", strings.NewReader(`{"ref":"refs/heads/main"}`))
	req = req.WithContext(orgctx.With(req.Context(), h.org))
	req.Header.Set("X-Gitea-Signature", sign(provisioning.HookSecret(h.key, "naoexiste"), `{"ref":"refs/heads/main"}`))
	req.Header.Set("X-Gitea-Event", "push")
	rr := httptest.NewRecorder()
	h.mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("app inexistente = %d", rr.Code)
	}

	// push com publicação bem-sucedida
	h.successAt("d1", "sha00001")
	if rr := h.push("gitea", "", "push", "", map[string]string{"sha": "sha00001"}); rr.Code != http.StatusAccepted {
		t.Fatalf("push = %d", rr.Code)
	}
	waitUntil(t, func() bool { return h.appStatus() == "success" && h.scans.Load() == 1 })
	list, _ := h.pubs.Repo.List(h.ctx, h.app.ID, 10)
	if len(list) != 1 || list[0].State != publications.StateSuccess || !list[0].Active || list[0].Source != publications.SourcePush || list[0].PushID == "" || list[0].RemoteRef != "d1" {
		t.Fatalf("publicação do push: %+v", list)
	}

	// push com publicação que falha: status, etapa e alerta publication_failed
	h.pub.mu.Lock()
	h.pub.deployments = []providers.Deployment{{Ref: "d2", State: "failed", Stage: providers.StageFailed, FailedStage: providers.StageBuilding, StartedAt: time.Now(), FinishedAt: time.Now()}}
	h.pub.logs = map[string]string{"d2": "npm ERR! missing script: build"}
	h.pub.mu.Unlock()
	if rr := h.push("gitea", "", "push", "", nil); rr.Code != http.StatusAccepted {
		t.Fatalf("push 2 = %d", rr.Code)
	}
	waitUntil(t, func() bool { return h.appStatus() == "failed" })
	failed, _ := h.pubs.Repo.Latest(h.ctx, h.app.ID)
	if failed.State != publications.StateFailed || failed.FailedStage != "building" || !strings.Contains(failed.LogTail, "missing script") {
		t.Fatalf("falha: %+v", failed)
	}
	if active, _ := h.pubs.Repo.Active(h.ctx, h.app.ID); active == nil || active.RemoteRef != "d1" {
		t.Fatalf("a versão anterior continua ativa: %+v", active)
	}
	al, _ := h.alerts.List(h.ctx, h.org, true, 10)
	found := false
	for _, a := range al {
		found = found || (a.Kind == alerts.KindPublicationFailed && a.AppID == h.app.ID && a.Params["stage"] == "building")
	}
	if !found {
		t.Fatalf("alerta publication_failed com a etapa ausente: %+v", al)
	}
}

func TestPushFromGitHubTriggersDeployOnlyForGitHub(t *testing.T) {
	h := newHookEnv(t)
	h.successAt("d1", "sha00001")

	if rr := h.push("gitea", "", "push", "", nil); rr.Code != http.StatusAccepted { // o Gitea chama o gancho de deploy sozinho
		t.Fatalf("push gitea = %d", rr.Code)
	}
	time.Sleep(50 * time.Millisecond)
	if n := h.pub.deploys.Load(); n != 0 {
		t.Fatalf("gitea não deve pedir deploy, pediu %d", n)
	}
	waitUntil(t, func() bool { return h.appStatus() == "success" })
	if rr := h.push("github", "", "push", "", nil); rr.Code != http.StatusAccepted {
		t.Fatalf("push github = %d", rr.Code)
	}
	waitUntil(t, func() bool { return h.pub.deploys.Load() == 1 })
}
