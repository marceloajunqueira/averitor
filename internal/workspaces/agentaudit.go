package workspaces

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/audit"
	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/recipes"
)

const (
	actionsFile      = craftHome + "/.craftero/agent-actions.jsonl"
	actionsFlushFile = craftHome + "/.craftero/agent-actions.flush"
	maxActionsFlush  = 200
	maxCommandLen    = 500
	maxChangesPaths  = 50
)

// agentSpecOf devolve o agente da versão da Receita do app, se for um agente de conversa.
func (s *Service) chatAgentOf(ctx context.Context, app *apps.App) (recipes.AgentSpec, bool) {
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return recipes.AgentSpec{}, false
	}
	cfg, err := recipes.ParseEditorConfig(ver.EditorConfig)
	if err != nil {
		return recipes.AgentSpec{}, false
	}
	spec, ok := recipes.Agent(cfg.Agent)
	return spec, ok && spec.IsChat()
}

// recordAgentActivity audita, ao salvar e ao fechar a última janela, o que a IA de um agente de conversa fez: os caminhos
// dos arquivos alterados (sem conteúdo) e, quando o agente permite, os comandos executados, já sem segredos. A conversa
// nunca é lida.
func (s *Service) recordAgentActivity(ctx context.Context, orgID, actorID string, app *apps.App, ch *Changes) {
	spec, ok := s.chatAgentOf(ctx, app)
	if !ok {
		return
	}
	if ch == nil {
		ch = s.changedFiles(ctx, app)
	}
	s.record(ctx, orgID, actorID, audit.ActionAgentChanges, app.ID, map[string]any{
		"agent": spec.ID, "count": ch.Count, "files": pathsOf(ch.Files, maxChangesPaths),
	})
	if spec.ActionAudit == recipes.ActionAuditFull {
		s.flushAgentActions(ctx, orgID, actorID, app, spec.ID)
	}
}

// flushAgentActions lê e esvazia ~/.craftero/agent-actions.jsonl (o plugin do agente grava um comando por linha) e grava um
// agent.action por comando, depois de tirar o valor da chave de IA e os padrões comuns de segredo.
func (s *Service) flushAgentActions(ctx context.Context, orgID, actorID string, app *apps.App, agent string) {
	// o arquivo é renomeado antes de ser lido: comandos que chegam durante a leitura vão para o arquivo novo
	if _, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"mv", "-f", actionsFile, actionsFlushFile}, nil); err != nil {
		return
	}
	raw, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"cat", actionsFlushFile}, nil)
	_, _ = s.Runtime.ExecOutput(ctx, app.ID, "", []string{"rm", "-f", actionsFlushFile}, nil)
	if err != nil {
		return
	}
	var secrets []string
	if _, key, has, err := s.agentKey(ctx, orgID, app); err == nil && has && key != "" {
		secrets = append(secrets, key)
	}
	n := 0
	for _, line := range strings.Split(raw, "\n") {
		var e struct {
			TS      string `json:"ts"`
			Tool    string `json:"tool"`
			Command string `json:"command"`
		}
		if strings.TrimSpace(line) == "" || json.Unmarshal([]byte(line), &e) != nil || e.Command == "" {
			continue
		}
		if n++; n > maxActionsFlush {
			continue
		}
		s.record(ctx, orgID, actorID, audit.ActionAgentAction, app.ID, map[string]any{
			"agent": agent, "tool": e.Tool, "at": e.TS, "command": maskCommand(e.Command, secrets),
		})
	}
	if n > maxActionsFlush {
		s.record(ctx, orgID, actorID, audit.ActionAgentAction, app.ID, map[string]any{"agent": agent, "omitted": n - maxActionsFlush})
	}
}

// maskCommand esconde o valor das chaves informadas e os padrões comuns de segredo (Authorization, token, Bearer...).
func maskCommand(cmd string, secrets []string) string {
	for _, sec := range secrets {
		if sec != "" {
			cmd = strings.ReplaceAll(cmd, sec, "***")
		}
	}
	cmd = providers.Redact(cmd)
	if r := []rune(cmd); len(r) > maxCommandLen {
		cmd = string(r[:maxCommandLen]) + "…"
	}
	return cmd
}

// OnLastWindowClosed roda quando a última janela do ambiente fecha (Windows.OnLastClosed): audita o que a IA fez.
func (s *Service) OnLastWindowClosed(ctx context.Context, wsID string) {
	var orgID, appID string
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT org_id, app_id FROM workspaces WHERE id=?`, wsID).Scan(&orgID, &appID); err != nil {
		return
	}
	app, err := s.Apps.Get(ctx, orgID, appID)
	if err != nil {
		return
	}
	ws, err := s.Apps.WorkspaceByApp(ctx, appID)
	if err != nil || ws.State != apps.StateRunning {
		return // ambiente desligado: não há como ler o arquivo do ambiente
	}
	actor := ""
	if h, err := s.Lock.Current(ctx, wsID); err == nil && h != nil {
		actor = h.UserID
	}
	s.recordAgentActivity(ctx, orgID, actor, app, nil)
}
