package integration

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/orgctx"
)

// tcpForwarder repassa apenas fluxos TCP: representa o ambiente restrito (só TCP de saída, sem UDP,
// sem portas extras) onde o Averitor precisa funcionar (FR-036, SC-014).
func tcpForwarder(t *testing.T, target string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				up, err := net.Dial("tcp", target)
				if err != nil {
					_ = c.Close()
					return
				}
				var wg sync.WaitGroup
				wg.Add(2)
				pipe := func(dst, src net.Conn) {
					defer wg.Done()
					_, _ = io.Copy(dst, src)
					if tc, ok := dst.(*net.TCPConn); ok {
						_ = tc.CloseWrite()
					}
				}
				go pipe(up, c)
				go pipe(c, up)
				wg.Wait()
				_ = c.Close()
				_ = up.Close()
			}()
		}
	}()
	return ln.Addr().String()
}

func TestTerminalWebSocketOverPlainTCP(t *testing.T) {
	e := newWSEnv(t)
	res, err := e.svc.OpenTerminal(e.ctx, e.admin, e.app.ID)
	if err != nil {
		t.Fatal(err)
	}
	tty := newFakeTTY()
	srv := termServer(t, e, tty, e.admin)
	addr := tcpForwarder(t, strings.TrimPrefix(srv.URL, "http://"))

	c, _, err := websocket.DefaultDialer.Dial("ws://"+addr+"/t/orcamento?window="+res.WindowID, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.WriteMessage(websocket.BinaryMessage, []byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, data, err := c.ReadMessage(); err != nil || string(data) != "LS\n" {
		t.Fatalf("eco = %q %v", data, err)
	}
}

func TestEditorProxyHTTPAndWebSocketOverPlainTCP(t *testing.T) {
	e := newProxyEnv(t)
	if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.px.ServeHTTP(w, r.WithContext(auth.WithUser(orgctx.With(r.Context(), e.org), e.maria)))
	}))
	defer front.Close()
	addr := tcpForwarder(t, strings.TrimPrefix(front.URL, "http://"))

	// HTTP comum (o editor e seus arquivos)
	resp, err := http.Get("http://" + addr + "/w/orcamento/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	// WebSocket do editor, na mesma porta e no mesmo protocolo
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("GET /w/orcamento/ws HTTP/1.1\r\nHost: averitor.test\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"))
	br := bufio.NewReader(conn)
	status, _ := br.ReadString('\n')
	if !strings.Contains(status, "101") {
		t.Fatalf("status = %q", status)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	_, _ = conn.Write([]byte("oi\n"))
	got, _ := io.ReadAll(io.LimitReader(br, 7))
	if string(got) != "eco:oi\n" {
		t.Fatalf("eco = %q", got)
	}
}
