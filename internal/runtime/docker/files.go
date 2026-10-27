package docker

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// File é um arquivo entregue ao ambiente (AGENTS.md, configuração do Zoo Code, chave de IA, chave de implantação).
// O runtime o grava em run/{appId} (pasta 0700 do Averitor) e o monta somente leitura em ContainerPath.
type File struct {
	Name          string // nome simples, sem barras
	Data          []byte
	Mode          os.FileMode
	ContainerPath string
}

// CacheRef pede uma pasta de cache do host, com escrita, montada em ContainerPath (cada host tem o seu).
type CacheRef struct {
	Kind          string
	Key           string
	ContainerPath string
	EnvVar        string // variável de ambiente que aponta para ContainerPath; só entra se a pasta foi montada
}

type mount struct {
	HostPath      string
	ContainerPath string
}

var fileNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,79}$`)

// writeRunFiles grava os arquivos em run/{appId} e devolve as montagens. A pasta é 0700 e os arquivos 0644: o processo do
// editor (uid 1000) precisa lê-los e ninguém mais no host alcança a pasta. Um arquivo mais restrito só serve ao ambiente se o
// dono for o uid do ambiente; sem permissão para trocar o dono (o Averitor não roda como root), cai em 0644.
func (c *Client) writeRunFiles(appID string, files []File) ([]mount, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if err := checkID(appID); err != nil {
		return nil, err
	}
	local, host := c.LocalRunDir(appID), c.HostRunDir(appID)
	if err := os.MkdirAll(local, 0o700); err != nil {
		return nil, err
	}
	out := make([]mount, 0, len(files))
	for _, f := range files {
		if !fileNameRe.MatchString(f.Name) {
			return nil, fmt.Errorf("nome de arquivo inválido: %q", f.Name)
		}
		if err := writeFileMode(filepath.Join(local, f.Name), f.Data, f.Mode, c.cfg.UID); err != nil {
			return nil, fmt.Errorf("gravar %s: %w", f.Name, err)
		}
		out = append(out, mount{HostPath: filepath.Join(host, f.Name), ContainerPath: f.ContainerPath})
	}
	return out, nil
}

func writeFileMode(path string, data []byte, mode os.FileMode, uid int) error {
	if mode == 0 {
		mode = 0o644
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return err
	}
	if mode != 0o644 {
		if err := os.Chown(path, uid, uid); err == nil {
			return os.Chmod(path, mode)
		}
	}
	return os.Chmod(path, 0o644)
}

// removeRunFiles apaga os arquivos temporários (chave da IA e chave de implantação) ao parar o ambiente.
func (c *Client) removeRunFiles(appID string) {
	if checkID(appID) == nil {
		_ = os.RemoveAll(c.LocalRunDir(appID))
	}
}
