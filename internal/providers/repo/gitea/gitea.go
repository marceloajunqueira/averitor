// Package gitea implementa RepoProvider sobre a API v1 do Gitea. Toda operação é idempotente.
package gitea

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/craftero/craftero/internal/providers"
)

const name = "gitea"

// Adapter fala com um servidor Gitea usando o token da conexão.
type Adapter struct {
	http *providers.HTTP
	tok  string
	// sshHost (host[:porta]) substitui o endereço SSH que o Gitea informa; vazio = usa o do Gitea
	sshHost string
}

// New é o construtor registrado no Registry.
func New(cfg providers.Config) (providers.RepoProvider, error) {
	if cfg.BaseURL == "" {
		return nil, fmt.Errorf("conexão %q sem endereço", cfg.Name)
	}
	h := http.Header{"Authorization": []string{"token " + cfg.Token}}
	ssh := strings.TrimSpace(cfg.Setting("sshHost"))
	if ssh != "" {
		if u, err := url.Parse("ssh://" + ssh); err != nil || u.Hostname() == "" || u.Path != "" || u.User != nil {
			return nil, fmt.Errorf("conexão %q: sshHost inválido (use host ou host:porta)", cfg.Name)
		}
	}
	return &Adapter{http: providers.NewHTTP(name, cfg.BaseURL, h), tok: cfg.Token, sshHost: ssh}, nil
}

func (a *Adapter) Name() string { return name }

func (a *Adapter) Capabilities() providers.RepoCapabilities {
	return providers.RepoCapabilities{MirrorsAreas: true, WebhookAuthHeader: true}
}

func (a *Adapter) Test(ctx context.Context) error {
	return a.http.Expect(ctx, "test", http.MethodGet, "/api/v1/user", nil, nil)
}

type team struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func teamName(slug string) string { return slug + "-escrita" }

func (a *Adapter) EnsureArea(ctx context.Context, area providers.AreaRef) (providers.RemoteArea, error) {
	org := area.Slug
	status, err := a.http.Do(ctx, "ensure_area", http.MethodGet, "/api/v1/orgs/"+url.PathEscape(org), nil, nil)
	if err != nil {
		return providers.RemoteArea{}, err
	}
	if status == http.StatusNotFound {
		body := map[string]any{"username": org, "full_name": area.Name, "visibility": "private"}
		if err := a.http.Expect(ctx, "ensure_area", http.MethodPost, "/api/v1/orgs", body, nil, http.StatusCreated, http.StatusUnprocessableEntity); err != nil {
			return providers.RemoteArea{}, err
		}
	}

	var found struct {
		Data []team `json:"data"`
	}
	q := "/api/v1/orgs/" + url.PathEscape(org) + "/teams/search?q=" + url.QueryEscape(teamName(org))
	if err := a.http.Expect(ctx, "ensure_area", http.MethodGet, q, nil, &found); err != nil {
		return providers.RemoteArea{}, err
	}
	for _, t := range found.Data {
		if t.Name == teamName(org) {
			return providers.RemoteArea{Org: org, TeamID: fmt.Sprint(t.ID)}, nil
		}
	}
	var created team
	body := map[string]any{
		"name": teamName(org), "description": "Equipe de escrita da área " + area.Name, "permission": "write",
		"includes_all_repositories": true, "can_create_org_repo": false,
		"units": []string{"repo.code", "repo.issues", "repo.pulls", "repo.releases", "repo.wiki", "repo.projects"},
	}
	if err := a.http.Expect(ctx, "ensure_area", http.MethodPost, "/api/v1/orgs/"+url.PathEscape(org)+"/teams", body, &created, http.StatusCreated); err != nil {
		return providers.RemoteArea{}, err
	}
	return providers.RemoteArea{Org: org, TeamID: fmt.Sprint(created.ID)}, nil
}

type user struct {
	Login string `json:"login"`
	Email string `json:"email"`
}

func (a *Adapter) resolveLogin(ctx context.Context, m providers.Member) (string, error) {
	if m.Login != "" {
		return m.Login, nil
	}
	var res struct {
		Data []user `json:"data"`
	}
	if err := a.http.Expect(ctx, "sync_members", http.MethodGet, "/api/v1/users/search?q="+url.QueryEscape(m.Email), nil, &res); err != nil {
		return "", err
	}
	for _, u := range res.Data {
		if strings.EqualFold(u.Email, m.Email) {
			return u.Login, nil
		}
	}
	return "", nil // a pessoa ainda não entrou no Gitea; entra na próxima sincronização
}

