package workspaces

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/runtime/docker"
)

// RunDirs diz onde ficam, para o Craftero e para o Docker do host, os arquivos temporários entregues ao ambiente.
type RunDirs interface {
	LocalRunDir(appID string) string
	HostRunDir(appID string) string
}

// Caminhos dentro do contêiner.
const (
	ZooSettingsPath = "/run/craftero/zoo-settings.json"
	DeployKeyPath   = "/run/craftero/deploy-key"
)

// writeFile grava o arquivo com permissão 0644 dentro de uma pasta 0700 do Craftero: o processo do editor
// (uid 1000) precisa lê-lo, e ninguém mais no host alcança a pasta. A pasta é apagada quando o ambiente para.
func writeFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	return os.Chmod(path, 0o644)
}

// PrepareMounts grava os arquivos entregues ao ambiente e devolve as montagens somente leitura:
//   - AGENTS.md da Receita em /home/craftero/{app}/AGENTS.md (reaplicado a cada start, nunca commitado);
//   - configuração do Zoo Code (com a chave de IA) em /run/craftero/zoo-settings.json;
//   - chave de implantação de escrita em /run/craftero/deploy-key.
func PrepareMounts(rd RunDirs, app *apps.App, v *recipes.Version, zoo []byte, deployKeyPEM string) ([]docker.Mount, error) {
	local, host := rd.LocalRunDir(app.ID), rd.HostRunDir(app.ID)
	if err := os.MkdirAll(local, 0o700); err != nil {
		return nil, err
	}
	var mounts []docker.Mount
	add := func(name string, data []byte, target string) error {
		if err := writeFile(filepath.Join(local, name), data); err != nil {
			return fmt.Errorf("gravar %s: %w", name, err)
		}
		mounts = append(mounts, docker.Mount{HostPath: filepath.Join(host, name), ContainerPath: target})
		return nil
	}
	if v.AgentsMD != "" {
		if err := add("AGENTS.md", []byte(v.AgentsMD), "/home/craftero/"+app.Name+"/AGENTS.md"); err != nil {
			return nil, err
		}
	}
	if len(zoo) > 0 {
		if err := add("zoo-settings.json", zoo, ZooSettingsPath); err != nil {
			return nil, err
		}
	}
	if deployKeyPEM != "" {
		if err := add("deploy-key", []byte(deployKeyPEM), DeployKeyPath); err != nil {
			return nil, err
		}
	}
	return mounts, nil
}

// CleanupRunDir apaga os arquivos temporários (chave da IA e chave de implantação) ao parar o ambiente.
func CleanupRunDir(rd RunDirs, appID string) error {
	return os.RemoveAll(rd.LocalRunDir(appID))
}
