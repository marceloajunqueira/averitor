// Package cloudflare implementa AccessProvider sobre o Cloudflare Zero Trust (Access): uma aplicação autoalojada por host de
// app, com uma política "Averitor: <app>" que libera os e-mails calculados pelo Averitor ou, no modo público, todo mundo.
// O túnel, o domínio e o provedor de identidade continuam sendo configurados no Cloudflare.
package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/averitor/averitor/internal/providers"
)

const (
	name        = "cloudflare"
	defaultBase = "https://api.cloudflare.com/client/v4"
	policyName  = "Averitor" // nome antigo, igual para todos os apps; ainda é reconhecido para adotar e renomear o que já existe
	maxPages    = 20
)

// Adapter fala com a API do Cloudflare com o token da conexão.
type Adapter struct {
	http     *providers.HTTP
	account  string
	duration string
}

// New é o construtor registrado no Registry. A configuração traz accountId e, opcionalmente, sessionDuration e baseUrl
// (usado em testes).
func New(cfg providers.Config) (providers.AccessProvider, error) {
	account := cfg.Setting("accountId")
	if account == "" {
		return nil, fmt.Errorf("conexão %q sem accountId", cfg.Name)
	}
	base := cfg.BaseURL
	if base == "" {
		base = defaultBase
	}
	dur := cfg.Setting("sessionDuration")
	if dur == "" {
		dur = "24h"
	}
	return &Adapter{account: account, duration: dur,
		http: providers.NewHTTP(name, base, http.Header{"Authorization": []string{"Bearer " + cfg.Token}})}, nil
}

