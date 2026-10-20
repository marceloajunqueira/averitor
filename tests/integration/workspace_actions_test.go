package integration

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/publications"
	"github.com/averitor/averitor/internal/workspaces"
)

// localRuntime roda os comandos de ExecOutput de verdade, numa pasta de teste que faz as vezes de /home/averitor, para
// exercitar o git e o início da prévia sem um Docker.
type localRuntime struct {
	*fakeDocker
	home string
	// listing simula /proc/net/tcp do ambiente (vazio por padrão: o computador do teste tem portas que não são do app).
	listing string
	// onlyPorts (opcional) usa o /proc/net/tcp de verdade, mas só com as linhas dessas portas.
	onlyPorts []int
	// realForward roda de verdade o encaminhador da prévia; sem isso o comando só é anotado em forwards.
	realForward bool
	forwards    []string
	// previewStarts anota (com recordStarts) os argumentos dos comandos que iniciam o app da prévia, sem executá-los.
	previewStarts [][]string
	recordStarts  bool
}

func (l *localRuntime) ExecOutput(ctx context.Context, appID, user string, cmd []string, stdin []byte) (string, error) {
	if strings.Contains(strings.Join(cmd, " "), "forward-") && !l.realForward {
		l.forwards = append(l.forwards, cmd[len(cmd)-3]+">"+cmd[len(cmd)-2])
		return "", nil
	}
	if l.recordStarts && strings.Contains(strings.Join(cmd, " "), "preview.log") {
		l.previewStarts = append(l.previewStarts, cmd)
		return "", nil
	}
	// o comando que inicia a prévia também cita /proc/net/tcp (libera a porta), mas esse deve rodar de verdade
	if strings.Contains(strings.Join(cmd, " "), "/proc/net/tcp") && !strings.Contains(strings.Join(cmd, " "), "preview.log") {
		hint, _ := os.ReadFile(filepath.Join(l.home, "orcamento", ".averitor", "preview.json"))
		listing := l.listing
		if len(l.onlyPorts) > 0 {
			listing = ""
			for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
				raw, _ := os.ReadFile(f)
				for _, line := range strings.Split(string(raw), "\n") {
					for _, p := range l.onlyPorts {
						if strings.Contains(line, fmt.Sprintf(":%04X ", p)) {
							listing += line + "\n"
						}
					}
				}
			}
		}
		return listing + "---averitor---\n" + string(hint), nil
	}
	args := make([]string, len(cmd))
	for i, a := range cmd {
		args[i] = strings.ReplaceAll(a, "/home/averitor", l.home)
	}
	c := exec.CommandContext(ctx, args[0], args[1:]...)
	c.Env = append(os.Environ(), "HOME="+l.home, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Maria", "GIT_AUTHOR_EMAIL=maria@acme.com", "GIT_COMMITTER_NAME=Maria", "GIT_COMMITTER_EMAIL=maria@acme.com")
	if len(stdin) > 0 {
		c.Stdin = strings.NewReader(string(stdin))
	}
	var out, errb strings.Builder
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		code := -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		return out.String(), fmt.Errorf("comando terminou com código %d: %s", code, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func sh(t *testing.T, dir string, name string, args ...string) string {
	t.Helper()
	c := exec.Command(name, args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Ana", "GIT_AUTHOR_EMAIL=ana@acme.com", "GIT_COMMITTER_NAME=Ana", "GIT_COMMITTER_EMAIL=ana@acme.com")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type actionsEnv struct {
	*wsEnv
	home, origin, work string
}

func newActionsEnv(t *testing.T) *actionsEnv { return newActionsEnvFor(t, "") }

// newActionsEnvFor monta o ambiente com o agente pedido (vazio = o padrão da Receita de teste).
func newActionsEnvFor(t *testing.T, agent string) *actionsEnv {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git não instalado")
	}
	e := &actionsEnv{wsEnv: newWSEnv(t)}
	if agent != "" {
		e.useAgent(t, agent)
	}
	root := t.TempDir()
	e.home, e.origin, e.work = filepath.Join(root, "home"), filepath.Join(root, "origin.git"), filepath.Join(root, "home", "orcamento")
	sh(t, root, "git", "init", "-q", "--bare", "-b", "main", e.origin)
	seed := filepath.Join(root, "seed")
	sh(t, root, "git", "clone", "-q", e.origin, seed)
	write(t, filepath.Join(seed, "app.py"), "print('oi')\n")
	write(t, filepath.Join(seed, "velho.txt"), "velho\n")
	sh(t, seed, "git", "add", "-A")
	sh(t, seed, "git", "commit", "-q", "-m", "inicial")
	sh(t, seed, "git", "push", "-q", "origin", "HEAD:main")
	sh(t, root, "git", "clone", "-q", e.origin, e.work)
	write(t, filepath.Join(e.work, ".git", "info", "exclude"), "AGENTS.md\n")
	write(t, filepath.Join(e.work, "AGENTS.md"), "regras\n")
	e.svc.Runtime = &localRuntime{fakeDocker: e.dock, home: e.home}
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *actionsEnv) read(t *testing.T, rel string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(e.home, rel))
	return string(b)
}

func TestChangesListsFilesAgainstOriginMain(t *testing.T) {
	e := newActionsEnv(t)
	got, err := e.svc.Changes(e.ctx, e.maria, e.app.ID)
	if err != nil || got.Count != 0 || got.Ahead != 0 || got.Notice != "" || got.Files == nil || got.Commits == nil || got.Loose {
		t.Fatalf("sem mudanças = %+v %v", got, err)
	}
	write(t, filepath.Join(e.work, "app.py"), "print('mudou')\n")
	write(t, filepath.Join(e.work, "novo.py"), "x = 1\n")
	if err := os.Remove(filepath.Join(e.work, "velho.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(e.home, ".averitor", "agent-notice.txt"), "state_reset\n")
	got, err = e.svc.Changes(e.ctx, e.maria, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	status := map[string]string{}
	for _, f := range got.Files {
		status[f.Path] = f.Status
	}
	want := map[string]string{"app.py": "modified", "novo.py": "added", "velho.txt": "deleted"}
	if len(status) != 3 || status["app.py"] != want["app.py"] || status["novo.py"] != want["novo.py"] || status["velho.txt"] != want["velho.txt"] || got.Count != 3 {
		t.Fatalf("arquivos = %v (o AGENTS.md não entra)", got.Files)
	}
	if got.Notice != "state_reset" {
		t.Fatalf("notice = %q", got.Notice)
	}
}

func TestChangesSummarizesTheAICommitsAndLooseChanges(t *testing.T) {
	e := newActionsEnv(t)
	write(t, filepath.Join(e.work, "filtro.py"), "x = 1\n")
	sh(t, e.work, "git", "add", "filtro.py")
	sh(t, e.work, "git", "commit", "-q", "-m", "Adiciona filtro por data")
	got, err := e.svc.Changes(e.ctx, e.maria, e.app.ID)
	if err != nil || got.Ahead != 1 || len(got.Commits) != 1 || got.Commits[0] != "Adiciona filtro por data" || got.Loose {
		t.Fatalf("só um commit da IA = %+v %v", got, err)
	}
	if got.Count != 1 || got.Files[0].Path != "filtro.py" {
		t.Fatalf("os arquivos dos commits da IA também aparecem: %+v", got.Files)
	}
	write(t, filepath.Join(e.work, "solto.py"), "y = 2\n")
	if got, _ = e.svc.Changes(e.ctx, e.maria, e.app.ID); !got.Loose || got.Ahead != 1 {
		t.Fatalf("com alteração solta = %+v", got)
	}
}

func TestSavePushesFastForwardAndRemembersTheResult(t *testing.T) {
	e := newActionsEnv(t)
	if res, err := e.svc.Save(e.ctx, e.maria, e.app.ID); err != nil || res.Result != workspaces.SaveNothing {
		t.Fatalf("sem mudanças = %+v %v", res, err)
	}
	write(t, filepath.Join(e.work, "novo.py"), "x = 1\n")
	res, err := e.svc.Save(e.ctx, e.maria, e.app.ID)
	if err != nil || res.Result != workspaces.SavePushed || res.Commit == "" {
		t.Fatalf("save = %+v %v", res, err)
	}
	if msg := sh(t, e.origin, "git", "log", "-1", "--format=%s", "main"); msg != "Alterações feitas no Averitor: 1 arquivo(s) (novos: 1, alterados: 0, removidos: 0)" {
		t.Errorf("mensagem do commit = %q", msg)
	}
	if body := sh(t, e.origin, "git", "log", "-1", "--format=%b", "main"); body != "A novo.py" {
		t.Errorf("corpo do commit = %q", body)
	}
	if !strings.HasPrefix(e.read(t, ".averitor/last-save.txt"), "pushed\n") {
		t.Errorf("last-save = %q", e.read(t, ".averitor/last-save.txt"))
	}
	var details string
	if err := e.d.Read.QueryRow(`SELECT details FROM audit_log WHERE action='workspace.save' ORDER BY ts DESC LIMIT 1`).Scan(&details); err != nil || !strings.Contains(details, `"result":"pushed"`) || strings.Contains(details, "novo.py") {
		t.Errorf("auditoria = %q %v (só contagem e resultado, sem conteúdo)", details, err)
	}
	if res, _ := e.svc.Save(e.ctx, e.maria, e.app.ID); res.Result != workspaces.SaveNothing {
		t.Errorf("segundo save = %+v", res)
	}
}

func TestSaveSendsTheCommitsTheAIMadeAndSummarizesThem(t *testing.T) {
	e := newActionsEnv(t)
	write(t, filepath.Join(e.work, "filtro.py"), "x = 1\n")
	sh(t, e.work, "git", "add", "filtro.py")
	sh(t, e.work, "git", "commit", "-q", "-m", "Adiciona filtro por data")
	write(t, filepath.Join(e.work, "relatorio.py"), "y = 2\n")
	sh(t, e.work, "git", "add", "relatorio.py")
	sh(t, e.work, "git", "commit", "-q", "-m", "Cria o relatório mensal")
	write(t, filepath.Join(e.work, "solto.py"), "z = 3\n") // o que a IA não commitou

	res, err := e.svc.Save(e.ctx, e.maria, e.app.ID)
	if err != nil || res.Result != workspaces.SavePushed || res.Commits != 3 {
		t.Fatalf("save = %+v %v", res, err)
	}
	if len(res.Summary) != 3 || res.Summary[1] != "Cria o relatório mensal" || res.Summary[2] != "Adiciona filtro por data" || !strings.HasPrefix(res.Summary[0], "Alterações feitas no Averitor: 1 arquivo(s)") {
		t.Errorf("resumo = %v", res.Summary)
	}
	if got := sh(t, e.origin, "git", "log", "--format=%s", "main"); !strings.Contains(got, "Adiciona filtro por data") || !strings.Contains(got, "Cria o relatório mensal") {
		t.Errorf("o repositório deveria ter o histórico da IA: %q", got)
	}
	var details string
	if err := e.d.Read.QueryRow(`SELECT details FROM audit_log WHERE action='workspace.save' ORDER BY ts DESC LIMIT 1`).Scan(&details); err != nil || !strings.Contains(details, `"commits":3`) || !strings.Contains(details, "Adiciona filtro por data") {
		t.Errorf("auditoria = %q %v", details, err)
	}
}

func TestSaveNeverMergesWhenOriginAdvanced(t *testing.T) {
	e := newActionsEnv(t)
	other := filepath.Join(t.TempDir(), "outro")
	sh(t, filepath.Dir(other), "git", "clone", "-q", e.origin, other)
	write(t, filepath.Join(other, "remoto.txt"), "do outro lado\n")
	sh(t, other, "git", "add", "-A")
	sh(t, other, "git", "commit", "-q", "-m", "remoto")
	sh(t, other, "git", "push", "-q", "origin", "HEAD:main")
	remoteHead := sh(t, e.origin, "git", "rev-parse", "main")

	write(t, filepath.Join(e.work, "meu.py"), "y = 2\n")
	res, err := e.svc.Save(e.ctx, e.maria, e.app.ID)
	if !errors.Is(err, workspaces.ErrRepoConflict) || res.Result != workspaces.SaveConflict {
		t.Fatalf("save = %+v %v", res, err)
	}
	if got := sh(t, e.origin, "git", "rev-parse", "main"); got != remoteHead {
		t.Error("o repositório não pode ser alterado no conflito")
	}
	if !strings.HasPrefix(sh(t, e.work, "git", "log", "-1", "--format=%s"), "Alterações feitas no Averitor: 1 arquivo(s)") {
		t.Error("o trabalho precisa ficar no commit local")
	}
	if _, err := os.Stat(filepath.Join(e.work, "remoto.txt")); err == nil {
		t.Error("não pode mesclar sozinho")
	}
	if !strings.HasPrefix(e.read(t, ".averitor/last-save.txt"), "conflict\n") {
		t.Errorf("last-save = %q", e.read(t, ".averitor/last-save.txt"))
	}
	if ch, _ := e.svc.Changes(e.ctx, e.maria, e.app.ID); ch.Ahead != 1 {
		t.Errorf("ahead = %d", ch.Ahead)
	}
}

func TestSaveReportsUnreachableRepository(t *testing.T) {
	e := newActionsEnv(t)
	sh(t, e.work, "git", "remote", "set-url", "origin", filepath.Join(e.home, "nao-existe.git"))
	write(t, filepath.Join(e.work, "meu.py"), "y = 2\n")
	res, err := e.svc.Save(e.ctx, e.maria, e.app.ID)
	if !errors.Is(err, workspaces.ErrRepoUnreachable) || res.Result != workspaces.SaveUnreachable {
		t.Fatalf("save = %+v %v", res, err)
	}
	if !strings.HasPrefix(e.read(t, ".averitor/last-save.txt"), "unreachable\n") {
		t.Errorf("last-save = %q", e.read(t, ".averitor/last-save.txt"))
	}
}

func TestEditorActionsNeedTheEditLock(t *testing.T) {
	e := newActionsEnv(t)
	var inUse *workspaces.ErrInUse
	if _, err := e.svc.Changes(e.ctx, e.joao, e.app.ID); !errors.As(err, &inUse) {
		t.Errorf("outra pessoa = %v", err)
	}
	if _, err := e.svc.Save(e.ctx, e.joao, e.app.ID); !errors.As(err, &inUse) {
		t.Errorf("save de outra pessoa = %v", err)
	}
	if _, err := e.svc.Preview(e.ctx, e.joao, e.app.ID, true); !errors.As(err, &inUse) {
		t.Errorf("prévia de outra pessoa = %v", err)
	}
	if _, err := e.svc.Changes(e.ctx, e.out, e.app.ID); !errors.Is(err, workspaces.ErrNoAccess) {
		t.Errorf("fora da área = %v", err)
	}
	if err := e.svc.Stop(e.ctx, e.org, "", e.app.ID, "teste"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Save(e.ctx, e.maria, e.app.ID); !errors.Is(err, workspaces.ErrNotRunning) {
		t.Errorf("ambiente parado = %v", err)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func (e *actionsEnv) setPreview(t *testing.T, cmd string, port int) {
	t.Helper()
	if _, err := e.d.Write.ExecContext(e.ctx, `UPDATE recipe_versions SET start_command=?, preview_port=? WHERE id=?`, cmd, port, e.app.RecipeVersionID); err != nil {
		t.Fatal(err)
	}
	e.svc.Addr = func(string) string { return "127.0.0.1:13337" }
}

func TestPreviewWithoutStartCommandIsUnconfigured(t *testing.T) {
	e := newActionsEnv(t)
	for _, start := range []bool{false, true} {
		if res, err := e.svc.Preview(e.ctx, e.maria, e.app.ID, start); err != nil || res.State != workspaces.PreviewUnconfigured {
			t.Fatalf("start=%v: %+v %v", start, res, err)
		}
	}
}

func TestPreviewStartsOnceAndReportsRunningQuickly(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 não instalado")
	}
	e := newActionsEnv(t)
	port := freePort(t)
	e.svc.Addr = func(string) string { return "127.0.0.1:0" } // o ambiente é esta máquina
	e.setPreview(t, "python3 -m http.server {{preview.port}} --bind 0.0.0.0", port)
	e.svc.Runtime.(*localRuntime).onlyPorts = []int{port}
	t.Cleanup(func() {
		if pid := strings.TrimSpace(e.read(t, ".averitor/preview.pid")); pid != "" {
			_ = exec.Command("kill", "--", "-"+pid).Run() // o grupo inteiro: o servidor é filho do sh
		}
	})
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, false); res.State != workspaces.PreviewStopped {
		t.Fatalf("só sondar não inicia: %+v", res)
	}
	res, err := e.svc.Preview(e.ctx, e.maria, e.app.ID, true)
	if err != nil || res.State != workspaces.PreviewStarting {
		t.Fatalf("iniciar = %+v %v", res, err)
	}
	pid := strings.TrimSpace(e.read(t, ".averitor/preview.pid"))
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, true); res.State == workspaces.PreviewFailed || pid != strings.TrimSpace(e.read(t, ".averitor/preview.pid")) {
		t.Fatalf("não pode iniciar uma segunda instância: %+v", res)
	}
	deadline := time.Now().Add(10 * time.Second) // SC-009
	for {
		res, _ = e.svc.Preview(e.ctx, e.maria, e.app.ID, false)
		if res.State == workspaces.PreviewRunning {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a prévia não abriu em 10 s: %+v", res)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if res.URL != "/w/orcamento/preview/" {
		t.Errorf("url = %q", res.URL)
	}
	// porta já aberta (por um clique anterior ou pela IA): não inicia de novo
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, true); res.State != workspaces.PreviewRunning || strings.TrimSpace(e.read(t, ".averitor/preview.pid")) != pid {
		t.Fatalf("porta aberta = %+v", res)
	}
}

func TestPreviewFailsAfterTheDeadline(t *testing.T) {
	e := newActionsEnv(t)
	e.setPreview(t, "exit 1", freePort(t))
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, true); res.State != workspaces.PreviewStarting {
		t.Fatalf("iniciar = %+v", res)
	}
	e.advance(61 * time.Second)
	if res, _ := e.svc.Preview(e.ctx, e.maria, e.app.ID, false); res.State != workspaces.PreviewFailed {
		t.Fatalf("depois do prazo = %+v", res)
	}
}

func TestPublicationErrorFileFollowsTheLastPublication(t *testing.T) {
	e := newActionsEnv(t)
	e.svc.SyncPublicationError(e.ctx, e.app.ID, true, "building", "ModuleNotFoundError: x\n")
	got := e.read(t, ".averitor/last-publication-error.txt")
	if !strings.Contains(got, "failed_stage=building") || !strings.Contains(got, "ModuleNotFoundError") {
		t.Fatalf("arquivo = %q", got)
	}
	e.svc.SyncPublicationError(e.ctx, e.app.ID, false, "", "")
	if _, err := os.Stat(filepath.Join(e.home, ".averitor", "last-publication-error.txt")); !os.IsNotExist(err) {
		t.Error("publicação que deu certo apaga o arquivo")
	}
}

func TestPublicationStateFallsBackToTheAppStatus(t *testing.T) {
	e := newActionsEnv(t)
	if _, err := e.svc.PublicationState(e.ctx, e.maria, e.app.ID); err == nil {
		t.Fatal("sem publicação deveria ser 404")
	}
	if err := e.apps.SetPublication(e.ctx, e.app.ID, "success"); err != nil {
		t.Fatal(err)
	}
	if st, err := e.svc.PublicationState(e.ctx, e.maria, e.app.ID); err != nil || st.State != "live" {
		t.Fatalf("estado = %+v %v", st, err)
	}
}

// A barra do editor compara o id para não confundir a publicação anterior com a aberta pelo envio.
func TestPublicationStateCarriesThePublicationID(t *testing.T) {
	e := newActionsEnv(t)
	repo := publications.NewRepo(e.d)
	e.svc.Publications = repo
	p := &publications.Publication{OrgID: e.org, AppID: e.app.ID, Source: publications.SourcePush, CommitSHA: "abc1234"}
	if err := repo.Create(e.ctx, p, true); err != nil {
		t.Fatal(err)
	}
	st, err := e.svc.PublicationState(e.ctx, e.maria, e.app.ID)
	if err != nil || st.State != "queued" || st.ID != p.ID {
		t.Fatalf("estado = %+v %v", st, err)
	}
}
