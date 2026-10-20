package coolify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/providers"
)

// Capabilities: o Coolify oferece tudo isso na API v4 (a validação contra a versão em uso está pendente: research.md V1 a V4).
func (a *Adapter) Capabilities() providers.PublisherCapabilities {
	return providers.PublisherCapabilities{Envs: true, Restart: true, AppLogs: true, PinnedCommit: true, DeploymentLog: true, Stop: true}
}

type envItem struct {
	UUID      string `json:"uuid"`
	Key       string `json:"key"`
	Value     string `json:"value"`
	RealValue string `json:"real_value"`
	IsPreview bool   `json:"is_preview"`
	BuildTime bool   `json:"is_buildtime"`
}

func envsPath(app providers.RemoteApp) string {
	return "/api/v1/applications/" + url.PathEscape(app.UUID) + "/envs"
}

// listAllEnvItems devolve as variáveis do app, inclusive as de pré-visualização: o Coolify cria uma cópia dessas para cada
// variável e não a apaga junto com a normal.
func (a *Adapter) listAllEnvItems(ctx context.Context, op string, app providers.RemoteApp) ([]envItem, error) {
	var items []envItem
	if err := a.http.Expect(ctx, op, http.MethodGet, envsPath(app), nil, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (a *Adapter) listEnvItems(ctx context.Context, op string, app providers.RemoteApp) ([]envItem, error) {
	items, err := a.listAllEnvItems(ctx, op, app)
	if err != nil {
		return nil, err
	}
	out := items[:0]
	for _, it := range items {
		if !it.IsPreview {
			out = append(out, it)
		}
	}
	return out, nil
}

// ListEnv devolve as variáveis atuais do app, com valores.
func (a *Adapter) ListEnv(ctx context.Context, app providers.RemoteApp) ([]providers.EnvVar, error) {
	items, err := a.listEnvItems(ctx, "list_env", app)
	if err != nil {
		return nil, err
	}
	out := make([]providers.EnvVar, 0, len(items))
	for _, it := range items {
		v := it.Value
		if v == "" {
			v = it.RealValue
		}
		out = append(out, providers.EnvVar{Name: it.Key, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// envBody monta a variável para o Coolify: segredos só em tempo de execução (não viram argumento de build).
func envBody(e providers.EnvVar) map[string]any {
	return map[string]any{"key": e.Name, "value": e.Value, "is_buildtime": !e.IsSecret, "is_preview": false, "is_literal": true}
}

// SyncEnv cria ou atualiza set e remove os nomes de remove. Repetir com o mesmo conteúdo não muda nada.
func (a *Adapter) SyncEnv(ctx context.Context, app providers.RemoteApp, set []providers.EnvVar, remove []string) error {
	if len(set) == 0 && len(remove) == 0 {
		return nil
	}
	existing, err := a.listAllEnvItems(ctx, "sync_env", app)
	if err != nil {
		return err
	}
	byKey := make(map[string]envItem, len(existing))
	copies := map[string][]envItem{}
	for _, it := range existing {
		copies[it.Key] = append(copies[it.Key], it)
		if !it.IsPreview {
			byKey[it.Key] = it
		}
	}
	if len(set) > 0 {
		data := make([]map[string]any, 0, len(set))
		for _, e := range set {
			data = append(data, envBody(e))
		}
		status, err := a.http.Do(ctx, "sync_env", http.MethodPatch, envsPath(app)+"/bulk", map[string]any{"data": data}, nil)
		if err != nil {
			return err
		}
		if status < 200 || status >= 300 {
			// destino sem o endpoint em lote (V1): uma chamada por variável
			providers.Tracef(ctx, providers.TraceInfo, "envs em lote indisponível (status %d); usando chamadas individuais", status)
			for _, e := range set {
				if err := a.upsertEnv(ctx, app, e, byKey); err != nil {
					return err
				}
			}
		}
	}
	for _, name := range remove {
		for _, it := range copies[name] { // a normal e a cópia de pré-visualização
			if err := a.http.Expect(ctx, "sync_env", http.MethodDelete, envsPath(app)+"/"+url.PathEscape(it.UUID), nil, nil, http.StatusOK, http.StatusNoContent, http.StatusNotFound); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *Adapter) upsertEnv(ctx context.Context, app providers.RemoteApp, e providers.EnvVar, byKey map[string]envItem) error {
	if _, ok := byKey[e.Name]; ok {
		return a.http.Expect(ctx, "sync_env", http.MethodPatch, envsPath(app), envBody(e), nil, http.StatusOK, http.StatusCreated)
	}
	return a.http.Expect(ctx, "sync_env", http.MethodPost, envsPath(app), envBody(e), nil, http.StatusCreated, http.StatusOK)
}

// Restart reinicia o app aplicando as variáveis novas; sem o endpoint de reinício (V2), pede uma nova publicação.
func (a *Adapter) Restart(ctx context.Context, app providers.RemoteApp) error {
	status, err := a.http.Do(ctx, "restart", http.MethodGet, "/api/v1/applications/"+url.PathEscape(app.UUID)+"/restart", nil, nil)
	if err != nil {
		return err
	}
	if status >= 200 && status < 300 {
		return nil
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		providers.Tracef(ctx, providers.TraceInfo, "reinício indisponível (status %d); pedindo nova publicação", status)
		return a.Deploy(ctx, app)
	}
	return &providers.Error{Code: providers.CodeConflict, Provider: name, Op: "restart", Err: fmt.Errorf("status %d", status)}
}

// Stop para o app; o Coolify aceita parar um app já parado. Tenta POST e cai para GET, como no restart.
func (a *Adapter) Stop(ctx context.Context, app providers.RemoteApp) error {
	return a.lifecycle(ctx, "stop", app)
}

// Start religa o app (sem nova publicação).
func (a *Adapter) Start(ctx context.Context, app providers.RemoteApp) error {
	return a.lifecycle(ctx, "start", app)
}

func (a *Adapter) lifecycle(ctx context.Context, op string, app providers.RemoteApp) error {
	path := "/api/v1/applications/" + url.PathEscape(app.UUID) + "/" + op
	for _, method := range []string{http.MethodPost, http.MethodGet} {
		status, err := a.http.Do(ctx, op, method, path, nil, nil)
		if err != nil {
			return err
		}
		if status >= 200 && status < 300 {
			return nil
		}
		if status != http.StatusNotFound && status != http.StatusMethodNotAllowed {
			return &providers.Error{Code: providers.CodeConflict, Provider: name, Op: op, Err: fmt.Errorf("status %d", status)}
		}
	}
	return &providers.Error{Code: providers.CodeNotFound, Provider: name, Op: op, Err: fmt.Errorf("o destino não oferece %s", op)}
}

// PinCommit fixa o commit publicado (git_commit_sha); vazio volta a seguir o ramo (HEAD). Não publica: o chamador pede Deploy.
func (a *Adapter) PinCommit(ctx context.Context, app providers.RemoteApp, sha string) error {
	if sha == "" {
		sha = "HEAD"
	}
	return a.http.Expect(ctx, "pin_commit", http.MethodPatch, "/api/v1/applications/"+url.PathEscape(app.UUID), map[string]any{"git_commit_sha": sha}, nil)
}

// AppLog devolve as últimas linhas de saída do app.
func (a *Adapter) AppLog(ctx context.Context, app providers.RemoteApp, lines int) (string, error) {
	if lines <= 0 || lines > 500 {
		lines = 100
	}
	var res struct {
		Logs string `json:"logs"`
	}
	if err := a.http.Expect(ctx, "app_log", http.MethodGet, fmt.Sprintf("/api/v1/applications/%s/logs?lines=%d", url.PathEscape(app.UUID), lines), nil, &res); err != nil {
		return "", err
	}
	return res.Logs, nil
}

type deploymentItem struct {
	UUID       string `json:"deployment_uuid"`
	Status     string `json:"status"`
	Commit     string `json:"commit"`
	CreatedAt  string `json:"created_at"`
	FinishedAt string `json:"finished_at"`
	Logs       string `json:"logs"`
}

func parseTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// mapState traduz o status do Coolify para os estados do Averitor.
func mapState(status string) string {
	switch strings.ToLower(status) {
	case "finished", "success":
		return "success"
	case "failed", "error":
		return "failed"
	case "cancelled-by-user", "cancelled":
		return "cancelled"
	case "in_progress", "running":
		return "running"
	default:
		return "queued"
	}
}

func toDeployment(it deploymentItem) providers.Deployment {
	st := mapState(it.Status)
	log := joinLog(it.Logs)
	d := providers.Deployment{
		Ref: it.UUID, State: st, Stage: stageOf(st, log), Commit: it.Commit,
		StartedAt: parseTime(it.CreatedAt), FinishedAt: parseTime(it.FinishedAt),
	}
	if st == "failed" {
		d.FailedStage = failedStageOf(log)
	}
	return d
}

// ListDeployments devolve as publicações do app, as mais recentes primeiro.
func (a *Adapter) ListDeployments(ctx context.Context, app providers.RemoteApp, limit int) ([]providers.Deployment, error) {
	var res struct {
		Deployments []deploymentItem `json:"deployments"`
	}
	if err := a.http.Expect(ctx, "list_deployments", http.MethodGet, "/api/v1/deployments/applications/"+url.PathEscape(app.UUID), nil, &res); err != nil {
		return nil, err
	}
	n := len(res.Deployments)
	if limit > 0 && n > limit {
		n = limit
	}
	out := make([]providers.Deployment, 0, n)
	for _, it := range res.Deployments[:n] {
		out = append(out, toDeployment(it))
	}
	return out, nil
}

// joinLog transforma o log do Coolify (lista JSON de {output, hidden}) em texto simples. O Coolify marca como "hidden" a saída
// do build e os erros (é nela que está o motivo da falha), então as linhas ocultas entram; só o campo output é usado, nunca o
// comando executado, e os valores de segredos são mascarados por quem chama.
func joinLog(raw string) string {
	var entries []struct {
		Output string `json:"output"`
		Hidden bool   `json:"hidden"`
	}
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return strings.TrimSpace(raw)
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		if o := strings.TrimRight(e.Output, "\r\n"); o != "" {
			lines = append(lines, o)
		}
	}
	return strings.Join(lines, "\n")
}

// DeploymentLog devolve o texto da publicação a partir de offset (bytes).
func (a *Adapter) DeploymentLog(ctx context.Context, app providers.RemoteApp, ref string, offset int) (string, int, bool, error) {
	var it deploymentItem
	if err := a.http.Expect(ctx, "deployment_log", http.MethodGet, "/api/v1/deployments/"+url.PathEscape(ref), nil, &it); err != nil {
		return "", offset, false, err
	}
	text := joinLog(it.Logs)
	done := mapState(it.Status) != "queued" && mapState(it.Status) != "running"
	if offset < 0 || offset > len(text) {
		offset = len(text)
	}
	return text[offset:], len(text), done, nil
}
