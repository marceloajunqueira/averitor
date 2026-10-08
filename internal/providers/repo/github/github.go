// Package github implementa RepoProvider sobre a API REST do GitHub (ou GitHub Enterprise). O GitHub não espelha
// áreas: o repositório vai para a organização (ou conta) da conexão e o acesso é pela credencial da organização.
package github

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/craftero/craftero/internal/providers"
)

const name = "github"

// Adapter fala com o GitHub como GitHub App (recomendado) ou com um token de acesso pessoal.
type Adapter struct {
	http      *providers.HTTP
	app       *appAuth        // nil quando a conexão usa token pessoal
	user      *providers.HTTP // só em conta pessoal com GitHub App: cria repositórios com o token de usuário do App
	owner     string          // organização ou conta que recebe os repositórios; vazio = dono do token (resolvido sob demanda)
	ownerType string          // "org" (padrão) ou "user"
	mu        sync.Mutex
}

// New é o construtor registrado no Registry. Config: baseUrl (padrão https://api.github.com), org, ownerType e
// authMode. Com authMode "app", a credencial é a chave privada do App e a config traz appId (e installationId,
// que o adaptador descobre pela organização se faltar); sem authMode, a credencial é um token de acesso.
func New(cfg providers.Config) (providers.RepoProvider, error) {
	base := cfg.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	owner := cfg.Setting("org")
	h := http.Header{
		"Accept":               []string{"application/vnd.github+json"},
		"X-GitHub-Api-Version": []string{"2022-11-28"},
	}
	t := cfg.Setting("ownerType")
	if t == "" {
		t = "org"
	}
	personal := owner == ""
	if personal {
		t = "user" // sem organização (recurso pago do GitHub), os repositórios vão para a conta pessoal
	}
	a := &Adapter{owner: owner, ownerType: t}
	if cfg.Setting("authMode") == "app" {
		if !personal && t == "user" {
			return nil, fmt.Errorf("conexão %q: com organização, o ownerType não pode ser user", cfg.Name)
		}
		appID := cfg.Setting("appId")
		if appID == "" {
			return nil, fmt.Errorf("conexão %q sem o identificador do GitHub App", cfg.Name)
		}
		secret := ParseSecret(cfg.Token)
		key, err := parsePrivateKey(secret.PEM)
		if err != nil {
			return nil, fmt.Errorf("conexão %q: %w", cfg.Name, err)
		}
		if personal {
			a.owner = cfg.Setting("login") // gravado ao autorizar o App
		}
		a.app = &appAuth{base: strings.TrimRight(base, "/"), appID: appID, installationID: cfg.Setting("installationId"), owner: a.owner, personal: personal, key: key, now: time.Now}
		a.http = providers.NewHTTP(name, base, h)
		a.http.Auth = a.app.authorization
		if personal {
			ua := &userAuth{id: cfg.ID, api: base, secret: secret, reload: cfg.Reload, persist: cfg.Persist, now: time.Now}
			if ua.id == "" {
				ua.id = appID
			}
			a.user = providers.NewHTTP(name, base, h.Clone())
			a.user.Auth = ua.authorization
		}
		return a, nil
	}
	h.Set("Authorization", "Bearer "+cfg.Token)
	a.http = providers.NewHTTP(name, base, h)
	return a, nil
}

func (a *Adapter) Name() string { return name }

func (a *Adapter) Capabilities() providers.RepoCapabilities {
	return providers.RepoCapabilities{MirrorsAreas: false, WebhookAuthHeader: false}
}

func (a *Adapter) Test(ctx context.Context) error {
	if a.app != nil {
		// o token de instalação não enxerga /user; listar os repositórios da instalação prova App, chave e instalação
		if err := a.http.Expect(ctx, "test", http.MethodGet, "/installation/repositories?per_page=1", nil, nil); err != nil {
			return err
		}
		if a.user != nil { // o token de usuário é o que cria os repositórios: prova que o App foi autorizado
			return a.user.Expect(ctx, "test", http.MethodGet, "/user", nil, nil)
		}
		return nil
	}
	return a.http.Expect(ctx, "test", http.MethodGet, "/user", nil, nil)
}

// ownerName devolve a organização da conexão ou, sem ela, o login do dono do token.
func (a *Adapter) ownerName(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.owner != "" {
		return a.owner, nil
	}
	var me struct {
		Login string `json:"login"`
	}
	h := a.http
	if a.user != nil {
		h = a.user
	}
	if err := h.Expect(ctx, "owner", http.MethodGet, "/user", nil, &me); err != nil {
		return "", err
	}
	if me.Login == "" {
		return "", &providers.Error{Code: providers.CodeConflict, Provider: name, Op: "owner", Err: fmt.Errorf("resposta sem login")}
	}
	a.owner = me.Login
	return a.owner, nil
}

// EnsureArea não espelha áreas: devolve só a organização (ou conta) da conexão.
func (a *Adapter) EnsureArea(ctx context.Context, _ providers.AreaRef) (providers.RemoteArea, error) {
	owner, err := a.ownerName(ctx)
	return providers.RemoteArea{Org: owner}, err
}

