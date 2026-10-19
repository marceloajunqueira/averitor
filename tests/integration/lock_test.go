package integration

import (
	"errors"
	"github.com/averitor/averitor/internal/config"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/aikeys"
	"github.com/averitor/averitor/internal/alerts"
	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/workspaces"
)

func TestLockAcquireInUseAndSameUserReopen(t *testing.T) {
	e := newWSEnv(t)
	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil || !res.Started || res.URL != "/w/orcamento/" || res.WindowID == "" {
		t.Fatalf("Maria abre: %+v %v", res, err)
	}
	if ws := e.state(t); ws.State != apps.StateRunning || ws.ContainerID != "ctr-"+e.app.ID || ws.NetworkName == "" {
		t.Fatalf("workspace = %+v", ws)
	}

	_, err = e.svc.Open(e.ctx, e.joao, e.app.ID)
	var inUse *workspaces.ErrInUse
	if !errors.As(err, &inUse) || inUse.Holder.Name != "Maria Silva" || inUse.Holder.Since.IsZero() {
		t.Fatalf("João deve ver 'em uso por Maria': %v", err)
	}
	var coded apierr.Coded
	if !errors.As(err, &coded) || coded.APIError().Code != "workspace.in_use" || coded.APIError().Params["user"] != "Maria Silva" {
		t.Fatalf("código da API: %v", err)
	}

	again, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil || again.Started {
		t.Fatalf("Maria reabre sem religar: %+v %v", again, err)
	}
}

func TestLockGraceAfterClosingWindow(t *testing.T) {
	e := newWSEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err := e.win.Close(e.ctx, res.WindowID, e.maria.ID, workspaces.ReasonUser); err != nil {
		t.Fatal(err)
	}

	// dentro da carência (5 min) só a mesma pessoa reabre
	e.advance(4 * time.Minute)
	var inUse *workspaces.ErrInUse
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); !errors.As(err, &inUse) || inUse.Holder.GraceUntil.IsZero() {
		t.Fatalf("durante a carência João não entra: %v", err)
	}
	back, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatalf("Maria volta na carência: %v", err)
	}
	// a volta da Maria cancela a carência: mesmo depois de outros 10 min com a janela aberta, o bloqueio continua dela
	e.advance(10 * time.Minute)
	e.heartbeatAll()
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h == nil || h.UserID != e.maria.ID || !h.GraceUntil.IsZero() {
		t.Fatalf("bloqueio deveria seguir com a Maria: %+v", h)
	}
	_ = e.win.Close(e.ctx, back.WindowID, e.maria.ID, workspaces.ReasonUser)

	// depois que a carência vence, outra pessoa entra
	e.advance(6 * time.Minute)
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatalf("carência vencida: João deveria entrar: %v", err)
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h.UserID != e.joao.ID {
		t.Fatalf("detentor = %+v", h)
	}
}

func TestLockGraceUsesConfiguredMinutes(t *testing.T) {
	e := newWSEnv(t)
	cur, _ := e.set.Get(e.ctx, e.org)
	_, _ = e.set.Save(e.ctx, e.org, settingsUpdateWith(cur, func(s *settingsT) { s.GraceMinutes = 1 }))
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	_ = e.win.Close(e.ctx, res.WindowID, e.maria.ID, workspaces.ReasonUser)
	e.advance(90 * time.Second)
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatalf("carência de 1 min já venceu: %v", err)
	}
}

func TestManualReleaseFreesLockAndNotifiesHolder(t *testing.T) {
	e := newWSEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err := e.svc.ReleaseLock(e.ctx, e.org, e.admin.ID, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.win.Heartbeat(e.ctx, res.WindowID, e.maria.ID, false); st.Open {
		t.Fatal("a janela do detentor deve ser encerrada na liberação")
	}
	if _, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatalf("depois da liberação João entra: %v", err)
	}
}

