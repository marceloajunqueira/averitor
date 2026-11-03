package agent

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/wshosts"
)

var (
	idRe     = regexp.MustCompile(`^[a-z0-9]{8,64}$`)
	backupRe = regexp.MustCompile(`^\.?[A-Za-z0-9][A-Za-z0-9._-]{0,90}$`)
	nameRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
)

const (
	maxBody      = 1 << 20 // corpo máximo das rotas comuns
	maxStartBody = 8 << 20 // o start leva os arquivos do ambiente
	maxFailures  = 10      // tentativas com token errado por origem, por janela
	failWindow   = time.Minute
)

// Server é o agente de um host: a API HTTPS que a central usa para operar os ambientes dele. Cada rota chama uma operação
// que o Averitor já faz no servidor local; não há rota de passagem para o Docker.
type Server struct {
	Rt           wshosts.HostRuntime
	Token        string
	AgentVersion string
	// AIForward informa que o agente atende o proxy de IA dentro das redes dos ambientes (AI_UPSTREAM configurado).
	AIForward bool
	Log       *slog.Logger
	// Allow (opcional) restringe as origens aceitas (AGENT_ALLOW_CIDR): fora dela, 403 origin_forbidden antes de olhar o token.
	Allow []netip.Prefix
	// TrustedProxies (opcional, AGENT_TRUSTED_PROXIES) restringe quais pares podem informar a origem pelo X-Forwarded-For; vazio = qualquer
	// par privado, loopback ou link-local (o proxy reverso do host). Defina para o endereço do proxy quando a rede privada não é de confiança.
	TrustedProxies []netip.Prefix
	// WebTarget (opcional, para testes) devolve host:porta do destino do proxy /web; o padrão é averitor-ws-{id}:{porta}.
	WebTarget func(appID string, port int) string

	mu      sync.Mutex
	failMap map[string]*failures
	deny    originLog
}

type failures struct {
	n     int
	reset time.Time
}

func (s *Server) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

// Handler devolve o roteador do agente, já com a autenticação.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", s.status)
	mux.HandleFunc("GET /v1/containers", s.containers)
	mux.HandleFunc("POST /v1/images/refresh", s.imageRefresh)
	mux.HandleFunc("POST /v1/images/check", s.imageCheck)

	mux.HandleFunc("POST /v1/apps/{id}/start", s.start)
	mux.HandleFunc("POST /v1/apps/{id}/stop", s.stop)
	mux.HandleFunc("POST /v1/apps/{id}/attach", s.attach)
	mux.HandleFunc("POST /v1/apps/{id}/ensure", s.ensure)
	mux.HandleFunc("POST /v1/apps/{id}/prepare", s.prepare)
	mux.HandleFunc("POST /v1/apps/{id}/exec", s.exec)
	mux.HandleFunc("GET /v1/apps/{id}/stats", s.stats)
	mux.HandleFunc("GET /v1/apps/{id}/disk", s.disk)
	mux.HandleFunc("GET /v1/apps/{id}/portopen/{port}", s.portOpen)
	mux.HandleFunc("DELETE /v1/apps/{id}/data", s.removeData)
	mux.HandleFunc("GET /v1/apps/{id}/tty", s.tty)

	mux.HandleFunc("GET /v1/apps/{id}/backups", s.backupList)
	mux.HandleFunc("POST /v1/apps/{id}/backups", s.backupCreate)
	mux.HandleFunc("DELETE /v1/apps/{id}/backups", s.backupRemoveAll)
	mux.HandleFunc("GET /v1/apps/{id}/backups/{name}", s.backupStat)
	mux.HandleFunc("GET /v1/apps/{id}/backups/{name}/content", s.backupOpen)
	mux.HandleFunc("PUT /v1/apps/{id}/backups/{name}/content", s.backupWrite)
	mux.HandleFunc("POST /v1/apps/{id}/backups/{name}/restore", s.backupRestore)
	mux.HandleFunc("DELETE /v1/apps/{id}/backups/{name}", s.backupRemove)

	mux.HandleFunc("/v1/apps/{id}/web/{port}/{rest...}", s.web)
	s.mountFiles(mux)
	return s.auth(mux)
}

