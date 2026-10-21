package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Visibilidades que aparecem no snapshot ("unmanaged" nunca aparece).
const (
	VisibilityProtected = "protected"
	VisibilityPublic    = "public"
)

// Route é a regra de acesso de um host de app.
type Route struct {
	AppID      string   `json:"appId"`
	Visibility string   `json:"visibility"`
	Upstream   string   `json:"upstream"`
	Emails     []string `json:"emails,omitempty"`
	// Domains libera qualquer e-mail destes domínios (igualdade exata), além de Emails.
	Domains []string `json:"domains,omitempty"`
	// TenantID é o tenant dono do app (multi-tenant); vazio no standalone.
	TenantID string `json:"tenantId,omitempty"`
	// Console é o endereço do portal do tenant, onde a pessoa faz o login do app (multi-tenant: cada tenant tem o próprio login);
	// vazio usa o endereço do Averitor configurado no gateway.
	Console string `json:"console,omitempty"`
	// Suspended mostra "aplicativo indisponível", inclusive para rotas públicas (tenant suspenso).
	Suspended bool `json:"suspended,omitempty"`
}

// Tipos de portal.
const (
	PortalCentral = "central"
	PortalTenant  = "tenant"
)

// PortalRoute é um host de portal (a central ou o endereço de um tenant): o gateway só o encaminha ao Averitor, com o Host
// intacto, e quem decide é o Averitor.
type PortalRoute struct {
	Kind     string `json:"kind"`
	TenantID string `json:"tenantId,omitempty"`
	State    string `json:"state,omitempty"`
	Upstream string `json:"upstream"`
}

// Snapshot é o retrato do acesso a todos os apps, calculado pelo Averitor e consumido pelo gateway.
type Snapshot struct {
	Version           int64            `json:"version"`
	GeneratedAt       string           `json:"generatedAt"`
	SessionHours      int              `json:"sessionHours"`
	RevocationMinutes int              `json:"revocationMinutes"`
	Routes            map[string]Route `json:"routes"`
	// Portals só existe no modo multi-tenant; um gateway antigo ignora o campo.
	Portals map[string]PortalRoute `json:"portals,omitempty"`
}

// ETagOf é o hash do corpo do snapshot sem a versão e a hora de geração (que mudam sozinhas).
func ETagOf(s *Snapshot) string {
	c := *s
	c.Version, c.GeneratedAt = 0, ""
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// view é o snapshot com os e-mails indexados.
type view struct {
	snap    *Snapshot
	etag    string
	emails  map[string]map[string]struct{}
	domains map[string]map[string]struct{}
}

func newView(s *Snapshot, etag string) *view {
	v := &view{snap: s, etag: etag, emails: make(map[string]map[string]struct{}, len(s.Routes)),
		domains: make(map[string]map[string]struct{}, len(s.Routes))}
	if s.Routes == nil {
		s.Routes = map[string]Route{}
	}
	for host, r := range s.Routes {
		set := make(map[string]struct{}, len(r.Emails))
		for _, e := range r.Emails {
			set[strings.ToLower(e)] = struct{}{}
		}
		v.emails[host] = set
		ds := make(map[string]struct{}, len(r.Domains))
		for _, d := range r.Domains {
			ds[strings.ToLower(d)] = struct{}{}
		}
		v.domains[host] = ds
	}
	return v
}

// Store guarda o último snapshot em memória e em arquivo (para o gateway voltar a servir com o Averitor fora do ar).
type Store struct {
	mu   sync.RWMutex
	cur  *view
	path string
}

// NewStore cria o armazenamento e restaura o snapshot do arquivo, se houver.
func NewStore(dataDir string) *Store {
	s := &Store{}
	if dataDir == "" {
		return s
	}
	s.path = filepath.Join(dataDir, "snapshot.json")
	if raw, err := os.ReadFile(s.path); err == nil {
		var snap Snapshot
		if json.Unmarshal(raw, &snap) == nil {
			s.cur = newView(&snap, ETagOf(&snap))
		}
	}
	return s
}

// Set troca o snapshot e o grava em arquivo (escrita atômica).
func (s *Store) Set(snap *Snapshot) error {
	v := newView(snap, ETagOf(snap))
	s.mu.Lock()
	s.cur = v
	s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *Store) view() *view {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur
}

// Ready diz se já há snapshot (do Averitor ou do arquivo).
func (s *Store) Ready() bool { return s.view() != nil }

// ETag do snapshot atual ("" sem snapshot).
func (s *Store) ETag() string {
	if v := s.view(); v != nil {
		return v.etag
	}
	return ""
}

// Version do snapshot atual (0 sem snapshot).
func (s *Store) Version() int64 {
	if v := s.view(); v != nil {
		return v.snap.Version
	}
	return 0
}

// SessionHours devolve as horas de sessão do cookie (padrão 8).
func (s *Store) SessionHours() int {
	if v := s.view(); v != nil && v.snap.SessionHours > 0 {
		return v.snap.SessionHours
	}
	return 8
}

// Lookup devolve a rota do host.
func (s *Store) Lookup(host string) (Route, bool) {
	v := s.view()
	if v == nil {
		return Route{}, false
	}
	r, ok := v.snap.Routes[host]
	return r, ok
}

// Portal devolve o portal do host (central ou tenant).
func (s *Store) Portal(host string) (PortalRoute, bool) {
	v := s.view()
	if v == nil {
		return PortalRoute{}, false
	}
	p, ok := v.snap.Portals[host]
	return p, ok
}

// Allowed diz se o e-mail está na lista do host agora.
func (s *Store) Allowed(host, email string) bool {
	v := s.view()
	if v == nil {
		return false
	}
	email = strings.ToLower(email)
	if _, ok := v.emails[host][email]; ok {
		return true
	}
	at := strings.LastIndexByte(email, '@')
	if at < 0 || at == len(email)-1 {
		return false
	}
	_, ok := v.domains[host][email[at+1:]]
	return ok
}

// Client busca o snapshot no Averitor.
type Client struct {
	ControlURL string
	Token      string
	HTTP       *http.Client
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 45 * time.Second}
}