func TestOpenRequiresAreaMembershipAndReadyWorkspace(t *testing.T) {
	e := newWSEnv(t)
	if _, err := e.svc.Open(e.ctx, e.out, e.app.ID); !errors.Is(err, workspaces.ErrNoAccess) {
		t.Fatalf("fora da área: %v", err)
	}
	if len(e.dock.started) != 0 {
		t.Fatal("nada deve ser ligado para quem não tem acesso")
	}
	if _, err := e.svc.Open(e.ctx, e.admin, e.app.ID); err != nil {
		t.Fatalf("admin abre qualquer app: %v", err)
	}
	if err := e.apps.SetWorkspaceRuntime(e.ctx, e.ws.ID, apps.StatePreparing, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.admin, e.app.ID); !errors.Is(err, workspaces.ErrNotReady) {
		t.Fatalf("preparando: %v", err)
	}
}

func TestCapacityFullRaisesAlert(t *testing.T) {
	e := newWSEnv(t)
	cur, _ := e.set.Get(e.ctx, e.org)
	_, _ = e.set.Save(e.ctx, e.org, settingsUpdateWith(cur, func(s *settingsT) { s.MaxRunning = 1 }))
	// outro app já ocupa a única vaga
	other := &apps.App{OrgID: e.org, AreaID: e.area.ID, RecipeID: e.app.RecipeID, RecipeVersionID: e.app.RecipeVersionID, Name: "outro"}
	_ = e.apps.Create(e.ctx, other)
	ows := &apps.Workspace{OrgID: e.org, AppID: other.ID, DataPath: "/x", State: apps.StateRunning}
	_ = e.apps.CreateWorkspace(e.ctx, ows)

	_, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	var coded apierr.Coded
	if !errors.Is(err, workspaces.ErrCapacityFull) || !errors.As(err, &coded) || coded.APIError().Code != "capacity.full" {
		t.Fatalf("err = %v", err)
	}
	list, _ := e.al.List(e.ctx, e.org, true, 5)
	if len(list) != 1 || list[0].Kind != alerts.KindCapacityFull {
		t.Fatalf("alertas = %+v", list)
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h != nil {
		t.Fatal("sem capacidade, ninguém deve ficar com o bloqueio")
	}
	// a capacidade só vale para ligar: abrir um ambiente já ligado continua permitido
	_ = e.apps.SetWorkspaceRuntime(e.ctx, ows.ID, apps.StateStopped, "", "")
	_ = e.apps.SetWorkspaceRuntime(e.ctx, e.ws.ID, apps.StateRunning, "c", "n")
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatalf("ambiente já ligado: %v", err)
	}
}

