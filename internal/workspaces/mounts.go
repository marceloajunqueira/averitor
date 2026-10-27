package workspaces

import (
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/runtime/docker"
)

// Caminhos dentro do contêiner.
const (
	ZooSettingsPath = "/run/averitor/zoo-settings.json"
	DeployKeyPath   = "/run/averitor/deploy-key"
)

// PrepareFiles monta os arquivos entregues ao ambiente (o runtime do host os grava e monta somente leitura):
//   - AGENTS.md da Receita em /home/averitor/{app}/AGENTS.md (reaplicado a cada start, nunca commitado);
//   - configuração do Zoo Code (com a chave de IA) em /run/averitor/zoo-settings.json;
//   - arquivos do agente de conversa (opencode.json, ai-key) em /run/averitor/;
//   - chave de implantação de escrita em /run/averitor/deploy-key.
//
// agentsMD é o texto final do AGENTS.md (a Receita, mais o apêndice da plataforma nos agentes de conversa).
func PrepareFiles(app *apps.App, agentsMD string, zoo []byte, agentFiles []AgentFile, deployKeyPEM string) []docker.File {
	var files []docker.File
	if agentsMD != "" {
		files = append(files, docker.File{Name: "AGENTS.md", Data: []byte(agentsMD), Mode: 0o644, ContainerPath: "/home/averitor/" + app.Name + "/AGENTS.md"})
	}
	if len(zoo) > 0 {
		files = append(files, docker.File{Name: "zoo-settings.json", Data: zoo, Mode: 0o644, ContainerPath: ZooSettingsPath})
	}
	for _, f := range agentFiles {
		files = append(files, docker.File{Name: f.Name, Data: f.Data, Mode: f.Mode, ContainerPath: "/run/averitor/" + f.Name})
	}
	if deployKeyPEM != "" {
		files = append(files, docker.File{Name: "deploy-key", Data: []byte(deployKeyPEM), Mode: 0o644, ContainerPath: DeployKeyPath})
	}
	return files
}