// envelope é o formato de toda resposta da API do Cloudflare.
type envelope[T any] struct {
	Success bool `json:"success"`
	Result  T    `json:"result"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	ResultInfo struct {
		TotalPages int `json:"total_pages"`
	} `json:"result_info"`
}

func (e envelope[T]) failure() string {
	if len(e.Errors) > 0 {
		return e.Errors[0].Message
	}
	return "falha sem detalhe"
}

func (a *Adapter) appsPath() string { return "/accounts/" + url.PathEscape(a.account) + "/access/apps" }

type remoteApp struct {
	ID           string `json:"id"`
	Domain       string `json:"domain"`
	Name         string `json:"name"`
	Destinations []struct {
		URI string `json:"uri"`
	} `json:"destinations"`
}

type remotePolicy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// call envia a requisição e confere o envelope; status 404 devolve (false, nil) para o chamador decidir.
func call[T any](ctx context.Context, a *Adapter, op, method, path string, in any) (envelope[T], bool, error) {
	var env envelope[T]
	status, err := a.http.Do(ctx, op, method, path, in, &env)
	if err != nil {
		return env, false, err
	}
	if status == http.StatusNotFound {
		return env, false, nil
	}
	if status < 200 || status >= 300 || !env.Success {
		return env, false, &providers.Error{Code: providers.CodeConflict, Provider: name, Op: op, Err: fmt.Errorf("status %d: %s", status, providers.Redact(env.failure()))}
	}
	return env, true, nil
}

// Test confere o token e o acesso às aplicações do Access da conta.
func (a *Adapter) Test(ctx context.Context) error {
	_, ok, err := call[[]remoteApp](ctx, a, "test", http.MethodGet, a.appsPath()+"?per_page=1", nil)
	if err != nil {
		return err
	}
	if !ok {
		return &providers.Error{Code: providers.CodeNotFound, Provider: name, Op: "test", Err: fmt.Errorf("conta não encontrada")}
	}
	return nil
}

// findApp acha a aplicação do host (a de cur, se ainda existir, ou uma criada à mão para o mesmo host).
func (a *Adapter) findApp(ctx context.Context, host, id string) (string, error) {
	if id != "" {
		if env, ok, err := call[remoteApp](ctx, a, "get_app", http.MethodGet, a.appsPath()+"/"+url.PathEscape(id), nil); err != nil {
			return "", err
		} else if ok {
			return env.Result.ID, nil
		}
	}
	for page := 1; page <= maxPages; page++ {
		env, ok, err := call[[]remoteApp](ctx, a, "list_apps", http.MethodGet, fmt.Sprintf("%s?per_page=100&page=%d", a.appsPath(), page), nil)
		if err != nil || !ok {
			return "", err
		}
		for _, app := range env.Result {
			if strings.EqualFold(app.Domain, host) {
				return app.ID, nil
			}
			for _, d := range app.Destinations {
				if strings.EqualFold(d.URI, host) {
					return app.ID, nil
				}
			}
		}
		if page >= env.ResultInfo.TotalPages {
			break
		}
	}
	return "", nil
}

// policyLabel é o nome da política no Cloudflare: o do app (por exemplo "Averitor: orcamento"), para saber de quem ela é na lista de
// políticas da conta.
func policyLabel(spec providers.AccessSpec) string {
	n := []rune(strings.TrimSpace(spec.Name))
	if len(n) == 0 {
		return policyName
	}
	if len(n) > 200 {
		n = n[:200]
	}
	return string(n)
}

func policyBody(spec providers.AccessSpec) map[string]any {
	body := map[string]any{"name": policyLabel(spec), "precedence": 1}
	switch {
	case spec.Public:
		body["decision"], body["include"] = "bypass", []any{map[string]any{"everyone": map[string]any{}}}
	case len(spec.Emails) == 0 && len(spec.Domains) == 0:
		body["decision"], body["include"] = "deny", []any{map[string]any{"everyone": map[string]any{}}}
	default:
		rules := make([]any, 0, len(spec.Emails)+len(spec.Domains))
		for _, e := range spec.Emails {
			rules = append(rules, map[string]any{"email": map[string]any{"email": e}})
		}
		for _, d := range spec.Domains {
			rules = append(rules, map[string]any{"email_domain": map[string]any{"domain": d}})
		}
		body["decision"], body["include"] = "allow", rules
	}
	return body
}

// Ensure cria ou atualiza a aplicação do host e a política única dela, que leva o nome do app. Uma política criada por versões
// anteriores (chamada só "Averitor") é adotada e renomeada, nunca duplicada.
func (a *Adapter) Ensure(ctx context.Context, spec providers.AccessSpec, cur providers.RemoteAccess) (providers.RemoteAccess, error) {
	appID, err := a.findApp(ctx, spec.Host, cur.AppID)
	if err != nil {
		return cur, err
	}
	if appID == "" {
		env, ok, err := call[remoteApp](ctx, a, "create_app", http.MethodPost, a.appsPath(), map[string]any{
			"type": "self_hosted", "name": spec.Name, "domain": spec.Host, "session_duration": a.duration, "app_launcher_visible": false,
		})
		if err != nil {
			return cur, err
		}
		if !ok {
			return cur, &providers.Error{Code: providers.CodeNotFound, Provider: name, Op: "create_app", Err: fmt.Errorf("conta não encontrada")}
		}
		appID = env.Result.ID
		cur.PolicyID = ""
	} else if appID != cur.AppID {
		cur.PolicyID = "" // aplicação diferente da registrada: a política antiga não vale
	}
	cur.AppID = appID

	policies := a.appsPath() + "/" + url.PathEscape(appID) + "/policies"
	body := policyBody(spec)
	if cur.PolicyID == "" {
		env, ok, err := call[[]remotePolicy](ctx, a, "list_policies", http.MethodGet, policies, nil)
		if err != nil {
			return cur, err
		}
		if ok {
			label := policyLabel(spec)
			for _, p := range env.Result {
				if p.Name == label || p.Name == policyName {
					cur.PolicyID = p.ID
					break
				}
			}
		}
	}
	if cur.PolicyID != "" {
		_, ok, err := call[remotePolicy](ctx, a, "update_policy", http.MethodPut, policies+"/"+url.PathEscape(cur.PolicyID), body)
		if err != nil {
			return cur, err
		}
		if ok {
			return cur, nil
		}
	}
	env, ok, err := call[remotePolicy](ctx, a, "create_policy", http.MethodPost, policies, body)
	if err != nil {
		return cur, err
	}
	if !ok {
		return cur, &providers.Error{Code: providers.CodeNotFound, Provider: name, Op: "create_policy", Err: fmt.Errorf("aplicação não encontrada")}
	}
	cur.PolicyID = env.Result.ID
	return cur, nil
}

// Remove apaga a aplicação (e, com ela, a política); já não existir não é erro.
func (a *Adapter) Remove(ctx context.Context, cur providers.RemoteAccess) error {
	if cur.AppID == "" {
		return nil
	}
	_, _, err := call[json.RawMessage](ctx, a, "delete_app", http.MethodDelete, a.appsPath()+"/"+url.PathEscape(cur.AppID), nil)
	return err
}
