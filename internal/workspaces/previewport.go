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

	"github.com/averitor/averitor/internal/apps"
	"github.com/averitor/averitor/internal/recipes"
)

// A porta da prévia é do app, não da Receita: quem escolhe é o código que o agente escreveu. A ordem de escolha é o
// arquivo .averitor/preview.json do app, as portas do Dockerfile (EXPOSE) e do compose, a porta da Receita e, por fim,
// a porta em escuta no ambiente.
const (
	previewHintFile = ".averitor/preview.json"
	portCacheTTL    = 5 * time.Second
	minAppPort      = 1024
)

// previewTarget é onde está o app da prévia: Port alcançável pela rede do ambiente, ou LocalOnly quando o app escuta só em localhost.
// Want é a porta que o app deve usar (a de quem escolhe primeiro), mesmo sem nada em escuta; serve para iniciá-lo.
type previewTarget struct {
	Port      int
	LocalOnly int
	Want      int
}

// dataPorts são portas de bancos e filas que o compose costuma publicar; não são o app.
var dataPorts = map[int]bool{3306: true, 5432: true, 6379: true, 27017: true, 5672: true, 9200: true, 9092: true, 2181: true, 11211: true}

// portOfItem lê um item de portas do compose ("8080:80", "127.0.0.1:8080:80/tcp", "80") ou do EXPOSE: vale a porta do
// contêiner, que é a que o app escuta, e, se ela não serve de porta de app, a publicada.
func portOfItem(item string) int {
	item, _, _ = strings.Cut(item, "#")
	item = strings.Trim(strings.TrimSpace(item), `"'`)
	item, _, _ = strings.Cut(item, "/")
	parts := strings.Split(item, ":")
	for i := len(parts) - 1; i >= 0 && i >= len(parts)-2; i-- {
		first, _, _ := strings.Cut(strings.TrimSpace(parts[i]), "-") // faixa: vale o começo
		if p, err := strconv.Atoi(first); err == nil && appPort(p) && !dataPorts[p] {
			return p
		}
	}
	return 0
}

// composePorts lista as portas dos blocos ports/expose de um arquivo compose, na ordem em que aparecem.
func composePorts(raw string) []int {
	var out []int
	inBlock, indent := false, 0
	for _, line := range strings.Split(raw, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		ind := len(line) - len(strings.TrimLeft(line, " "))
		if key := strings.TrimSuffix(trim, ":"); key == "ports" || key == "expose" {
			inBlock, indent = true, ind
			continue
		}
		if inBlock && ind <= indent && !strings.HasPrefix(trim, "-") {
			inBlock = false
		}
		if !inBlock {
			continue
		}
		item := strings.TrimSpace(strings.TrimPrefix(trim, "-"))
		if v, ok := strings.CutPrefix(item, "target:"); ok {
			item = v
		} else if strings.Contains(item, ": ") || strings.HasSuffix(item, ":") {
			continue // outra chave da forma longa (published, protocol...)
		}
		if p := portOfItem(item); p != 0 {
			out = append(out, p)
		}
	}
	return out
}

// dockerfilePorts lista as portas das linhas EXPOSE de um Dockerfile.
func dockerfilePorts(raw string) []int {
	var out []int
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || !strings.EqualFold(f[0], "EXPOSE") {
			continue
		}
		for _, v := range f[1:] {
			if p := portOfItem(v); p != 0 {
				out = append(out, p)
			}
		}
	}
	return out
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

