package docker

import (
	"context"

	"github.com/moby/moby/client"
)

// Running descreve um ambiente encontrado no Docker.
type Running struct {
	AppID       string
	ContainerID string
	Running     bool
}

// Reconcile lista os contêineres de ambientes existentes (pelos rótulos) para o Craftero corrigir o estado após reiniciar.
func (c *Client) Reconcile(ctx context.Context) ([]Running, error) {
	list, err := c.cli.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: make(client.Filters).Add("label", LabelApp)})
	if err != nil {
		return nil, err
	}
	out := make([]Running, 0, len(list.Items))
	for _, ct := range list.Items {
		out = append(out, Running{AppID: ct.Labels[LabelApp], ContainerID: ct.ID, Running: string(ct.State) == "running"})
	}
	return out, nil
}

// Attach reconecta o Craftero à rede do ambiente (depois de reiniciar o Craftero, que ganha um novo contêiner).
func (c *Client) Attach(_ context.Context, appID string) error {
	if err := checkID(appID); err != nil {
		return err
	}
	c.connectSelf(context.Background(), NetworkName(appID))
	return nil
}
