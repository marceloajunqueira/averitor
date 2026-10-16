package workspaces

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/runtime/docker"
)

// RunDirs diz onde ficam, para o Averitor e para o Docker do host, os arquivos temporários entregues ao ambiente.
type RunDirs interface {
	LocalRunDir(appID string) string
	HostRunDir(appID string) string
}

// Caminhos dentro do contêiner.
const (
	ZooSettingsPath = "/run/averitor/zoo-settings.json"
	DeployKeyPath   = "/run/averitor/deploy-key"
)

// writeFile grava o arquivo com permissão 0644 dentro de uma pasta 0700 do Averitor: o processo do editor
// (uid 1000) precisa lê-lo, e ninguém mais no host alcança a pasta. A pasta é apagada quando o ambiente para.
func writeFile(path string, data []byte) error {
	return writeFileMode(path, data, 0o644)
}

// writeFileMode grava com o modo pedido. Um arquivo mais restrito que 0644 só serve ao ambiente se o dono for o uid 1000:
// sem permissão para trocar o dono (o Averitor não roda como root), cai em 0644, protegido pela pasta 0700.
func writeFileMode(path string, data []byte, mode os.FileMode) error {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	if mode != 0o644 {
		if err := os.Chown(path, 1000, 1000); err == nil {
			return os.Chmod(path, mode)
		}
	}
	return os.Chmod(path, 0o644)
}

// PrepareMounts grava os arquivos entregues ao ambiente e devolve as montagens somente leitura:
//   - AGENTS.md da Receita em /home/averitor/{app}/AGENTS.md (reaplicado a cada start, nunca commitado);
//   - configuração do Zoo Code (com a chave de IA) em /run/averitor/zoo-settings.json;
//   - arquivos do agente de conversa (opencode.json, ai-key) em /run/averitor/;
//   - chave de implantação de escrita em /run/averitor/deploy-key.
//
// agentsMD é o texto final do AGENTS.md (a Receita, mais o apêndice da plataforma nos agentes de conversa).
func PrepareMounts(rd RunDirs, app *apps.App, agentsMD string, zoo []byte, agentFiles []AgentFile, deployKeyPEM string) ([]docker.Mount, error) {
	local, host := rd.LocalRunDir(app.ID), rd.HostRunDir(app.ID)
	if err := os.MkdirAll(local, 0o700); err != nil {
		return nil, err
	}
	var mounts []docker.Mount
	add := func(name string, data []byte, target string, mode os.FileMode) error {
		if err := writeFileMode(filepath.Join(local, name), data, mode); err != nil {
			return fmt.Errorf("gravar %s: %w", name, err)
		}
		mounts = append(mounts, docker.Mount{HostPath: filepath.Join(host, name), ContainerPath: target})
		return nil
	}
	if agentsMD != "" {
		if err := add("AGENTS.md", []byte(agentsMD), "/home/averitor/"+app.Name+"/AGENTS.md", 0o644); err != nil {
			return nil, err
		}
	}
	if len(zoo) > 0 {
		if err := add("zoo-settings.json", zoo, ZooSettingsPath, 0o644); err != nil {
			return nil, err
		}
	}
	for _, f := range agentFiles {
		if err := add(f.Name, f.Data, "/run/averitor/"+f.Name, f.Mode); err != nil {
			return nil, err
		}
	}
	if deployKeyPEM != "" {
		if err := add("deploy-key", []byte(deployKeyPEM), DeployKeyPath, 0o644); err != nil {
			return nil, err
		}
	}
	return mounts, nil
}

// CleanupRunDir apaga os arquivos temporários (chave da IA e chave de implantação) ao parar o ambiente.
func CleanupRunDir(rd RunDirs, appID string) error {
	return os.RemoveAll(rd.LocalRunDir(appID))
}