// auth confere o token em tempo constante. O X-Averitor-Token tem prioridade e é o único aceito nas rotas /web, onde o
// Authorization pertence ao app do ambiente e segue para ele. Um token válido nunca é barrado pelo limite de falhas (quem
// erra o token por uma origem forjada não pode trancar a central para fora); o limite só freia quem erra.
func (s *Server) auth(next http.Handler) http.Handler {
	want := []byte(s.Token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// a origem vale antes do token: quem está fora da lista recebe o mesmo 403, com token certo ou errado, e não gasta a cota de falhas
		if len(s.Allow) > 0 {
			if o := originFor(r, s.TrustedProxies); !allowed(s.Allow, o) {
				if key := o.String(); s.deny.should(key, time.Now()) {
					s.log().Warn("pedido de origem não autorizada recusado", "origem", key)
				}
				writeErr(w, http.StatusForbidden, agentwire.CodeOriginForbidden, "origem não autorizada")
				return
			}
		}
		got := r.Header.Get(agentwire.HeaderToken)
		if got == "" && !isWebRoute(r) {
			if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
				got = strings.TrimPrefix(h, "Bearer ")
			}
		}
		if len(want) > 0 && subtle.ConstantTimeCompare([]byte(got), want) == 1 {
			r.Header.Del(agentwire.HeaderToken)
			next.ServeHTTP(w, r)
			return
		}
		origin := originOf(r)
		if s.blocked(origin) {
			writeErr(w, http.StatusTooManyRequests, agentwire.CodeTooManyAttempts, "muitas tentativas")
			return
		}
		s.recordFailure(origin)
		writeErr(w, http.StatusUnauthorized, agentwire.CodeUnauthorized, "token inválido")
	})
}

func isWebRoute(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, "/v1/apps/") && strings.Contains(r.URL.Path, "/web/")
}

// originOf usa o último endereço do X-Forwarded-For (o que o proxy reverso do host acrescentou; os anteriores vêm do cliente e
// podem ser forjados) ou o do socket.
func originOf(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[len(parts)-1])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) blocked(origin string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.failMap[origin]
	return f != nil && time.Now().Before(f.reset) && f.n >= maxFailures
}

func (s *Server) recordFailure(origin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failMap == nil {
		s.failMap = map[string]*failures{}
	}
	now := time.Now()
	f := s.failMap[origin]
	if f == nil || now.After(f.reset) {
		f = &failures{reset: now.Add(failWindow)}
		s.failMap[origin] = f
		if len(s.failMap) > 4096 { // nunca cresce sem limite
			for k, v := range s.failMap {
				if now.After(v.reset) {
					delete(s.failMap, k)
				}
			}
		}
	}
	f.n++
}

// ---------- respostas ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, agentwire.ErrorBody{Code: code, Message: msg})
}

// fail traduz um erro do runtime no corpo de erro do contrato, sem segredos.
func (s *Server) fail(w http.ResponseWriter, err error) {
	var se *docker.StartError
	var du interface{ DockerUnavailable() bool }
	switch {
	case errors.As(err, &se):
		writeJSON(w, http.StatusConflict, agentwire.ErrorBody{Code: agentwire.CodeStartFailed, Message: "o ambiente encerrou logo ao iniciar", ExitCode: se.ExitCode, Log: se.Log})
	case errors.As(err, &du) && du.DockerUnavailable():
		writeErr(w, http.StatusServiceUnavailable, agentwire.CodeDockerUnavailable, "Docker inalcançável")
	case errors.Is(err, docker.ErrBadID):
		writeErr(w, http.StatusBadRequest, agentwire.CodeBadRequest, "id inválido")
	case errors.Is(err, os.ErrNotExist):
		writeErr(w, http.StatusNotFound, agentwire.CodeNotFound, "não encontrado")
	default:
		s.log().Warn("falha no agente", "err", err)
		writeErr(w, http.StatusInternalServerError, agentwire.CodeInternal, "falha ao executar a operação")
	}
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, agentwire.CodeBadRequest, "corpo inválido")
		return false
	}
	return true
}