// SyncMembers não faz nada: o acesso ao repositório é pela credencial da organização.
func (a *Adapter) SyncMembers(context.Context, providers.RemoteArea, []providers.Member) error {
	return nil
}

func repoPath(r providers.RemoteRepo) string {
	return "/repos/" + url.PathEscape(r.Owner) + "/" + url.PathEscape(r.Name)
}

type repo struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	SSHURL        string `json:"ssh_url"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (r repo) remote() providers.RemoteRepo {
	b := r.DefaultBranch
	if b == "" {
		b = "main"
	}
	return providers.RemoteRepo{Owner: r.Owner.Login, Name: r.Name, SSHURL: r.SSHURL, WebURL: r.HTMLURL, DefaultBranch: b}
}

func (a *Adapter) EnsureRepo(ctx context.Context, spec providers.RepoSpec) (providers.RemoteRepo, error) {
	var r repo
	owner, err := a.ownerName(ctx)
	if err != nil {
		return providers.RemoteRepo{}, err
	}
	status, err := a.http.Do(ctx, "ensure_repo", http.MethodGet, "/repos/"+url.PathEscape(owner)+"/"+url.PathEscape(spec.Name), nil, &r)
	if err != nil {
		return providers.RemoteRepo{}, err
	}
	if status == http.StatusOK {
		return r.remote(), nil
	}
	if status != http.StatusNotFound {
		return providers.RemoteRepo{}, &providers.Error{Code: providers.CodeConflict, Provider: name, Op: "ensure_repo", Err: fmt.Errorf("status %d", status)}
	}
	path := "/orgs/" + url.PathEscape(owner) + "/repos"
	if a.ownerType == "user" {
		path = "/user/repos"
	}
	body := map[string]any{"name": spec.Name, "description": spec.Description, "private": true, "auto_init": false}
	r = repo{}
	creator := a.http
	if a.user != nil {
		creator = a.user // o token de instalação não cria repositórios em conta pessoal
	}
	if err := creator.Expect(ctx, "ensure_repo", http.MethodPost, path, body, &r, http.StatusCreated); err != nil {
		return providers.RemoteRepo{}, err
	}
	if a.user != nil {
		a.addToInstallation(ctx, r.ID)
	}
	return r.remote(), nil
}

// addToInstallation inclui o repositório novo na instalação do App (necessário quando ela cobre só repositórios
// escolhidos); se já cobre todos, o GitHub recusa e não há o que fazer, por isso o erro é ignorado.
func (a *Adapter) addToInstallation(ctx context.Context, repoID int64) {
	if repoID == 0 || a.app == nil {
		return
	}
	id, err := a.app.installation(ctx)
	if err != nil {
		return
	}
	_, _ = a.user.Do(ctx, "add_to_installation", http.MethodPut, fmt.Sprintf("/user/installations/%s/repositories/%d", id, repoID), nil, nil)
}

// SeedFiles cria os arquivos iniciais só se o repositório estiver vazio (a API responde 409 na lista de commits).
func (a *Adapter) SeedFiles(ctx context.Context, rr providers.RemoteRepo, files []providers.File) error {
	if len(files) == 0 {
		return nil
	}
	status, err := a.http.Do(ctx, "seed_files", http.MethodGet, repoPath(rr)+"/commits?per_page=1", nil, nil)
	if err != nil {
		return err
	}
	if status != http.StatusConflict { // 409 = repositório vazio; qualquer outra coisa = já tem conteúdo
		return nil
	}
	for _, f := range files {
		body := map[string]any{"message": "feat: arquivos iniciais", "content": base64.StdEncoding.EncodeToString([]byte(f.Content)), "branch": rr.DefaultBranch}
		if err := a.http.Expect(ctx, "seed_files", http.MethodPut, repoPath(rr)+"/contents/"+escapePath(f.Path), body, nil, http.StatusCreated, http.StatusOK); err != nil {
			return err
		}
	}
	return nil
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

type key struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Key      string `json:"key"`
	ReadOnly bool   `json:"read_only"`
}

func keyBody(k string) string {
	f := strings.Fields(k)
	if len(f) >= 2 {
		return f[0] + " " + f[1]
	}
	return strings.TrimSpace(k)
}

func (a *Adapter) EnsureDeployKey(ctx context.Context, rr providers.RemoteRepo, k providers.DeployKey) error {
	var keys []key
	if err := a.http.Expect(ctx, "ensure_deploy_key", http.MethodGet, repoPath(rr)+"/keys?per_page=100", nil, &keys); err != nil {
		return err
	}
	for _, e := range keys {
		if e.Title != k.Title {
			continue
		}
		if keyBody(e.Key) == keyBody(k.Key) && e.ReadOnly == k.ReadOnly {
			return nil
		}
		if err := a.http.Expect(ctx, "ensure_deploy_key", http.MethodDelete, fmt.Sprintf("%s/keys/%d", repoPath(rr), e.ID), nil, nil, http.StatusNoContent, http.StatusNotFound); err != nil {
			return err
		}
	}
	body := map[string]any{"title": k.Title, "key": k.Key, "read_only": k.ReadOnly}
	return a.http.Expect(ctx, "ensure_deploy_key", http.MethodPost, repoPath(rr)+"/keys", body, nil, http.StatusCreated)
}

type hook struct {
	ID     int64             `json:"id"`
	Config map[string]string `json:"config"`
}

// EnsureWebhook registra o gatilho de push. O GitHub não envia cabeçalho Authorization personalizado: o campo
// AuthHeader é ignorado (por isso a capacidade WebhookAuthHeader é falsa) e a autenticação é pelo segredo.
func (a *Adapter) EnsureWebhook(ctx context.Context, rr providers.RemoteRepo, w providers.Webhook) error {
	events := w.Events
	if len(events) == 0 {
		events = []string{"push"}
	}
	cfg := map[string]string{"url": w.URL, "content_type": "json", "insecure_ssl": "0"}
	if w.Secret != "" {
		cfg["secret"] = w.Secret
	}
	body := map[string]any{"name": "web", "active": true, "events": events, "config": cfg}
	var hooks []hook
	if err := a.http.Expect(ctx, "ensure_webhook", http.MethodGet, repoPath(rr)+"/hooks?per_page=100", nil, &hooks); err != nil {
		return err
	}
	for _, h := range hooks {
		if h.Config["url"] == w.URL {
			return a.http.Expect(ctx, "ensure_webhook", http.MethodPatch, fmt.Sprintf("%s/hooks/%d", repoPath(rr), h.ID), body, nil)
		}
	}
	return a.http.Expect(ctx, "ensure_webhook", http.MethodPost, repoPath(rr)+"/hooks", body, nil, http.StatusCreated)
}

// FetchSnapshot baixa o tarball do ref (o GitHub redireciona para um endereço assinado) e extrai em dstDir.
func (a *Adapter) FetchSnapshot(ctx context.Context, rr providers.RemoteRepo, ref, dstDir string) error {
	if ref == "" {
		ref = rr.DefaultBranch
	}
	if ref == "" {
		ref = "main"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.http.BaseURL+repoPath(rr)+"/tarball/"+url.PathEscape(ref), nil)
	if err != nil {
		return err
	}
	if err := a.http.Authorize(ctx, req); err != nil {
		return err
	}
	resp, err := a.http.Client.Do(req)
	if err != nil {
		return &providers.Error{Code: providers.CodeUnreachable, Provider: name, Op: "fetch_snapshot"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		code := providers.CodeConflict
		switch resp.StatusCode {
		case http.StatusNotFound:
			code = providers.CodeNotFound
		case http.StatusUnauthorized, http.StatusForbidden:
			code = providers.CodeCredentialsInvalid
		}
		return &providers.Error{Code: code, Provider: name, Op: "fetch_snapshot", Err: fmt.Errorf("status %d", resp.StatusCode)}
	}
	return providers.ExtractTarGz(resp.Body, dstDir)
}

func (a *Adapter) DeleteRepo(ctx context.Context, rr providers.RemoteRepo) error {
	return a.http.Expect(ctx, "delete_repo", http.MethodDelete, repoPath(rr), nil, nil, http.StatusNoContent, http.StatusNotFound)
}

// TransferRepo não move nada: sem áreas espelhadas, o repositório fica onde está.
func (a *Adapter) TransferRepo(_ context.Context, rr providers.RemoteRepo, _ providers.RemoteArea) (providers.RemoteRepo, error) {
	return rr, nil
}

const maxReadFile = 1 << 20

// ReadFile lê um arquivo pela API de conteúdos (até 1 MB).
func (a *Adapter) ReadFile(ctx context.Context, rr providers.RemoteRepo, ref, path string) ([]byte, error) {
	if ref == "" {
		ref = rr.DefaultBranch
	}
	var res struct {
		Type     string `json:"type"`
		Size     int64  `json:"size"`
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	q := repoPath(rr) + "/contents/" + escapePath(path)
	if ref != "" {
		q += "?ref=" + url.QueryEscape(ref)
	}
	if err := a.http.Expect(ctx, "read_file", http.MethodGet, q, nil, &res); err != nil {
		return nil, err
	}
	if res.Type != "file" || res.Encoding != "base64" || res.Size > maxReadFile {
		return nil, &providers.Error{Code: providers.CodeConflict, Provider: name, Op: "read_file", Err: fmt.Errorf("arquivo não legível (%s, %d bytes)", res.Type, res.Size)}
	}
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(res.Content, "\n", ""))
	if err != nil {
		return nil, &providers.Error{Code: providers.CodeConflict, Provider: name, Op: "read_file", Err: err}
	}
	return raw, nil
}

// Identity devolve o login da conta do token; no modo GitHub App a identidade é o robô do App, que o Craftero não
// consulta (devolve vazio e vale o campo botLogin da conexão).
func (a *Adapter) Identity(ctx context.Context) (string, error) {
	if a.app != nil {
		return "", nil
	}
	var me struct {
		Login string `json:"login"`
	}
	if err := a.http.Expect(ctx, "identity", http.MethodGet, "/user", nil, &me); err != nil {
		return "", err
	}
	return me.Login, nil
}
