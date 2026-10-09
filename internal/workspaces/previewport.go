package workspaces

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/craftero/craftero/internal/apps"
	"github.com/craftero/craftero/internal/recipes"
)

// A porta da prévia é do app, não da Receita: quem escolhe é o código que o agente escreveu. A ordem de escolha é o
// arquivo .craftero/preview.json do app, a porta da Receita e, por fim, a porta em escuta no ambiente.
const (
	previewHintFile = ".craftero/preview.json"
	portCacheTTL    = 5 * time.Second
	minAppPort      = 1024
)

// previewTarget é onde está o app da prévia: Port alcançável pela rede do ambiente, ou LocalOnly quando o app escuta só em localhost.
type previewTarget struct {
	Port      int
	LocalOnly int
}

type listener struct {
	port     int
	loopback bool
}

type portEntry struct {
	port int
	at   time.Time
}

// parseListeners lê o conteúdo de /proc/net/tcp e /proc/net/tcp6 e devolve as portas em escuta (sem repetir).
func parseListeners(proc string) []listener {
	seen := map[int]int{} // porta -> índice em out
	var out []listener
	for _, line := range strings.Split(proc, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[3] != "0A" { // 0A = LISTEN
			continue
		}
		addr, hexPort, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		port, err := strconv.ParseInt(hexPort, 16, 32)
		if err != nil {
			continue
		}
		lo := isLoopbackHex(addr)
		if i, dup := seen[int(port)]; dup {
			out[i].loopback = out[i].loopback && lo // escutando também fora de localhost
			continue
		}
		seen[int(port)] = len(out)
		out = append(out, listener{port: int(port), loopback: lo})
	}
	return out
}

// isLoopbackHex diz se o endereço de /proc/net/tcp (hexadecimal, little-endian) é de localhost.
func isLoopbackHex(a string) bool {
	switch len(a) {
	case 8:
		return strings.HasSuffix(a, "7F")
	case 32:
		return a == "00000000000000000000000001000000" || (a[16:24] == "FFFF0000" && strings.HasSuffix(a, "7F"))
	}
	return false
}

func appPort(p int) bool { return p >= minAppPort && p <= 65535 && p != recipes.EditorPort }

