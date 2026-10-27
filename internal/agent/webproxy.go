package agent

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
)

// HeaderHost leva o Host original da requisição do navegador: o editor compara Origin com Host nos WebSockets, e o proxy
// reverso do host (Coolify) troca o Host pelo domínio do agente.
const HeaderHost = "X-Averitor-Host"

// web é o proxy reverso do agente: /v1/apps/{id}/web/{porta}/{caminho} → averitor-ws-{id}:{porta}/{caminho}, HTTP e WebSocket.
// O destino é sempre o contêiner do ambiente (nome montado a partir do id validado): o agente não alcança mais nada.
func (s *Server) web(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		writeErr(w, http.StatusForbidden, agentwire.CodeBadRequest, "porta inválida")
		return
	}
	rest := r.PathValue("rest")
	host := net.JoinHostPort(docker.ContainerName(id), strconv.Itoa(port))
	if s.WebTarget != nil {
		host = s.WebTarget(id, port)
	}
	target := &url.URL{Scheme: "http", Host: host}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = "/" + rest
			pr.Out.URL.RawPath = ""
			if host := pr.In.Header.Get(HeaderHost); host != "" {
				pr.Out.Host = host
			}
			pr.Out.Header.Del(HeaderHost)
			pr.Out.Header.Del(agentwire.HeaderToken)
			pr.Out.Header.Del("X-Forwarded-For") // o ambiente já recebeu a cadeia certa da central
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeErr(w, http.StatusBadGateway, agentwire.CodeNotFound, "o ambiente não respondeu")
		},
	}
	rp.ServeHTTP(w, r)
}

var upgrader = websocket.Upgrader{ReadBufferSize: 4096, WriteBufferSize: 4096, CheckOrigin: func(*http.Request) bool { return true }}

// tty entrega o terminal por WebSocket: quadros binários carregam os dados e quadros de texto, {"type":"resize","cols":N,"rows":N}.
func (s *Server) tty(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	cols, rows := uint(80), uint(24)
	if v, err := strconv.Atoi(r.URL.Query().Get("cols")); err == nil && v > 0 && v < 1000 {
		cols = uint(v)
	}
	if v, err := strconv.Atoi(r.URL.Query().Get("rows")); err == nil && v > 0 && v < 1000 {
		rows = uint(v)
	}
	tty, err := s.Rt.OpenTTY(r.Context(), id, []string{"/bin/bash", "-l"}, cols, rows)
	if err != nil {
		s.fail(w, err)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		_ = tty.Close()
		return
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	defer cancel()
	defer conn.Close()
	defer tty.Close()

	var wmu sync.Mutex
	write := func(typ int, data []byte) error {
		wmu.Lock()
		defer wmu.Unlock()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return conn.WriteMessage(typ, data)
	}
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
	go func() {
		for {
			typ, data, err := conn.ReadMessage()
			if err != nil {
				cancel()
				_ = tty.Close()
				return
			}
			switch typ {
			case websocket.BinaryMessage:
				if _, err := tty.Write(data); err != nil {
					return
				}
			case websocket.TextMessage:
				var rs agentwire.ResizeBody
				if json.Unmarshal(data, &rs) == nil && rs.Type == "resize" && rs.Cols > 0 && rs.Rows > 0 {
					_ = tty.Resize(ctx, rs.Cols, rs.Rows)
				}
			}
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
}

// portOpen diz se a porta do ambiente aceita conexão TCP (a sonda da prévia). 204 se aceita, 404 se não.
func (s *Server) portOpen(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	port, err := strconv.Atoi(r.PathValue("port"))
	if err != nil || port < 1 || port > 65535 {
		writeErr(w, http.StatusBadRequest, agentwire.CodeBadRequest, "porta inválida")
		return
	}
	host := net.JoinHostPort(docker.ContainerName(id), strconv.Itoa(port))
	if s.WebTarget != nil {
		host = s.WebTarget(id, port)
	}
	d := net.Dialer{Timeout: time.Second}
	c, err := d.DialContext(r.Context(), "tcp", host)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = c.Close()
	w.WriteHeader(http.StatusNoContent)
}