// SyncMembers deixa a equipe com exatamente os membros que já existem no Gitea.
func (a *Adapter) SyncMembers(ctx context.Context, area providers.RemoteArea, members []providers.Member) error {
	want := map[string]bool{}
	for _, m := range members {
		login, err := a.resolveLogin(ctx, m)
		if err != nil {
			return err
		}
		if login != "" {
			want[strings.ToLower(login)] = true
		}
	}
	var have []user
	if err := a.http.Expect(ctx, "sync_members", http.MethodGet, "/api/v1/teams/"+area.TeamID+"/members?limit=200", nil, &have); err != nil {
		return err
	}
	current := map[string]bool{}
	for _, u := range have {
		current[strings.ToLower(u.Login)] = true
	}
	for login := range want {
		if !current[login] {
			if err := a.http.Expect(ctx, "sync_members", http.MethodPut, "/api/v1/teams/"+area.TeamID+"/members/"+url.PathEscape(login), nil, nil); err != nil {
				return err
			}
		}
	}
	for login := range current {
		if !want[login] {
			if err := a.http.Expect(ctx, "sync_members", http.MethodDelete, "/api/v1/teams/"+area.TeamID+"/members/"+url.PathEscape(login), nil, nil, http.StatusNoContent, http.StatusNotFound); err != nil {
				return err
			}
		}
	}
	return nil
}