// appID valida o id do caminho.
func appID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !idRe.MatchString(id) {
		writeErr(w, http.StatusBadRequest, agentwire.CodeBadRequest, "id inválido")
		return "", false
	}
	return id, true
}

// ---------- rotas ----------

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	out := agentwire.Status{AgentVersion: s.AgentVersion, APIVersion: agentwire.Version, AIForward: s.AIForward, Features: []string{"web", "tty", "backups", "files", agentwire.FeatureCopyKind}}
	out.DockerOK = s.Rt.Ping(ctx) == nil
	if st, err := s.Rt.Status(ctx); err == nil && st != nil {
		out.DockerVersion, out.DockerID, out.Arch = st.DockerVersion, st.DockerID, st.Arch
		out.MemTotal, out.MemAvailable, out.DiskTotal, out.DiskFree, out.EnvMemUsed = st.MemTotal, st.MemAvailable, st.DiskTotal, st.DiskFree, st.EnvMemUsed
		out.ImageRef, out.ImageDigest = st.ImageRef, st.ImageDigest
		out.CPUs, out.CPUPercent = st.CPUs, st.CPUPercent
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) containers(w http.ResponseWriter, r *http.Request) {
	list, err := s.Rt.Reconcile(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]agentwire.Container, 0, len(list))
	for _, c := range list {
		out = append(out, agentwire.Container{AppID: c.AppID, ContainerID: c.ContainerID, Running: c.Running})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) imageRefresh(w http.ResponseWriter, r *http.Request) {
	var in agentwire.ImageRequest
	if !decode(w, r, maxBody, &in) {
		return
	}
	updated, present, err := s.Rt.RefreshImage(r.Context(), in.Ref)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agentwire.ImageResponse{Updated: updated, Present: present})
}

func (s *Server) imageCheck(w http.ResponseWriter, r *http.Request) {
	var in agentwire.ImageRequest
	if !decode(w, r, maxBody, &in) {
		return
	}
	if err := s.Rt.CheckImage(r.Context(), in.Ref); err != nil {
		var du interface{ DockerUnavailable() bool }
		if errors.As(err, &du) && du.DockerUnavailable() {
			s.fail(w, err)
			return
		}
		writeErr(w, http.StatusBadGateway, agentwire.CodeImageUnavailable, "a imagem não está disponível neste host")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	var in agentwire.StartRequest
	if !decode(w, r, maxStartBody, &in) {
		return
	}
	spec := docker.StartSpec{AppID: id, OrgID: in.OrgID, Image: in.Image, Env: in.Env, MemoryB: in.MemoryB, NanoCPUs: in.NanoCPUs, Cmd: in.Cmd}
	for _, f := range in.Files {
		spec.Files = append(spec.Files, docker.File{Name: f.Name, Data: f.Data, Mode: os.FileMode(f.Mode), ContainerPath: f.ContainerPath})
	}
	for _, c := range in.Caches {
		spec.Caches = append(spec.Caches, docker.CacheRef{Kind: c.Kind, Key: c.Key, ContainerPath: c.ContainerPath, EnvVar: c.EnvVar})
	}
	st, err := s.Rt.Start(r.Context(), spec)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agentwire.Started{ContainerID: st.ContainerID, Network: st.Network, Addr: st.Addr})
}

