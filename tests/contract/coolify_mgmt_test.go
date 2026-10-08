package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/craftero/craftero/internal/providers"
)

// fakeCoolifyMgmt imita só as rotas da gestão da publicação (variáveis, reinício, logs, publicações e commit fixo).
type fakeCoolifyMgmt struct {
	mu          sync.Mutex
	token       string
	envs        []map[string]any
	nextID      int
	noBulk      bool // sem /envs/bulk (V1)
	noRestart   bool // sem /restart (V2)
	failOnce    map[string]bool
	deployCalls int
	restarts    int
	gitSHA      string
	deployments []map[string]any
	appLogs     string
}

func newFakeCoolifyMgmt(token string) (*fakeCoolifyMgmt, *httptest.Server) {
	f := &fakeCoolifyMgmt{token: token, failOnce: map[string]bool{}}
	return f, httptest.NewServer(f)
}

// upsert imita o Coolify: cada variável nasce com uma cópia de pré-visualização, que não é apagada com a normal.
func (f *fakeCoolifyMgmt) upsert(body map[string]any) {
	for _, e := range f.envs {
		if e["key"] == body["key"] && e["is_preview"] == false {
			e["value"], e["is_buildtime"] = body["value"], body["is_buildtime"]
			return
		}
	}
	for _, preview := range []bool{false, true} {
		f.nextID++
		f.envs = append(f.envs, map[string]any{"uuid": fmt.Sprintf("env-%d", f.nextID), "key": body["key"], "value": body["value"], "is_buildtime": body["is_buildtime"], "is_preview": preview})
	}
}

func (f *fakeCoolifyMgmt) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		writeJSON(w, 401, map[string]string{"message": "Unauthenticated."})
		return
	}
	key := r.Method + " " + r.URL.Path
	if f.failOnce[key] {
		delete(f.failOnce, key)
		writeJSON(w, 503, map[string]string{})
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	p := strings.TrimPrefix(r.URL.Path, "/api/v1")
	switch {
	case strings.HasSuffix(p, "/envs/bulk") && r.Method == "PATCH":
		if f.noBulk {
			writeJSON(w, 404, map[string]string{})
			return
		}
		data, _ := body["data"].([]any)
		for _, d := range data {
			f.upsert(d.(map[string]any))
		}
		writeJSON(w, 200, map[string]string{"message": "ok"})
	case strings.HasSuffix(p, "/envs") && r.Method == "GET":
		writeJSON(w, 200, f.envs)
	case strings.HasSuffix(p, "/envs") && (r.Method == "POST" || r.Method == "PATCH"):
		f.upsert(body)
		writeJSON(w, 201, map[string]string{"uuid": "x"})
	case strings.Contains(p, "/envs/") && r.Method == "DELETE":
		id := p[strings.LastIndex(p, "/")+1:]
		for i, e := range f.envs {
			if e["uuid"] == id {
				f.envs = append(f.envs[:i], f.envs[i+1:]...)
				break
			}
		}
		writeJSON(w, 200, map[string]string{})
	case strings.HasSuffix(p, "/restart") && r.Method == "GET":
		if f.noRestart {
			writeJSON(w, 404, map[string]string{})
			return
		}
		f.restarts++
		writeJSON(w, 200, map[string]string{"message": "Restart request queued."})
	case p == "/deploy" && r.Method == "GET":
		f.deployCalls++
		writeJSON(w, 200, map[string]any{"deployments": []any{}})
	case strings.HasSuffix(p, "/logs") && r.Method == "GET":
		writeJSON(w, 200, map[string]string{"logs": f.appLogs})
	case strings.HasPrefix(p, "/deployments/applications/") && r.Method == "GET":
		writeJSON(w, 200, map[string]any{"deployments": f.deployments})
	case strings.HasPrefix(p, "/deployments/") && r.Method == "GET":
		ref := strings.TrimPrefix(p, "/deployments/")
		for _, d := range f.deployments {
			if d["deployment_uuid"] == ref {
				writeJSON(w, 200, d)
				return
			}
		}
		writeJSON(w, 404, map[string]string{})
	case strings.HasPrefix(p, "/applications/") && r.Method == "PATCH":
		if v, ok := body["git_commit_sha"].(string); ok {
			f.gitSHA = v
		}
		writeJSON(w, 200, map[string]string{})
	default:
		writeJSON(w, 404, map[string]string{"message": "rota " + key})
	}
}

func mgmtAdapter(t *testing.T, url, token string) providers.Publisher {
	t.Helper()
	return coolifyAdapter(t, url, token)
}

var mgmtApp = providers.RemoteApp{UUID: "app-1", Name: "fin-orcamento"}

