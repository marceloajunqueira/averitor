package workspaces

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/averitor/averitor/internal/api/apierr"
	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/users"
)

// TTYSession é o terminal dentro do ambiente (docker.TTY).
type TTYSession interface {
	io.ReadWriteCloser
	Resize(ctx context.Context, cols, rows uint) error
}

// TerminalHandler entrega o terminal por WebSocket em /t/{slug}?window={id}: a janela já foi aberta por
// Service.OpenTerminal, que confere o acesso. Quadros binários carregam os dados; quadros de texto trazem
// {"type":"resize","cols":N,"rows":N}.
type TerminalHandler struct {
	Apps    *apps.Repo
	Windows *Windows
	Open    func(ctx context.Context, appID string, cols, rows uint) (TTYSession, error)
	Ping    time.Duration // padrão: HeartbeatInterval
}

type resizeMsg struct {
	Type string `json:"type"`
	Cols uint   `json:"cols"`
	Rows uint   `json:"rows"`
}

func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

// ServeHTTP trata GET /t/{slug}.
func (h *TerminalHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	slug := strings.Trim(strings.TrimPrefix(r.URL.Path, "/t/"), "/")
	u, ok := auth.FromContext(r.Context())
	if !ok {
		apierr.Write(w, apierr.Unauthorized())
		return
	}
	orgID, err := orgctx.Must(r.Context())
	if err != nil {
		apierr.Write(w, err)
		return
	}
	app, err := h.Apps.GetByName(r.Context(), orgID, slug)
	if err != nil {
		apierr.Write(w, apierr.NotFound())
		return
	}
	if u.Role != users.RoleAdmin && !app.TerminalEnabled {
		apierr.Write(w, ErrNoTerminal)
		return
	}
	windowID := r.URL.Query().Get("window")
	if st, err := h.Windows.Heartbeat(r.Context(), windowID, u.ID, false); err != nil || !st.Open {
		apierr.Write(w, apierr.NotFound())
		return
	}
	up := websocket.Upgrader{CheckOrigin: sameOrigin, ReadBufferSize: 4096, WriteBufferSize: 4096}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	h.serve(r.Context(), conn, app, u, windowID)
}

func (h *TerminalHandler) serve(ctx context.Context, conn *websocket.Conn, app *apps.App, u *users.User, windowID string) {
	defer conn.Close()
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer func() { _ = h.Windows.Close(context.WithoutCancel(ctx), windowID, u.ID, ReasonUser) }()

	tty, err := h.Open(ctx, app.ID, 80, 24)
	if err != nil {
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseInternalServerErr, "terminal indisponível"), time.Now().Add(time.Second))
		return
	}
	defer tty.Close()

	ping := h.Ping
	if ping <= 0 {
		ping = HeartbeatInterval
	}
	var wmu sync.Mutex // gorilla permite um escritor por vez
	write := func(typ int, data []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteMessage(typ, data)
	}

	// saída do terminal -> navegador
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 8192)
		for {
			n, err := tty.Read(buf)
			if n > 0 {
				if werr := write(websocket.BinaryMessage, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// heartbeat: o ping periódico mantém a janela viva; o pong (resposta do navegador) renova o heartbeat
	conn.SetReadLimit(1 << 16)
	_ = conn.SetReadDeadline(time.Now().Add(3 * ping))
	conn.SetPongHandler(func(string) error {
		_ = conn.SetReadDeadline(time.Now().Add(3 * ping))
		if st, err := h.Windows.Heartbeat(ctx, windowID, u.ID, false); err != nil || !st.Open {
			cancel()
			_ = conn.Close()
		}
		return nil
	})
	go func() {
		t := time.NewTicker(ping)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-done:
				return
			case <-t.C:
				wmu.Lock()
				err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second))
				wmu.Unlock()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// navegador -> terminal
	for {
		typ, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		default:
		}
		_, _ = h.Windows.Heartbeat(ctx, windowID, u.ID, true) // digitar é atividade da pessoa
		switch typ {
		case websocket.TextMessage:
			var m resizeMsg
			if json.Unmarshal(data, &m) == nil && m.Type == "resize" && m.Cols > 0 && m.Rows > 0 && m.Cols < 1000 && m.Rows < 1000 {
				_ = tty.Resize(ctx, m.Cols, m.Rows)
			}
		case websocket.BinaryMessage:
			if _, err := tty.Write(data); err != nil {
				return
			}
		}
	}
}
