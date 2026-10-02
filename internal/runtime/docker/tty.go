package docker

import (
	"bufio"
	"context"
	"io"
	"net"

	"github.com/moby/moby/client"
)

// TTY é uma sessão interativa (docker exec com TTY) dentro do ambiente; a saída chega crua, sem multiplexação.
type TTY struct {
	c      *Client
	execID string
	conn   net.Conn
	r      *bufio.Reader
	close  func()
}

// OpenTTY abre um terminal (por exemplo, /bin/bash) no ambiente do app.
func (c *Client) OpenTTY(ctx context.Context, appID string, cmd []string, cols, rows uint) (*TTY, error) {
	if err := checkID(appID); err != nil {
		return nil, err
	}
	created, err := c.cli.ExecCreate(ctx, ContainerName(appID), client.ExecCreateOptions{
		Cmd: cmd, TTY: true, AttachStdin: true, AttachStdout: true, AttachStderr: true,
		ConsoleSize: client.ConsoleSize{Height: rows, Width: cols},
	})
	if err != nil {
		return nil, err
	}
	att, err := c.cli.ExecAttach(ctx, created.ID, client.ExecAttachOptions{TTY: true, ConsoleSize: client.ConsoleSize{Height: rows, Width: cols}})
	if err != nil {
		return nil, err
	}
	return &TTY{c: c, execID: created.ID, conn: att.Conn, r: att.Reader, close: att.Close}, nil
}

func (t *TTY) Read(p []byte) (int, error)  { return t.r.Read(p) }
func (t *TTY) Write(p []byte) (int, error) { return t.conn.Write(p) }

// Resize ajusta o tamanho do terminal.
func (t *TTY) Resize(ctx context.Context, cols, rows uint) error {
	_, err := t.c.cli.ExecResize(ctx, t.execID, client.ExecResizeOptions{Height: rows, Width: cols})
	return err
}

// Close encerra a sessão.
func (t *TTY) Close() error {
	t.close()
	return nil
}

var _ io.ReadWriteCloser = (*TTY)(nil)