func TestCoolifySyncEnvIsIdempotentAndRemoves(t *testing.T) {
	f, srv := newFakeCoolifyMgmt("tok")
	defer srv.Close()
	pub := mgmtAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	set := []providers.EnvVar{{Name: "API_URL", Value: "https://x"}, {Name: "API_TOKEN", Value: "s3gr3d0", IsSecret: true}}
	for i := 0; i < 2; i++ { // repetir não duplica
		if err := pub.SyncEnv(ctx, mgmtApp, set, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, err := pub.ListEnv(ctx, mgmtApp)
	if err != nil || len(got) != 2 {
		t.Fatalf("variáveis: %v %+v", err, got)
	}
	for _, e := range f.envs {
		secret := e["key"] == "API_TOKEN"
		if e["is_buildtime"] == secret { // segredo só em tempo de execução
			t.Fatalf("%v: is_buildtime = %v", e["key"], e["is_buildtime"])
		}
	}
	if err := pub.SyncEnv(ctx, mgmtApp, nil, []string{"API_URL", "NAO_EXISTE"}); err != nil {
		t.Fatal(err)
	}
	if got, _ = pub.ListEnv(ctx, mgmtApp); len(got) != 1 || got[0].Name != "API_TOKEN" || got[0].Value != "s3gr3d0" {
		t.Fatalf("depois de remover: %+v", got)
	}
	for _, e := range f.envs { // nada de cópia de pré-visualização órfã
		if e["key"] == "API_URL" {
			t.Fatalf("a cópia de pré-visualização ficou: %+v", e)
		}
	}
}

func TestCoolifySyncEnvFallsBackWithoutBulkAndResumesAfterFailure(t *testing.T) {
	f, srv := newFakeCoolifyMgmt("tok")
	defer srv.Close()
	pub := mgmtAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	f.noBulk = true
	set := []providers.EnvVar{{Name: "A", Value: "1"}, {Name: "B", Value: "2"}}
	if err := pub.SyncEnv(ctx, mgmtApp, set, nil); err != nil {
		t.Fatal(err)
	}
	if err := pub.SyncEnv(ctx, mgmtApp, []providers.EnvVar{{Name: "A", Value: "9"}}, nil); err != nil { // atualiza sem duplicar
		t.Fatal(err)
	}
	if got, _ := pub.ListEnv(ctx, mgmtApp); len(got) != 2 || got[0].Value != "9" {
		t.Fatalf("sem lote: %+v", got)
	}

	f.noBulk = false
	f.failOnce["PATCH /api/v1/applications/app-1/envs/bulk"] = true
	err := pub.SyncEnv(ctx, mgmtApp, []providers.EnvVar{{Name: "C", Value: "3"}}, nil)
	if providers.CodeOf(err) != providers.CodeUnreachable {
		t.Fatalf("5xx deve virar unreachable: %v", err)
	}
	if err := pub.SyncEnv(ctx, mgmtApp, []providers.EnvVar{{Name: "C", Value: "3"}}, nil); err != nil {
		t.Fatalf("retomada: %v", err)
	}
	if got, _ := pub.ListEnv(ctx, mgmtApp); len(got) != 3 {
		t.Fatalf("depois de retomar: %+v", got)
	}
}

func TestCoolifyRestartFallsBackToDeploy(t *testing.T) {
	f, srv := newFakeCoolifyMgmt("tok")
	defer srv.Close()
	pub := mgmtAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	if err := pub.Restart(ctx, mgmtApp); err != nil || f.restarts != 1 || f.deployCalls != 0 {
		t.Fatalf("reinício: %v restarts=%d deploys=%d", err, f.restarts, f.deployCalls)
	}
	f.noRestart = true
	if err := pub.Restart(ctx, mgmtApp); err != nil || f.deployCalls != 1 {
		t.Fatalf("fallback: %v deploys=%d", err, f.deployCalls)
	}
}

func TestCoolifyPinCommitAndAppLog(t *testing.T) {
	f, srv := newFakeCoolifyMgmt("tok")
	defer srv.Close()
	pub := mgmtAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	if err := pub.PinCommit(ctx, mgmtApp, "abc1234"); err != nil || f.gitSHA != "abc1234" {
		t.Fatalf("fixar: %v %q", err, f.gitSHA)
	}
	if err := pub.PinCommit(ctx, mgmtApp, ""); err != nil || f.gitSHA != "HEAD" {
		t.Fatalf("voltar ao ramo: %v %q", err, f.gitSHA)
	}
	f.appLogs = "linha 1\nlinha 2"
	if out, err := pub.AppLog(ctx, mgmtApp, 50); err != nil || out != "linha 1\nlinha 2" {
		t.Fatalf("log do app: %v %q", err, out)
	}
	if !pub.Capabilities().PinnedCommit || !pub.Capabilities().Envs {
		t.Fatalf("capacidades: %+v", pub.Capabilities())
	}
}

func coolifyLog(lines ...string) string {
	type entry struct {
		Output string `json:"output"`
		Hidden bool   `json:"hidden"`
	}
	var entries []entry
	for _, l := range lines {
		entries = append(entries, entry{Output: l})
	}
	entries = append(entries, entry{Output: "saida-de-build-oculta", Hidden: true})
	b, _ := json.Marshal(entries)
	return string(b)
}

func TestCoolifyDeploymentsStagesAndLogOffset(t *testing.T) {
	f, srv := newFakeCoolifyMgmt("tok")
	defer srv.Close()
	pub := mgmtAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	f.deployments = []map[string]any{
		{"deployment_uuid": "d3", "status": "in_progress", "commit": "ccc", "created_at": "2026-10-08T10:00:00Z",
			"logs": coolifyLog("Starting deployment of app", "Importing repo", "Building docker image started.")},
		{"deployment_uuid": "d2", "status": "failed", "commit": "bbb", "created_at": "2026-10-08T09:00:00Z", "finished_at": "2026-10-08T09:03:00Z",
			"logs": coolifyLog("Importing repo", "Building docker image started.", "npm ERR! missing script: build")},
		{"deployment_uuid": "d1", "status": "finished", "commit": "aaa", "created_at": "2026-10-08T08:00:00Z", "finished_at": "2026-10-08T08:02:00Z",
			"logs": coolifyLog("Rolling update completed.")},
		{"deployment_uuid": "d0", "status": "queued", "created_at": "2026-10-08T11:00:00Z", "logs": ""},
	}
	list, err := pub.ListDeployments(ctx, mgmtApp, 3)
	if err != nil || len(list) != 3 {
		t.Fatalf("lista: %v %+v", err, list)
	}
	if list[0].State != "running" || list[0].Stage != providers.StageBuilding || list[0].Commit != "ccc" {
		t.Fatalf("em andamento: %+v", list[0])
	}
	if list[1].State != "failed" || list[1].Stage != providers.StageFailed || list[1].FailedStage != providers.StageBuilding || list[1].FinishedAt.IsZero() {
		t.Fatalf("falha: %+v", list[1])
	}
	if list[2].State != "success" || list[2].Stage != providers.StageLive {
		t.Fatalf("sucesso: %+v", list[2])
	}
	all, _ := pub.ListDeployments(ctx, mgmtApp, 0)
	if all[3].State != "queued" || all[3].Stage != providers.StageQueued {
		t.Fatalf("na fila: %+v", all[3])
	}

	text, next, done, err := pub.DeploymentLog(ctx, mgmtApp, "d2", 0)
	if err != nil || !done || !strings.Contains(text, "npm ERR! missing script: build") || !strings.Contains(text, "saida-de-build-oculta") {
		t.Fatalf("log: %v done=%v %q", err, done, text)
	}
	rest, next2, _, _ := pub.DeploymentLog(ctx, mgmtApp, "d2", next)
	if rest != "" || next2 != next {
		t.Fatalf("sem novidade deve devolver vazio: %q %d %d", rest, next, next2)
	}
	part, _, done, _ := pub.DeploymentLog(ctx, mgmtApp, "d3", 0)
	if done || !strings.Contains(part, "Importing repo") {
		t.Fatalf("em andamento: done=%v %q", done, part)
	}
	if _, _, _, err := pub.DeploymentLog(ctx, mgmtApp, "inexistente", 0); providers.CodeOf(err) != providers.CodeNotFound {
		t.Fatalf("publicação inexistente: %v", err)
	}
}

func TestCoolifyMgmtInvalidCredentialsAndUnreachable(t *testing.T) {
	_, srv := newFakeCoolifyMgmt("tok")
	pub := mgmtAdapter(t, srv.URL, "errado")
	ctx := context.Background()
	for name, call := range map[string]func() error{
		"ListEnv":         func() error { _, err := pub.ListEnv(ctx, mgmtApp); return err },
		"SyncEnv":         func() error { return pub.SyncEnv(ctx, mgmtApp, []providers.EnvVar{{Name: "A"}}, nil) },
		"ListDeployments": func() error { _, err := pub.ListDeployments(ctx, mgmtApp, 5); return err },
		"PinCommit":       func() error { return pub.PinCommit(ctx, mgmtApp, "abc") },
	} {
		if providers.CodeOf(call()) != providers.CodeCredentialsInvalid {
			t.Fatalf("%s deve falhar com credencial inválida", name)
		}
	}
	srv.Close()
	if providers.CodeOf(pub.Restart(ctx, mgmtApp)) != providers.CodeUnreachable {
		t.Fatal("destino fora do ar deve ser unreachable")
	}
}