type repo struct {
	Name          string `json:"name"`
	SSHURL        string `json:"ssh_url"`
	HTMLURL       string `json:"html_url"`
	DefaultBranch string `json:"default_branch"`
	Empty         bool   `json:"empty"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (a *Adapter) remote(r repo) providers.RemoteRepo {
	return providers.RemoteRepo{Owner: r.Owner.Login, Name: r.Name, SSHURL: a.sshURL(r), WebURL: r.HTMLURL, DefaultBranch: r.DefaultBranch}
}

// sshURL devolve ssh://git@host[:porta]/dono/repo.git; com sshHost configurado, troca o host informado pelo Gitea
// (por exemplo, o público atrás de um túnel) pelo alcançável de dentro da rede do servidor.
func (a *Adapter) sshURL(r repo) string {
	if a.sshHost == "" {
		return r.SSHURL
	}
	user := "git"
	if u, err := url.Parse(r.SSHURL); err == nil && u.Scheme == "ssh" && u.User.Username() != "" {
		user = u.User.Username()
	}
	return "ssh://" + user + "@" + a.sshHost + "/" + url.PathEscape(r.Owner.Login) + "/" + url.PathEscape(r.Name) + ".git"
}

func repoPath(r providers.RemoteRepo) string {
	return "/api/v1/repos/" + url.PathEscape(r.Owner) + "/" + url.PathEscape(r.Name)
}

func (a *Adapter) EnsureRepo(ctx context.Context, spec providers.RepoSpec) (providers.RemoteRepo, error) {
	var r repo
	path := "/api/v1/repos/" + url.PathEscape(spec.Area.Org) + "/" + url.PathEscape(spec.Name)
	status, err := a.http.Do(ctx, "ensure_repo", http.MethodGet, path, nil, &r)
	if err != nil {
		return providers.RemoteRepo{}, err
	}
	if status == http.StatusOK {
		return a.remote(r), nil
	}
	if status != http.StatusNotFound {
		return providers.RemoteRepo{}, &providers.Error{Code: providers.CodeConflict, Provider: name, Op: "ensure_repo", Err: fmt.Errorf("status %d", status)}
	}
	body := map[string]any{"name": spec.Name, "description": spec.Description, "private": true, "default_branch": "main", "auto_init": false}
	r = repo{}
	if err := a.http.Expect(ctx, "ensure_repo", http.MethodPost, "/api/v1/orgs/"+url.PathEscape(spec.Area.Org)+"/repos", body, &r, http.StatusCreated); err != nil {
		return providers.RemoteRepo{}, err
	}
	return a.remote(r), nil
}

func (a *Adapter) SeedFiles(ctx context.Context, rr providers.RemoteRepo, files []providers.File) error {
	if len(files) == 0 {
		return nil
	}
	var r repo
	if err := a.http.Expect(ctx, "seed_files", http.MethodGet, repoPath(rr), nil, &r); err != nil {
		return err
	}
	if !r.Empty {
		return nil // já tem conteúdo: nunca sobrescreve
	}
	type change struct {
		Operation string `json:"operation"`
		Path      string `json:"path"`
		Content   string `json:"content"`
	}
	changes := make([]change, 0, len(files))
	for _, f := range files {
		changes = append(changes, change{"create", f.Path, base64.StdEncoding.EncodeToString([]byte(f.Content))})
	}
	body := map[string]any{"branch": "main", "message": "feat: arquivos iniciais", "files": changes}
	return a.http.Expect(ctx, "seed_files", http.MethodPost, repoPath(rr)+"/contents", body, nil, http.StatusCreated)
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
	if err := a.http.Expect(ctx, "ensure_deploy_key", http.MethodGet, repoPath(rr)+"/keys", nil, &keys); err != nil {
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

func (a *Adapter) EnsureWebhook(ctx context.Context, rr providers.RemoteRepo, w providers.Webhook) error {
	events := w.Events
	if len(events) == 0 {
		events = []string{"push"}
	}
	body := map[string]any{
		"type": "gitea", "active": true, "events": events, "branch_filter": "*",
		"config": map[string]string{"url": w.URL, "content_type": "json", "secret": w.Secret},
	}
	if w.AuthHeader != "" {
		body["authorization_header"] = w.AuthHeader
	}
	var hooks []hook
	if err := a.http.Expect(ctx, "ensure_webhook", http.MethodGet, repoPath(rr)+"/hooks", nil, &hooks); err != nil {
		return err
	}
	for _, h := range hooks {
		if h.Config["url"] == w.URL {
			return a.http.Expect(ctx, "ensure_webhook", http.MethodPatch, fmt.Sprintf("%s/hooks/%d", repoPath(rr), h.ID), body, nil)
		}
	}
	return a.http.Expect(ctx, "ensure_webhook", http.MethodPost, repoPath(rr)+"/hooks", body, nil, http.StatusCreated)
}

// FetchSnapshot baixa o arquivo tar.gz do ref e o extrai em dstDir (usado pela varredura de segredos).
func (a *Adapter) FetchSnapshot(ctx context.Context, rr providers.RemoteRepo, ref, dstDir string) error {
	if ref == "" {
		ref = "main"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.http.BaseURL+repoPath(rr)+"/archive/"+url.PathEscape(ref)+".tar.gz", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+a.tok)
	resp, err := a.http.Client.Do(req)
	if err != nil {
		return &providers.Error{Code: providers.CodeUnreachable, Provider: name, Op: "fetch_snapshot"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		code := providers.CodeConflict
		if resp.StatusCode == http.StatusNotFound {
			code = providers.CodeNotFound
		} else if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			code = providers.CodeCredentialsInvalid
		}
		return &providers.Error{Code: code, Provider: name, Op: "fetch_snapshot", Err: fmt.Errorf("status %d", resp.StatusCode)}
	}
	return providers.ExtractTarGz(resp.Body, dstDir)
}

func (a *Adapter) DeleteRepo(ctx context.Context, rr providers.RemoteRepo) error {
	return a.http.Expect(ctx, "delete_repo", http.MethodDelete, repoPath(rr), nil, nil, http.StatusNoContent, http.StatusNotFound)
}

// TransferRepo passa o repositório para a organização da nova área; as URLs antigas continuam valendo por redirecionamento do Gitea.
func (a *Adapter) TransferRepo(ctx context.Context, rr providers.RemoteRepo, to providers.RemoteArea) (providers.RemoteRepo, error) {
	if rr.Owner == to.Org {
		return rr, nil
	}
	body := map[string]any{"new_owner": to.Org}
	if err := a.http.Expect(ctx, "transfer_repo", http.MethodPost, repoPath(rr)+"/transfer", body, nil, http.StatusCreated, http.StatusAccepted); err != nil {
		return providers.RemoteRepo{}, err
	}
	var r repo
	if err := a.http.Expect(ctx, "transfer_repo", http.MethodGet, "/api/v1/repos/"+url.PathEscape(to.Org)+"/"+url.PathEscape(rr.Name), nil, &r); err != nil {
		return providers.RemoteRepo{}, err
	}
	return a.remote(r), nil
}

const maxReadFile = 1 << 20

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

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

// Identity devolve o login da conta do token da conexão.
func (a *Adapter) Identity(ctx context.Context) (string, error) {
	var me struct {
		Login string `json:"login"`
	}
	if err := a.http.Expect(ctx, "identity", http.MethodGet, "/api/v1/user", nil, &me); err != nil {
		return "", err
	}
	return me.Login, nil
}
