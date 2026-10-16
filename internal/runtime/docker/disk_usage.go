package docker

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// UnavailableError indica que o Averitor não alcança o Docker (daemon parado ou endereço errado), e não que a
// imagem não existe.
type UnavailableError struct{ Err error }

func (e *UnavailableError) Error() string           { return "Docker inalcançável: " + e.Err.Error() }
func (e *UnavailableError) Unwrap() error           { return e.Err }
func (e *UnavailableError) DockerUnavailable() bool { return true }

// reachable troca a falha por UnavailableError quando a causa é o Docker estar fora do ar.
func (c *Client) reachable(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if perr := c.Ping(ctx); perr != nil {
		return &UnavailableError{Err: perr}
	}
	return err
}

// CheckImage confirma que a imagem do ambiente existe (baixando-a se preciso).
func (c *Client) CheckImage(ctx context.Context, ref string) error {
	return c.reachable(ctx, c.ensureImage(ctx, ref))
}

// parseDU lê a saída de `du -sb` e devolve os bytes.
func parseDU(out string) (int64, error) {
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0, fmt.Errorf("saída vazia de du")
	}
	n, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("saída inesperada de du: %q", out)
	}
	return n, nil
}

// DiskUsage mede, em bytes, o diretório do usuário dentro do ambiente em execução.
// O disco é limitado por medição e não por quota do sistema de arquivos (contracts/workspace-runtime.md).
func (c *Client) DiskUsage(ctx context.Context, appID string) (int64, error) {
	// o exec não morre com o contexto: o timeout encerra o du dentro do ambiente, senão ele se acumularia a cada medição
	cmd := []string{"timeout", "-k", "5", "120", "nice", "-n", "19", "ionice", "-c", "3", "du", "-sb", "/home/averitor"}
	out, err := c.ExecOutput(ctx, appID, "", cmd, nil)
	if err != nil && out == "" {
		return 0, err
	}
	// du sai com código 1 se alguns arquivos não puderam ser lidos, mas ainda imprime o total
	return parseDU(out)
}
