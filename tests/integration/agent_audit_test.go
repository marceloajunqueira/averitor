package integration

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/audit"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/workspaces"
)

func (e *actionsEnv) auditDetails(t *testing.T, action string) []string {
	t.Helper()
	rows, err := e.d.Read.Query(`SELECT COALESCE(details, ''), COALESCE(actor_user_id, '') FROM audit_log WHERE action=? ORDER BY ts, id`, action)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d, actor string
		_ = rows.Scan(&d, &actor)
		out = append(out, d+"|"+actor)
	}
	return out
}

func TestSaveAuditsChangedFilesAndCommandsWithoutSecrets(t *testing.T) {
	e := newActionsEnvFor(t, recipes.AgentOpenCode)
	write(t, filepath.Join(e.work, "novo.py"), "SENHA_NO_ARQUIVO = 'conteudo-nao-pode-aparecer'\n")
	write(t, filepath.Join(e.home, ".averitor", "agent-actions.jsonl"),
		`{"ts":"2026-01-10T09:00:00Z","tool":"bash","command":"pip install streamlit"}`+"\n"+
			`{"ts":"2026-01-10T09:01:00Z","tool":"bash","command":"curl -H 'Authorization: Bearer abc123def456' https://api.exemplo.com"}`+"\n"+
			`{"ts":"2026-01-10T09:02:00Z","tool":"bash","command":"echo sk-super-secreta && export API_TOKEN=xyz-12345"}`+"\n"+
			`linha quebrada`+"\n")
	if _, err := e.svc.Save(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}

	changes := e.auditDetails(t, audit.ActionAgentChanges)
	if len(changes) != 1 || !strings.Contains(changes[0], `"agent":"opencode"`) || !strings.Contains(changes[0], "novo.py") || !strings.Contains(changes[0], `"count":`) {
		t.Fatalf("agent.changes = %v", changes)
	}
	if strings.Contains(changes[0], "conteudo-nao-pode-aparecer") || !strings.HasSuffix(changes[0], "|"+e.maria.ID) {
		t.Fatalf("agent.changes não pode ter conteúdo e precisa registrar a pessoa: %s", changes[0])
	}
	actions := e.auditDetails(t, audit.ActionAgentAction)
	if len(actions) != 3 {
		t.Fatalf("agent.action = %d linhas: %v", len(actions), actions)
	}
	all := strings.Join(actions, "\n")
	for _, secret := range []string{"sk-super-secreta", "abc123def456", "xyz-12345"} {
		if strings.Contains(all, secret) {
			t.Errorf("o segredo %q apareceu na auditoria: %s", secret, all)
		}
	}
	if !strings.Contains(all, "pip install streamlit") {
		t.Errorf("o comando comum precisa ser registrado: %s", all)
	}
	// o arquivo é esvaziado: salvar de novo não repete os comandos
	write(t, filepath.Join(e.work, "outro.py"), "x = 1\n")
	if _, err := e.svc.Save(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(e.auditDetails(t, audit.ActionAgentAction)); n != 3 {
		t.Errorf("os comandos não podem ser registrados duas vezes: %d", n)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".averitor", "agent-actions.jsonl")); err == nil {
		t.Error("o arquivo de comandos deve ser esvaziado")
	}
}

func TestClosingTheLastWindowAuditsTheAgentActivity(t *testing.T) {
	e := newActionsEnvFor(t, recipes.AgentOpenCode)
	e.win.OnLastClosed = e.svc.OnLastWindowClosed
	write(t, filepath.Join(e.work, "novo.py"), "x = 1\n")
	write(t, filepath.Join(e.home, ".averitor", "agent-actions.jsonl"), `{"ts":"2026-01-10T09:00:00Z","tool":"bash","command":"ls"}`+"\n")
	if err := e.win.CloseAll(e.ctx, e.ws.ID, "", workspaces.ReasonUser); err != nil {
		t.Fatal(err)
	}
	if got := e.auditDetails(t, audit.ActionAgentChanges); len(got) != 1 || !strings.Contains(got[0], "novo.py") {
		t.Fatalf("agent.changes = %v", got)
	}
	if got := e.auditDetails(t, audit.ActionAgentAction); len(got) != 1 || !strings.Contains(got[0], `"command":"ls"`) {
		t.Fatalf("agent.action = %v", got)
	}
}

func TestIDEAgentsDoNotAuditAgentActivity(t *testing.T) {
	e := newActionsEnv(t)
	write(t, filepath.Join(e.work, "novo.py"), "x = 1\n")
	if _, err := e.svc.Save(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.auditDetails(t, audit.ActionAgentChanges)) != 0 {
		t.Fatal("agentes com code-server seguem como antes")
	}
}

// Uma janela de prévia parada não impede o desligamento por inatividade; requisições à prévia contam como atividade.
func TestPreviewTrafficKeepsTheWorkspaceActiveButTheWindowDoesNotCount(t *testing.T) {
	e := newPreviewEnv(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("app")) })
	e.px.Now = e.clock
	// a prévia não abre window_sessions: só a janela do editor conta
	before, _ := e.win.OpenCount(e.ctx, e.ws.ID)
	if rr := e.do(e.maria, "GET", "/w/orcamento/preview/", ""); rr.Code != http.StatusOK {
		t.Fatalf("prévia = %d", rr.Code)
	}
	if after, _ := e.win.OpenCount(e.ctx, e.ws.ID); after != before {
		t.Fatalf("a prévia não pode abrir janela: %d -> %d", before, after)
	}
	ed := e.state(t)
	_ = ed
	res, _ := e.svc.Open(e.ctx, e.maria, e.app.ID)
	window := res.WindowID
	// tráfego na prévia a cada 15 min mantém a janela do editor ativa por mais de uma hora
	for i := 0; i < 6; i++ {
		e.advance(15 * time.Minute)
		_, _ = e.win.Heartbeat(e.ctx, window, e.maria.ID, false)
		_ = e.do(e.maria, "GET", "/w/orcamento/preview/dados", "")
	}
	_ = e.win.Sweep(e.ctx)
	if st, _ := e.win.Heartbeat(e.ctx, window, e.maria.ID, false); !st.Open {
		t.Fatalf("o uso da prévia conta como atividade: %+v", st)
	}
	// sem mais tráfego, a janela parada fecha por inatividade
	for i := 0; i < 5; i++ {
		e.advance(15 * time.Minute)
		_, _ = e.win.Heartbeat(e.ctx, window, e.maria.ID, false)
	}
	_ = e.win.Sweep(e.ctx)
	if st, _ := e.win.Heartbeat(e.ctx, window, e.maria.ID, false); st.Open || st.Reason != workspaces.ReasonIdle {
		t.Fatalf("janela parada: %+v", st)
	}
	if e.state(t).TTLStartedAt == "" {
		t.Fatal("sem janelas abertas o TTL começa, mesmo com a página da prévia aberta no navegador")
	}
}
