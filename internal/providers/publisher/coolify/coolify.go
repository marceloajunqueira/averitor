// Package coolify implementa Publisher sobre a API do Coolify. Toda operação é idempotente.
package coolify

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/craftero/craftero/internal/providers"
)

const name = "coolify"

// Adapter fala com um servidor Coolify usando o token da conexão.
type Adapter struct {
	http       *providers.HTTP
	token      string
	serverUUID string
	scheme     string
	environ    string
}

// New é o construtor registrado no Registry.
func New(cfg providers.Config) (providers.Publisher, error) {
	if cfg.BaseURL == "" {
		return nil, fmt.Errorf("conexão %q sem endereço", cfg.Name)
	}
	a := &Adapter{
		token: cfg.Token, serverUUID: cfg.Setting("serverUuid"), scheme: cfg.Setting("domainScheme"), environ: cfg.Setting("environmentName"),
		http: providers.NewHTTP(name, cfg.BaseURL, http.Header{"Authorization": []string{"Bearer " + cfg.Token}}),
	}
	if a.scheme == "" {
		a.scheme = "https"
	}
	if a.environ == "" {
		a.environ = "production"
	}
	return a, nil
}

func (a *Adapter) Test(ctx context.Context) error {
	return a.http.Expect(ctx, "test", http.MethodGet, "/api/v1/projects", nil, nil)
}

type named struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

func (a *Adapter) EnsureProject(ctx context.Context, area providers.AreaRef) (providers.RemoteProject, error) {
	var list []named
	if err := a.http.Expect(ctx, "ensure_project", http.MethodGet, "/api/v1/projects", nil, &list); err != nil {
		return providers.RemoteProject{}, err
	}
	for _, p := range list {
		if p.Name == area.Slug {
			return providers.RemoteProject{UUID: p.UUID}, nil
		}
	}
	var created named
	body := map[string]string{"name": area.Slug, "description": "Área " + area.Name}
	if err := a.http.Expect(ctx, "ensure_project", http.MethodPost, "/api/v1/projects", body, &created, http.StatusCreated, http.StatusOK); err != nil {
		return providers.RemoteProject{}, err
	}
	return providers.RemoteProject{UUID: created.UUID}, nil
}

func (a *Adapter) server(ctx context.Context) (string, error) {
	if a.serverUUID != "" {
		return a.serverUUID, nil
	}
	var list []named
	if err := a.http.Expect(ctx, "ensure_app", http.MethodGet, "/api/v1/servers", nil, &list); err != nil {
		return "", err
	}
	if len(list) == 0 {
		return "", &providers.Error{Code: providers.CodeNotFound, Provider: name, Op: "ensure_app", Err: fmt.Errorf("nenhum servidor cadastrado")}
	}
	return list[0].UUID, nil
}

func (a *Adapter) ensureKey(ctx context.Context, title, pem string) (string, error) {
	var keys []named
	if err := a.http.Expect(ctx, "ensure_app", http.MethodGet, "/api/v1/security/keys", nil, &keys); err != nil {
		return "", err
	}
	for _, k := range keys {
		if k.Name == title {
			return k.UUID, nil
		}
	}
	var created named
	body := map[string]string{"name": title, "description": "Chave de leitura do repositório (Craftero)", "private_key": pem}
	if err := a.http.Expect(ctx, "ensure_app", http.MethodPost, "/api/v1/security/keys", body, &created, http.StatusCreated, http.StatusOK); err != nil {
		return "", err
	}
	return created.UUID, nil
}

func (a *Adapter) EnsureApp(ctx context.Context, spec providers.PublishSpec) (providers.RemoteApp, error) {
	var apps []named
	if err := a.http.Expect(ctx, "ensure_app", http.MethodGet, "/api/v1/applications", nil, &apps); err != nil {
		return providers.RemoteApp{}, err
	}
	for _, ap := range apps {
		if ap.Name == spec.Name {
			return providers.RemoteApp{UUID: ap.UUID, Name: ap.Name}, nil
		}
	}
	server, err := a.server(ctx)
	if err != nil {
		return providers.RemoteApp{}, err
	}
	keyID, err := a.ensureKey(ctx, spec.ReadKeyTitle, spec.ReadKeyPEM)
	if err != nil {
		return providers.RemoteApp{}, err
	}
	compose := spec.ComposeFile
	if compose == "" {
		compose = "/compose.yaml"
	}
	port := spec.ExposedPort
	if port == "" {
		port = "8501"
	}
	body := map[string]any{
		"project_uuid": spec.Project.UUID, "server_uuid": server, "environment_name": a.environ,
		"private_key_uuid": keyID, "git_repository": spec.Repo.SSHURL, "git_branch": spec.Branch,
		"build_pack": "dockercompose", "docker_compose_location": compose, "ports_exposes": port,
		"name": spec.Name, "instant_deploy": spec.InstantDeploy,
	}
	var created named
	if err := a.http.Expect(ctx, "ensure_app", http.MethodPost, "/api/v1/applications/private-deploy-key", body, &created, http.StatusCreated, http.StatusOK); err != nil {
		return providers.RemoteApp{}, err
	}
	return providers.RemoteApp{UUID: created.UUID, Name: spec.Name}, nil
}

func (a *Adapter) SetDomain(ctx context.Context, app providers.RemoteApp, host string) error {
	body := map[string]any{"docker_compose_domains": []map[string]string{{"name": "app", "domain": a.scheme + "://" + host}}}
	return a.http.Expect(ctx, "set_domain", http.MethodPatch, "/api/v1/applications/"+url.PathEscape(app.UUID), body, nil)
}

func (a *Adapter) DeployHookURL(_ context.Context, app providers.RemoteApp) (string, providers.HeaderAuth, error) {
	return a.http.BaseURL + "/api/v1/deploy?uuid=" + url.QueryEscape(app.UUID) + "&force=false",
		providers.HeaderAuth{Name: "Authorization", Value: "Bearer " + a.token}, nil
}

func (a *Adapter) LatestDeployment(ctx context.Context, app providers.RemoteApp) (providers.DeployStatus, error) {
	var res struct {
		Deployments []struct {
			Status     string `json:"status"`
			FinishedAt string `json:"finished_at"`
		} `json:"deployments"`
	}
	if err := a.http.Expect(ctx, "latest_deployment", http.MethodGet, "/api/v1/deployments/applications/"+url.PathEscape(app.UUID), nil, &res); err != nil {
		return providers.DeployStatus{}, err
	}
	if len(res.Deployments) == 0 {
		return providers.DeployStatus{State: "none"}, nil
	}
	d := res.Deployments[0]
	st := providers.DeployStatus{Message: d.Status}
	switch strings.ToLower(d.Status) {
	case "finished", "success":
		st.State = "success"
	case "failed", "error", "cancelled-by-user":
		st.State = "failed"
	case "in_progress", "running":
		st.State = "running"
	default:
		st.State = "queued"
	}
	if t, err := time.Parse(time.RFC3339, d.FinishedAt); err == nil {
		st.FinishedAt = t
	}
	return st, nil
}

func (a *Adapter) DeleteApp(ctx context.Context, app providers.RemoteApp) error {
	path := "/api/v1/applications/" + url.PathEscape(app.UUID) + "?delete_configurations=true&delete_volumes=true&docker_cleanup=true"
	return a.http.Expect(ctx, "delete_app", http.MethodDelete, path, nil, nil, http.StatusOK, http.StatusNoContent, http.StatusNotFound)
}