// Fetch pede o snapshot; com etag, espera até wait por uma mudança. Devolve nil, nil quando nada mudou.
func (c *Client) Fetch(ctx context.Context, etag string, wait time.Duration) (*Snapshot, error) {
	u := strings.TrimRight(c.ControlURL, "/") + "/internal/gateway/snapshot"
	if wait > 0 {
		u += "?wait=" + fmt.Sprint(int(wait.Seconds()))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNotModified:
		return nil, nil
	case http.StatusOK:
		var snap Snapshot
		if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&snap); err != nil {
			return nil, err
		}
		return &snap, nil
	}
	return nil, fmt.Errorf("snapshot: resposta %d", resp.StatusCode)
}

// Heartbeat avisa o Averitor que o gateway está de pé e quais hosts atendeu.
func (c *Client) Heartbeat(ctx context.Context, version int64, hosts map[string]time.Time) error {
	type hostSeen struct {
		Host     string `json:"host"`
		LastSeen string `json:"lastSeen"`
	}
	body := struct {
		Version int64      `json:"version"`
		Hosts   []hostSeen `json:"hosts"`
	}{Version: version, Hosts: []hostSeen{}}
	for h, t := range hosts {
		body.Hosts = append(body.Hosts, hostSeen{Host: h, LastSeen: t.UTC().Format(time.RFC3339)})
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.ControlURL, "/")+"/internal/gateway/heartbeat", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("heartbeat: resposta %d", resp.StatusCode)
	}
	return nil
}

// Sync mantém o snapshot atualizado: espera mudanças (até 30 s) e, em falha, tenta de novo com recuo de 1 s a 30 s,
// mantendo o último snapshot. Bloqueia até ctx terminar.
func (s *Store) Sync(ctx context.Context, c *Client, onError func(error)) {
	backoff := time.Second
	for ctx.Err() == nil {
		snap, err := c.Fetch(ctx, s.ETag(), 30*time.Second)
		if err == nil {
			if snap != nil {
				if err = s.Set(snap); err != nil && onError != nil {
					onError(err)
				}
				err = nil
			}
			backoff = time.Second
			continue
		}
		if onError != nil && ctx.Err() == nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
}

// HostOf devolve o host (minúsculo, sem porta) de um endereço http(s).
func HostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}