func TestStopKeepsDirectoryReleasesLockAndCleansSecrets(t *testing.T) {
	e := newWSEnv(t)
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	run := e.dock.LocalRunDir(e.app.ID)
	if _, err := os.Stat(filepath.Join(run, "zoo-settings.json")); err != nil {
		t.Fatalf("configuração do Zoo Code não foi gravada: %v", err)
	}
	if err := e.svc.Stop(e.ctx, e.org, e.admin.ID, e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if ws := e.state(t); ws.State != apps.StateStopped || ws.ContainerID != "" || ws.NetworkName != "" || ws.TTLStartedAt != "" {
		t.Fatalf("depois de parar: %+v", ws)
	}
	if _, err := os.Stat(run); !os.IsNotExist(err) {
		t.Fatal("os arquivos temporários (chaves) devem ser apagados ao parar")
	}
	if st, _ := e.win.Heartbeat(e.ctx, res.WindowID, e.maria.ID, false); st.Open || st.Reason != workspaces.ReasonStopped {
		t.Fatalf("janela após parar: %+v", st)
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h != nil {
		t.Fatal("o bloqueio deve ser liberado ao parar")
	}
	// parar de novo é inofensivo, e abrir religa
	if err := e.svc.Stop(e.ctx, e.org, e.admin.ID, e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if r2, err := e.svc.Open(e.ctx, e.joao, e.app.ID); err != nil || !r2.Started {
		t.Fatalf("religar: %+v %v", r2, err)
	}
}

func TestStartMountsAndEnvironment(t *testing.T) {
	e := newWSEnv(t)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	spec := e.dock.started[e.app.ID]
	if spec.Image != config.DefaultWorkspaceImage || spec.MemoryB != 512<<20 || spec.NanoCPUs != 500_000_000 {
		t.Fatalf("limites da Receita: %+v", spec)
	}
	envs := map[string]string{}
	for _, kv := range spec.Env {
		for i := range kv {
			if kv[i] == '=' {
				envs[kv[:i]] = kv[i+1:]
				break
			}
		}
		if contains([]string{kv}, "sk-super-secreta") || contains([]string{kv}, "PRIVATE KEY") {
			t.Fatalf("segredo em variável de ambiente: %q", kv)
		}
	}
	if envs["AVERITOR_APP"] != "orcamento" || envs["AVERITOR_REPO_URL"] != "ssh://git@gitea/financeiro/orcamento.git" || envs["AVERITOR_LOCALE"] != "pt-BR" || envs["AVERITOR_EDITOR_CONFIG"] == "" {
		t.Fatalf("env = %v", envs)
	}
	targets := map[string]string{}
	for _, m := range spec.Mounts {
		targets[m.ContainerPath] = m.HostPath
	}
	for _, want := range []string{"/home/averitor/orcamento/AGENTS.md", "/run/averitor/zoo-settings.json", "/run/averitor/deploy-key"} {
		if targets[want] == "" {
			t.Errorf("montagem %s ausente: %v", want, targets)
		}
	}
	dir := e.dock.LocalRunDir(e.app.ID)
	if fi, _ := os.Stat(dir); fi == nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("a pasta temporária deve ser 0700: %v", fi)
	}
	agents, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	// o texto da Receita vem primeiro; a regra de testes com cenários reais vai em todo AGENTS.md (Zoo Code não tem o apêndice)
	if !strings.HasPrefix(string(agents), "# regras\nsiga o AGENTS\n\n## Testes com cenários reais (sempre)") || !strings.Contains(string(agents), "Chromium") ||
		strings.Contains(string(agents), "Instruções adicionais da plataforma") {
		t.Fatalf("AGENTS.md = %q", agents)
	}
	zoo, _ := os.ReadFile(filepath.Join(dir, "zoo-settings.json"))
	if !contains([]string{string(zoo)}, "sk-super-secreta") || !contains([]string{string(zoo)}, `"openAiModelId": "m"`) {
		t.Fatalf("zoo-settings = %s", zoo)
	}
	if !contains(e.dock.execs, "name=Maria Silva\nemail=maria@acme.com") {
		t.Fatalf("identidade = %q", e.dock.execs)
	}
}

func TestAppAIKeyIsResolvedOnEveryStartSoRegistryChangesReachAllApps(t *testing.T) {
	e := newWSEnv(t)
	zoo := func() string {
		b, _ := os.ReadFile(filepath.Join(e.dock.LocalRunDir(e.app.ID), "zoo-settings.json"))
		return string(b)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if z := zoo(); !contains([]string{z}, "sk-super-secreta") || !contains([]string{z}, `"openAiModelId": "m"`) {
		t.Fatalf("zoo = %s", z)
	}
	if err := e.svc.Stop(e.ctx, e.org, e.admin.ID, e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}

	// alterar o cadastro vale na próxima ligação, sem mexer no app
	if _, err := e.ai.Update(e.ctx, e.org, e.aiKey.ID, aikeys.Input{
		Name: "Principal", AI: aikeys.AI{BaseURL: "https://llm.acme.com/v1", Model: "novo"}, APIKey: "sk-trocada",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if z := zoo(); !contains([]string{z}, "sk-trocada") || !contains([]string{z}, `"openAiModelId": "novo"`) || contains([]string{z}, "sk-super-secreta") {
		t.Fatalf("zoo depois da troca = %s", z)
	}
	if err := e.svc.Stop(e.ctx, e.org, e.admin.ID, e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}

	// app sem chave escolhida: o ambiente liga sem a configuração da IA
	if err := e.apps.SetAIKey(e.ctx, e.app.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.dock.LocalRunDir(e.app.ID), "zoo-settings.json")); !os.IsNotExist(err) {
		t.Fatalf("sem chave não deve haver zoo-settings: %v", err)
	}
}

func TestRecipeAgentDecidesWhetherZooIsConfiguredAndAcceptsACustomTemplate(t *testing.T) {
	e := newWSEnv(t)
	agentEnv := func() string {
		for _, kv := range e.dock.started[e.app.ID].Env {
			if strings.HasPrefix(kv, "AVERITOR_AGENT=") {
				return strings.TrimPrefix(kv, "AVERITOR_AGENT=")
			}
		}
		return ""
	}
	use := func(cfg string) {
		t.Helper()
		if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET editor_config=? WHERE id=?`, cfg, e.app.RecipeVersionID); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
			t.Fatal(err)
		}
	}
	zooFile := filepath.Join(e.dock.LocalRunDir(e.app.ID), "zoo-settings.json")

	use(`{"agent":"zoo-code","zoo":{"globalSettings":{"language":"en"},"profile":{"key":"{{ai.apiKey}}"}}}`)
	b, _ := os.ReadFile(zooFile)
	if agentEnv() != "zoo-code" || !strings.Contains(string(b), `"language": "en"`) || !strings.Contains(string(b), "sk-super-secreta") {
		t.Fatalf("modelo personalizado do Zoo Code: agent=%q %s", agentEnv(), b)
	}
	if err := e.svc.Stop(e.ctx, e.org, e.admin.ID, e.app.ID, "manual"); err != nil {
		t.Fatal(err)
	}

	use(`{"agent":"github-copilot"}`)
	if _, err := os.Stat(zooFile); !os.IsNotExist(err) || agentEnv() != "github-copilot" {
		t.Fatalf("com o Copilot não há configuração do Zoo Code: err=%v agent=%q", err, agentEnv())
	}
}

func TestEnvironmentUsesTheInstallationDefaultImageWhenTheRecipeHasNone(t *testing.T) {
	e := newWSEnv(t)
	e.svc.DefaultImage = "ghcr.io/acme/averitor-workspace:latest"
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if got := e.dock.started[e.app.ID].Image; got != "ghcr.io/acme/averitor-workspace:latest" {
		t.Fatalf("imagem = %q", got)
	}
}

func TestLockHolderAtToleratesWebhookDelay(t *testing.T) {
	e := newWSEnv(t)
	slack := 10 * time.Minute
	pushedAt := e.clock()
	if h, err := e.lock.HolderAt(e.ctx, e.ws.ID, pushedAt, slack); err != nil || h != nil {
		t.Fatalf("sem bloqueio ninguém detinha o editor: %v %v", h, err)
	}
	res, err := e.svc.Open(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.advance(time.Minute)
	if h, err := e.lock.HolderAt(e.ctx, e.ws.ID, e.clock(), slack); err != nil || h == nil || h.UserID != e.maria.ID {
		t.Fatalf("Maria detém o editor: %v %v", h, err)
	}
	if h, _ := e.lock.HolderAt(e.ctx, e.ws.ID, pushedAt.Add(-time.Hour), slack); h != nil {
		t.Fatal("antes de o bloqueio começar ninguém o detinha")
	}
	// Maria fecha a janela logo depois do envio: o aviso de push ainda a identifica
	if err := e.win.Close(e.ctx, res.WindowID, e.maria.ID, workspaces.ReasonUser); err != nil {
		t.Fatal(err)
	}
	e.advance(6 * time.Minute) // carência de 5 min vencida; o webhook chega com atraso
	if h, _ := e.lock.HolderAt(e.ctx, e.ws.ID, e.clock().Add(-7*time.Minute), slack); h == nil || h.UserID != e.maria.ID {
		t.Fatalf("o envio feito durante a sessão continua dela: %v", h)
	}
	if h, _ := e.lock.HolderAt(e.ctx, e.ws.ID, e.clock().Add(time.Hour), slack); h != nil {
		t.Fatalf("muito depois do fim da carência ninguém detém: %v", h)
	}
}