func (s *Server) stop(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	if err := s.Rt.Stop(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) attach(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	if err := s.Rt.Attach(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ensure(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	if err := s.Rt.EnsureDataDir(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) prepare(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	var in agentwire.NameBody
	if !decode(w, r, maxBody, &in) {
		return
	}
	if !nameRe.MatchString(in.Name) {
		writeErr(w, http.StatusBadRequest, agentwire.CodeBadRequest, "nome inválido")
		return
	}
	if err := s.Rt.PrepareWorkdir(r.Context(), id, in.Name); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) exec(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	var in agentwire.ExecRequest
	if !decode(w, r, maxBody, &in) {
		return
	}
	if len(in.Cmd) == 0 {
		writeErr(w, http.StatusBadRequest, agentwire.CodeBadRequest, "comando vazio")
		return
	}
	out, err := s.Rt.ExecOutput(r.Context(), id, in.User, in.Cmd, in.Stdin)
	if err != nil {
		var se *docker.StartError
		var du interface{ DockerUnavailable() bool }
		if errors.As(err, &se) || (errors.As(err, &du) && du.DockerUnavailable()) {
			s.fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, agentwire.ExecResponse{Output: out, Error: err.Error(), NotRunning: strings.Contains(err.Error(), "is not running")})
		return
	}
	writeJSON(w, http.StatusOK, agentwire.ExecResponse{Output: out})
}

func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	st, err := s.Rt.Stats(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agentwire.StatsResponse{MemBytes: st.MemBytes, CPUNanos: st.CPUNanos})
}

func (s *Server) disk(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	n, err := s.Rt.DiskUsage(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agentwire.DiskResponse{Bytes: n})
}

func (s *Server) removeData(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	if err := s.Rt.RemoveDataDir(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- backups ----------

func (s *Server) backupList(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	list, err := s.Rt.ListBackups(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]agentwire.Backup, 0, len(list))
	for _, b := range list {
		out = append(out, agentwire.Backup{Name: b.Name, Size: b.Size, ModTime: b.ModTime})
	}
	writeJSON(w, http.StatusOK, out)
}

func backupName(w http.ResponseWriter, name string) bool {
	if !backupRe.MatchString(name) {
		writeErr(w, http.StatusBadRequest, agentwire.CodeBadRequest, "nome de backup inválido")
		return false
	}
	return true
}

func (s *Server) backupCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	var in agentwire.NameBody
	if !decode(w, r, maxBody, &in) || !backupName(w, in.Name) {
		return
	}
	if err := s.Rt.BackupDataDir(r.Context(), id, in.Name); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) backupStat(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok || !backupName(w, r.PathValue("name")) {
		return
	}
	b, err := s.Rt.StatBackup(r.Context(), id, r.PathValue("name"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agentwire.Backup{Name: b.Name, Size: b.Size, ModTime: b.ModTime})
}

// backupOpen entrega o arquivo do backup em fluxo (a central o envia ao destino externo).
func (s *Server) backupOpen(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok || !backupName(w, r.PathValue("name")) {
		return
	}
	rc, err := s.Rt.OpenBackup(r.Context(), id, r.PathValue("name"))
	if err != nil {
		s.fail(w, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/gzip")
	_, _ = io.Copy(w, rc)
}

// backupWrite recebe o arquivo do backup em fluxo (vindo do destino externo, para restaurar).
func (s *Server) backupWrite(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok || !backupName(w, r.PathValue("name")) {
		return
	}
	if err := s.Rt.WriteBackup(r.Context(), id, r.PathValue("name"), r.Body); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) backupRestore(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok || !backupName(w, r.PathValue("name")) {
		return
	}
	if err := s.Rt.RestoreDataDir(r.Context(), id, r.PathValue("name")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) backupRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok || !backupName(w, r.PathValue("name")) {
		return
	}
	if err := s.Rt.RemoveBackup(r.Context(), id, r.PathValue("name")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) backupRemoveAll(w http.ResponseWriter, r *http.Request) {
	id, ok := appID(w, r)
	if !ok {
		return
	}
	if err := s.Rt.RemoveAllBackups(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