// readHint lê a porta que o próprio app declara em .averitor/preview.json; 0 se não há ou é inválida.
func readHint(raw string) int {
	var h struct {
		Port int `json:"port"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &h) != nil || !appPort(h.Port) {
		return 0
	}
	return h.Port
}

// scanEnv devolve as portas em escuta no ambiente, a dica do app e as portas declaradas no Dockerfile e no compose
// (nessa ordem); known é falso se o ambiente não respondeu.
func (s *Service) scanEnv(ctx context.Context, app *apps.App) (ls []listener, hint int, declared []int, known bool) {
	const script = `cat /proc/net/tcp /proc/net/tcp6 2>/dev/null; echo "---averitor---"; cat "$1/` + previewHintFile + `" 2>/dev/null; ` +
		`echo "---averitor-docker---"; cat "$1/Dockerfile" 2>/dev/null; echo "---averitor-compose---"; ` +
		`for f in compose.yaml compose.yml docker-compose.yaml docker-compose.yml; do cat "$1/$f" 2>/dev/null; done; true`
	out, err := s.Runtime.ExecOutput(ctx, app.ID, "", []string{"sh", "-c", script, "sh", craftHome + "/" + app.Name}, nil)
	if err != nil || !strings.Contains(out, "---averitor---") {
		return nil, 0, nil, false
	}
	proc, rest, _ := strings.Cut(out, "---averitor---")
	raw, rest, _ := strings.Cut(rest, "---averitor-docker---")
	docker, compose, _ := strings.Cut(rest, "---averitor-compose---")
	declared = append(dockerfilePorts(docker), composePorts(compose)...)
	return parseListeners(proc), readHint(raw), declared, true
}

// isWeb diz se a porta responde HTTP com uma página; serve para desempatar quando há mais de um app em escuta.
func (s *Service) isWeb(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		return false
	}
	resp, err := s.probeClient(addr).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html")
}

// speaksHTTP diz se a porta responde HTTP (qualquer resposta); porta de outro serviço do ambiente não passa.
func (s *Service) speaksHTTP(ctx context.Context, addr string) bool {
	if s.Speaks != nil {
		return s.Speaks(ctx, addr)
	}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		return false
	}
	resp, err := s.probeClient(addr).Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return true
}

// findPreview acha o app da prévia: a dica do app, as portas do Dockerfile e do compose, a porta da Receita e as
// portas em escuta, nessa ordem.
func (s *Service) findPreview(ctx context.Context, app *apps.App, ver *recipes.Version) previewTarget {
	ls, hint, declared, known := s.scanEnv(ctx, app)
	order := slices.DeleteFunc(append(append([]int{hint}, declared...), ver.PreviewPort), func(p int) bool { return p == 0 })
	want := 0
	if len(order) > 0 {
		want = order[0]
	}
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
	var rest []int
	for p := range reachable {
		if !slices.Contains(order, p) {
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
	// uma porta aberta que não responde HTTP é outro serviço, ou um processo preso: não é o app
	for _, p := range append(slices.Clone(order), rest...) {
		if usable(p) && s.speaksHTTP(ctx, s.previewAddr(app.ID, p)) {
			return previewTarget{Port: p, Want: want}
		}
	}
	// o app escuta só em localhost (a porta esperada ou a única em escuta): o encaminhador, se já está de pé, o alcança
	var cands []int
	for _, p := range order {
		if slices.Contains(local, p) && !slices.Contains(cands, p) {
			cands = append(cands, p)
		}
	}
	// só sem nenhuma porta esperada vale adivinhar: o editor também escuta em localhost, e isso não é o app
	if len(cands) == 0 && len(order) == 0 && len(local) == 1 {
		cands = local
	}
	for _, l := range cands {
		if f := forwardPort(l); usable(f) && s.speaksHTTP(ctx, s.previewAddr(app.ID, f)) {
			return previewTarget{Port: f, Want: want}
		}
	}
	if len(cands) > 0 {
		return previewTarget{LocalOnly: cands[0], Want: want}
	}
	return previewTarget{Want: want}
}

// freePortScript encerra os processos do próprio usuário que escutam na porta (argv[1]) e espera ela ficar livre.
const freePortScript = `import os, sys, time, signal
port = int(sys.argv[1])
def holders():
    inodes = set()
    for f in ("/proc/net/tcp", "/proc/net/tcp6"):
        try:
            lines = open(f).read().splitlines()[1:]
        except OSError:
            continue
        for l in lines:
            p = l.split()
            if len(p) > 9 and p[3] == "0A" and int(p[1].rsplit(":", 1)[1], 16) == port:
                inodes.add(p[9])
    pids = set()
    if not inodes:
        return pids
    me = {os.getpid(), os.getppid()}
    for d in os.listdir("/proc"):
        if not d.isdigit() or int(d) in me:
            continue
        try:
            for fd in os.listdir("/proc/%s/fd" % d):
                try:
                    link = os.readlink("/proc/%s/fd/%s" % (d, fd))
                except OSError:
                    continue
                if link.startswith("socket:[") and link[8:-1] in inodes:
                    pids.add(int(d))
                    break
        except OSError:
            pass
    return pids
for i in range(6):
    pids = holders()
    if not pids:
        break
    for pid in pids:
        try:
            os.kill(pid, signal.SIGTERM if i < 2 else signal.SIGKILL)
        except OSError:
            pass
    time.sleep(0.5)
`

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
	const script = `mkdir -p "$HOME/.averitor"; pidf="$HOME/.averitor/forward-$2.pid"; ` +
		`pid=$(cat "$pidf" 2>/dev/null); if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then exit 0; fi; ` +
		`setsid python3 -c "$3" "$1" "$2" >"$HOME/.averitor/forward.log" 2>&1 </dev/null & echo $! > "$pidf"`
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
