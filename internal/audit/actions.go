package audit

// Ações de auditoria dos agentes de código de conversa e do idioma do sistema (spec 003). O nome é o domínio, um ponto e o
// evento, como nas demais ações (repo.push, workspace.stop...).
const (
	ActionSettingsLanguage = "settings.language" // idioma do sistema trocado: from, to
	ActionWorkspaceSave    = "workspace.save"    // "Publicar alterações": files, result e, se enviou, commits e summary (assuntos)
	ActionWorkspacePreview = "workspace.preview" // "Pré-visualizar": result (started, restarted, already_running, unconfigured, failed)
	ActionWorkspaceEnv     = "workspace.env"     // variáveis do ambiente local trocadas: names (sem os valores)
	ActionAgentChanges     = "agent.changes"     // arquivos alterados no ambiente (caminhos, sem conteúdo)
	ActionAgentAction      = "agent.action"      // comando executado pela IA (já sem segredos), quando o agente permite captura
)
