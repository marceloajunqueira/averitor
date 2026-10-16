package integration

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
	"github.com/averitor/averitor/internal/users"
	"github.com/averitor/averitor/internal/workspaces"
)

// fakeTTY ecoa o que recebe (em maiúsculas) e guarda os redimensionamentos.
type fakeTTY struct {
	mu      sync.Mutex
	in      *io.PipeReader
	inW     *io.PipeWriter
	out     *io.PipeReader
	outW    *io.PipeWriter
	resizes [][2]uint
	closed  bool
}

func newFakeTTY() *fakeTTY {
	f := &fakeTTY{}
	f.in, f.inW = io.Pipe()
	f.out, f.outW = io.Pipe()
	go func() {
		buf := make([]byte, 1024)
		for {
			n, err := f.in.Read(buf)
			if n > 0 {
				_, _ = f.outW.Write(bytes.ToUpper(buf[:n]))
			}
			if err != nil {
				return
			}
		}
	}()
	return f
}
func (f *fakeTTY) Read(p []byte) (int, error)  { return f.out.Read(p) }
func (f *fakeTTY) Write(p []byte) (int, error) { return f.inW.Write(p) }
func (f *fakeTTY) Close() error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	_ = f.inW.Close()
	_ = f.outW.Close()
	return nil
}
func (f *fakeTTY) Resize(_ context.Context, cols, rows uint) error {
	f.mu.Lock()
	f.resizes = append(f.resizes, [2]uint{cols, rows})
	f.mu.Unlock()
	return nil
}

func termServer(t *testing.T, e *wsEnv, tty *fakeTTY, u *users.User) *httptest.Server {
	t.Helper()
	h := &workspaces.TerminalHandler{
		Apps: e.apps, Windows: e.win, Ping: 50 * time.Millisecond,
		Open: func(context.Context, string, uint, uint) (workspaces.TTYSession, error) { return tty, nil },
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := orgctx.With(r.Context(), e.org)
		if u != nil {
			ctx = auth.WithUser(ctx, u)
		}
		h.ServeHTTP(w, r.WithContext(ctx))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTerminalPermissionsAndDoesNotUseLock(t *testing.T) {
	e := newWSEnv(t)
	// Maria detém o editor; o terminal do admin não toma nem espera o bloqueio
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.OpenTerminal(e.ctx, e.joao, e.app.ID); !errors.Is(err, workspaces.ErrNoTerminal) {
		t.Fatalf("terminal não liberado para membro: %v", err)
	}
	if _, err := e.svc.OpenTerminal(e.ctx, e.out, e.app.ID); !errors.Is(err, workspaces.ErrNoAccess) {
		t.Fatalf("fora da área: %v", err)
	}
	adm, err := e.svc.OpenTerminal(e.ctx, e.admin, e.app.ID)
	if err != nil || adm.URL != "/t/orcamento" || adm.WindowID == "" {
		t.Fatalf("admin abre o terminal: %+v %v", adm, err)
	}
	if h, _ := e.lock.Current(e.ctx, e.ws.ID); h == nil || h.UserID != e.maria.ID {
		t.Fatalf("o terminal não mexe no bloqueio do editor: %+v", h)
	}

	// liberado pelo admin: o membro abre
	if err := e.apps.SetTerminalEnabled(e.ctx, e.app.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.OpenTerminal(e.ctx, e.joao, e.app.ID); err != nil {
		t.Fatalf("terminal liberado: %v", err)
	}
}

func TestTerminalOpensPausedEnvironmentAndCountsAsWindow(t *testing.T) {
	e := newWSEnv(t)
	res, err := e.svc.OpenTerminal(e.ctx, e.admin, e.app.ID)
	if err != nil || !res.Started {
		t.Fatalf("terminal liga o ambiente: %+v %v", res, err)
	}
	if e.state(t).State != apps.StateRunning {
		t.Fatal("ambiente deveria estar ligado")
	}
	if n, _ := e.win.OpenCount(e.ctx, e.ws.ID); n != 1 {
		t.Fatalf("janelas = %d", n)
	}
	// fechar o terminal (última janela) inicia o TTL
	_ = e.win.Close(e.ctx, res.WindowID, e.admin.ID, workspaces.ReasonUser)
	if e.state(t).TTLStartedAt == "" {
		t.Fatal("fechar o terminal deve iniciar o TTL")
	}
}

func TestTerminalWebSocketEchoResizeAndClose(t *testing.T) {
	e := newWSEnv(t)
	res, err := e.svc.OpenTerminal(e.ctx, e.admin, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	tty := newFakeTTY()
	srv := termServer(t, e, tty, e.admin)
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/t/orcamento?window=" + res.WindowID
	c, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	if err := c.WriteMessage(websocket.BinaryMessage, []byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	typ, data, err := c.ReadMessage()
	if err != nil || typ != websocket.BinaryMessage || string(data) != "LS\n" {
		t.Fatalf("eco = %d %q %v", typ, data, err)
	}
	if err := c.WriteMessage(websocket.TextMessage, []byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool {
		tty.mu.Lock()
		defer tty.mu.Unlock()
		return len(tty.resizes) == 1 && tty.resizes[0] == [2]uint{120, 40}
	})

	// o cliente (gorilla) responde aos pings sozinho: isso renova o heartbeat da janela
	e.advance(10 * time.Second)
	time.Sleep(200 * time.Millisecond)

	// desconectar fecha a janela e o terminal
	_ = c.Close()
	waitUntil(t, func() bool { n, _ := e.win.OpenCount(e.ctx, e.ws.ID); return n == 0 })
	waitUntil(t, func() bool { tty.mu.Lock(); defer tty.mu.Unlock(); return tty.closed })
	if e.state(t).TTLStartedAt == "" {
		t.Fatal("sem janelas abertas, o TTL deve começar")
	}
}

func TestTerminalWebSocketRejectsWrongWindowOrPermission(t *testing.T) {
	e := newWSEnv(t)
	res, _ := e.svc.OpenTerminal(e.ctx, e.admin, e.app.ID)
	tty := newFakeTTY()

	// outra pessoa tentando usar a janela do admin
	other := termServer(t, e, tty, e.joao)
	_, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(other.URL, "http")+"/t/orcamento?window="+res.WindowID, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("membro sem terminal liberado: %v %v", err, resp)
	}
	// admin com janela inexistente
	adm := termServer(t, e, tty, e.admin)
	_, resp, err = websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(adm.URL, "http")+"/t/orcamento?window=nao-existe", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("janela inexistente: %v %v", err, resp)
	}
	// origem de outro site é recusada
	hdr := http.Header{"Origin": []string{"https://evil.example"}}
	if _, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(adm.URL, "http")+"/t/orcamento?window="+res.WindowID, hdr); err == nil {
		t.Fatal("origem diferente deveria ser recusada")
	}
	// anônimo
	anon := termServer(t, e, tty, nil)
	if _, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(anon.URL, "http")+"/t/orcamento?window="+res.WindowID, nil); err == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anônimo: %v", err)
	}
}