// readHint lê a porta que o próprio app declara em .craftero/preview.json; 0 se não há ou é inválida.
func readHint(raw string) int {
	var h struct {
		Port int `json:"port"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &h) != nil || !appPort(h.Port) {
		return 0
	}
	return h.Port
}

// scanEnv devolve as portas em escuta no ambiente e a dica do app; known é falso se o ambiente não respondeu.
func (s *Service) scanEnv(ctx context.Context, app *apps.App) (ls []listener, hint int, known bool) {
	const script = `cat /proc/net/tcp /proc/net/tcp6 2>/dev/null; echo "---craftero---"; cat "$1/` + previewHintFile + `" 2>/dev/null; true`
	out, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"sh", "-c", script, "sh", craftHome + "/" + app.Name}, nil)
	if err != nil || !strings.Contains(out, "---craftero---") {
		return nil, 0, false
	}
	proc, raw, _ := strings.Cut(out, "---craftero---")
	return parseListeners(proc), readHint(raw), true
}

// isWeb diz se a porta responde HTTP com uma página; serve para desempatar quando há mais de um app em escuta.
func (s *Service) isWeb(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")
}

// findPreview acha o app da prévia: a dica do app, a porta da Receita e as portas em escuta, nessa ordem.
func (s *Service) findPreview(ctx context.Context, app *apps.App, ver *recipes.Version) previewTarget {
	ls, hint, known := s.scanEnv(ctx, app)
	reachable := map[int]bool{}
	var local []int
	for _, l := range ls {
		if !appPort(l.port) {
			continue
		}
		if l.loopback {
			local = append(local, l.port)
		} else {
			reachable[l.port] = true
		}
	}
	// com o ambiente sem resposta (known falso), só vale o que a sonda de conexão confirma
	usable := func(p int) bool {
		return p != 0 && (!known || reachable[p]) && s.portOpen(ctx, s.previewAddr(app.ID, p))
	}
	order := []int{hint, ver.PreviewPort}
	var rest []int
	for p := range reachable {
		if p != hint && p != ver.PreviewPort {
			rest = append(rest, p)
		}
	}
	sort.Ints(rest)
	if len(rest) > 1 { // o app com página vem primeiro
		web := map[int]bool{}
		for _, p := range rest {
			web[p] = s.isWeb(ctx, s.previewAddr(app.ID, p))
		}
		sort.SliceStable(rest, func(i, j int) bool { return web[rest[i]] && !web[rest[j]] })
	}
	for _, p := range append(order, rest...) {
		if usable(p) {
			return previewTarget{Port: p}
		}
	}
	// o app escuta só em localhost (a porta esperada ou a única em escuta): o encaminhador, se já está de pé, o alcança
	var cands []int
	for _, p := range []int{hint, ver.PreviewPort} {
		if p != 0 && slices.Contains(local, p) && !slices.Contains(cands, p) {
			cands = append(cands, p)
		}
	}
	if len(cands) == 0 && hint == 0 && len(local) == 1 {
		cands = local
	}
	for _, l := range cands {
		if f := forwardPort(l); usable(f) {
			return previewTarget{Port: f}
		}
	}
	if len(cands) > 0 {
		return previewTarget{LocalOnly: cands[0]}
	}
	return previewTarget{}
}

// forwardPort é a porta, aberta a toda a rede do ambiente, em que o encaminhador repassa a de um app que escuta só em localhost.
func forwardPort(local int) int {
	if local+10000 <= 65535 {
		return local + 10000
	}
	return local - 10000
}

// forwarder repassa conexões de 0.0.0.0:dst para localhost:src (IPv4 ou IPv6); é só biblioteca padrão do Python.
const forwarder = `import asyncio, sys
src, dst = int(sys.argv[1]), int(sys.argv[2])
async def pipe(r, w):
    try:
        while True:
            d = await r.read(65536)
            if not d:
                break
            w.write(d)
            await w.drain()
    except Exception:
        pass
    finally:
        w.close()
async def handle(cr, cw):
    try:
        ur, uw = await asyncio.open_connection('localhost', src)
    except Exception:
        cw.close()
        return
    await asyncio.gather(pipe(cr, uw), pipe(ur, cw))
async def main():
    s = await asyncio.start_server(handle, '0.0.0.0', dst)
    await s.serve_forever()
asyncio.run(main())
`

// startForward põe de pé, dentro do ambiente, o encaminhador do app que escuta só em localhost; sem efeito se já roda.
func (s *Service) startForward(ctx context.Context, app *apps.App, local int) error {
	const script = `mkdir -p "$HOME/.craftero"; pidf="$HOME/.craftero/forward-$2.pid"; ` +
		`pid=$(cat "$pidf" 2>/dev/null); if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then exit 0; fi; ` +
		`setsid python3 -c "$3" "$1" "$2" >"$HOME/.craftero/forward.log" 2>&1 </dev/null & echo $! > "$pidf"`
	_, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"sh", "-c", script, "sh", strconv.Itoa(local), strconv.Itoa(forwardPort(local)), forwarder}, nil)
	return err
}

// PreviewPortFor devolve a porta do app da prévia para o proxy (0 se não achou); o resultado vale por alguns segundos
// para não consultar o ambiente a cada arquivo da página.
func (s *Service) PreviewPortFor(ctx context.Context, app *apps.App) int {
	s.portMu.Lock()
	e, ok := s.portCache[app.ID]
	s.portMu.Unlock()
	if ok && s.now().Sub(e.at) < portCacheTTL {
		return e.port
	}
	ver, err := s.Recipes.GetVersion(ctx, app.RecipeVersionID)
	if err != nil {
		return 0
	}
	return s.rememberPreview(app.ID, s.findPreview(ctx, app, ver)).Port
}

func (s *Service) rememberPreview(appID string, t previewTarget) previewTarget {
	s.portMu.Lock()
	defer s.portMu.Unlock()
	if s.portCache == nil {
		s.portCache = map[string]portEntry{}
	}
	s.portCache[appID] = portEntry{port: t.Port, at: s.now()}
	return t
}
