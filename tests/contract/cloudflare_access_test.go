package contract

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/providers/access/cloudflare"
)

const cfAccount = "0123456789abcdef0123456789abcdef"

// fakeCloudflare imita só as rotas do Access usadas pelo adaptador (aplicações e políticas por aplicação).
type fakeCloudflare struct {
	mu       sync.Mutex
	apps     map[string]map[string]any
	policies map[string][]map[string]any
	next     int
	calls    []string
}

func newFakeCloudflare() (*fakeCloudflare, *httptest.Server) {
	f := &fakeCloudflare{apps: map[string]map[string]any{}, policies: map[string][]map[string]any{}}
	return f, httptest.NewServer(f)
}

func cfOK(w http.ResponseWriter, result any, totalPages int) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "result": result, "result_info": map[string]any{"total_pages": totalPages}})
}

func cfFail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []any{map[string]any{"code": 1000, "message": msg}}})
}

func (f *fakeCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	if r.Header.Get("Authorization") != "Bearer tok" {
		cfFail(w, http.StatusForbidden, "token inválido")
		return
	}
	base := "/accounts/" + cfAccount + "/access/apps"
	if !strings.HasPrefix(r.URL.Path, base) {
		cfFail(w, http.StatusNotFound, "conta não encontrada")
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, base), "/")
	parts := []string{}
	if rest != "" {
		parts = strings.Split(rest, "/")
	}
	switch {
	case len(parts) == 0 && r.Method == "GET":
		list := []any{}
		for _, a := range f.apps {
			list = append(list, a)
		}
		cfOK(w, list, 1)
	case len(parts) == 0 && r.Method == "POST":
		if body["type"] != "self_hosted" || body["domain"] == "" {
			cfFail(w, http.StatusBadRequest, "corpo inválido")
			return
		}
		f.next++
		id := fmt.Sprintf("app-%d", f.next)
		a := map[string]any{"id": id, "name": body["name"], "domain": body["domain"], "session_duration": body["session_duration"]}
		f.apps[id] = a
		cfOK(w, a, 1)
	case len(parts) == 1 && r.Method == "GET":
		if a, ok := f.apps[parts[0]]; ok {
			cfOK(w, a, 1)
			return
		}
		cfFail(w, http.StatusNotFound, "aplicação não encontrada")
	case len(parts) == 1 && r.Method == "DELETE":
		delete(f.apps, parts[0])
		delete(f.policies, parts[0])
		cfOK(w, map[string]any{"id": parts[0]}, 1)
	case len(parts) == 2 && parts[1] == "policies" && r.Method == "GET":
		list := []any{}
		for _, p := range f.policies[parts[0]] {
			list = append(list, p)
		}
		cfOK(w, list, 1)
	case len(parts) == 2 && parts[1] == "policies" && r.Method == "POST":
		if _, ok := f.apps[parts[0]]; !ok {
			cfFail(w, http.StatusNotFound, "aplicação não encontrada")
			return
		}
		f.next++
		p := map[string]any{"id": fmt.Sprintf("pol-%d", f.next), "name": body["name"], "decision": body["decision"], "include": body["include"]}
		f.policies[parts[0]] = append(f.policies[parts[0]], p)
		cfOK(w, p, 1)
	case len(parts) == 3 && parts[1] == "policies" && r.Method == "PUT":
		for _, p := range f.policies[parts[0]] {
			if p["id"] == parts[2] {
				p["decision"], p["include"], p["name"] = body["decision"], body["include"], body["name"]
				cfOK(w, p, 1)
				return
			}
		}
		cfFail(w, http.StatusNotFound, "política não encontrada")
	default:
		cfFail(w, http.StatusNotFound, "rota "+r.Method+" "+r.URL.Path)
	}
}

func cfAdapter(t *testing.T, url, token string) providers.AccessProvider {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"accountId": cfAccount, "sessionDuration": "12h"})
	p, err := cloudflare.New(providers.Config{Name: "cf", BaseURL: url, Token: token, Raw: raw})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func includeEmails(t *testing.T, p map[string]any) []string {
	t.Helper()
	var out []string
	for _, r := range p["include"].([]any) {
		m := r.(map[string]any)
		if e, ok := m["email"].(map[string]any); ok {
			out = append(out, e["email"].(string))
		}
	}
	return out
}

func TestCloudflareEnsureCreatesTheAppAndAllowPolicyAndIsIdempotent(t *testing.T) {
	f, srv := newFakeCloudflare()
	defer srv.Close()
	p := cfAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	if err := p.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}
	spec := providers.AccessSpec{Name: "Averitor: orcamento", Host: "orcamento.apps.acme.com", Emails: []string{"admin@acme.com", "maria@acme.com"}}
	cur, err := p.Ensure(ctx, spec, providers.RemoteAccess{})
	if err != nil || cur.AppID == "" || cur.PolicyID == "" {
		t.Fatalf("criar: %+v %v", cur, err)
	}
	app := f.apps[cur.AppID]
	if app["domain"] != spec.Host || app["session_duration"] != "12h" {
		t.Fatalf("aplicação = %+v", app)
	}
	pol := f.policies[cur.AppID]
	if len(pol) != 1 || pol[0]["decision"] != "allow" || strings.Join(includeEmails(t, pol[0]), ",") != "admin@acme.com,maria@acme.com" {
		t.Fatalf("política = %+v", pol)
	}

	// trocar a lista atualiza a mesma política; repetir não duplica nada
	spec.Emails = []string{"admin@acme.com", "joao@acme.com"}
	again, err := p.Ensure(ctx, spec, cur)
	if err != nil || again != cur {
		t.Fatalf("atualizar: %+v %v", again, err)
	}
	if _, err := p.Ensure(ctx, spec, again); err != nil {
		t.Fatal(err)
	}
	if len(f.apps) != 1 || len(f.policies[cur.AppID]) != 1 || strings.Join(includeEmails(t, f.policies[cur.AppID][0]), ",") != "admin@acme.com,joao@acme.com" {
		t.Fatalf("estado = %+v %+v", f.apps, f.policies)
	}
}

func TestCloudflarePublicIsBypassAndNoEmailsDeniesEveryone(t *testing.T) {
	f, srv := newFakeCloudflare()
	defer srv.Close()
	p := cfAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	cur, err := p.Ensure(ctx, providers.AccessSpec{Name: "n", Host: "a.apps.acme.com", Public: true}, providers.RemoteAccess{})
	if err != nil {
		t.Fatal(err)
	}
	pol := f.policies[cur.AppID][0]
	rule := pol["include"].([]any)[0].(map[string]any)
	if _, everyone := rule["everyone"]; pol["decision"] != "bypass" || !everyone {
		t.Fatalf("público = %+v", pol)
	}
	if _, err := p.Ensure(ctx, providers.AccessSpec{Name: "n", Host: "a.apps.acme.com"}, cur); err != nil {
		t.Fatal(err)
	}
	if got := f.policies[cur.AppID][0]; got["decision"] != "deny" {
		t.Fatalf("sem ninguém na lista deve negar a todos, nunca liberar: %+v", got)
	}
}

func TestCloudflareAdoptsAnAppCreatedByHandAndRecreatesOneDeletedThere(t *testing.T) {
	f, srv := newFakeCloudflare()
	defer srv.Close()
	p := cfAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	f.apps["manual-1"] = map[string]any{"id": "manual-1", "name": "feito à mão", "domain": "Orcamento.apps.acme.com"}
	spec := providers.AccessSpec{Name: "Averitor: orcamento", Host: "orcamento.apps.acme.com", Emails: []string{"admin@acme.com"}}
	cur, err := p.Ensure(ctx, spec, providers.RemoteAccess{})
	if err != nil || cur.AppID != "manual-1" || len(f.apps) != 1 {
		t.Fatalf("adotar: %+v %v apps=%d", cur, err, len(f.apps))
	}
	// apagada no Cloudflare: o próximo Ensure recria e devolve os novos ids
	delete(f.apps, "manual-1")
	delete(f.policies, "manual-1")
	re, err := p.Ensure(ctx, spec, cur)
	if err != nil || re.AppID == "" || re.AppID == "manual-1" || re.PolicyID == cur.PolicyID {
		t.Fatalf("recriar: %+v %v", re, err)
	}
	if len(f.apps) != 1 || len(f.policies[re.AppID]) != 1 {
		t.Fatalf("estado = %+v %+v", f.apps, f.policies)
	}
}

func TestCloudflareRemoveAndErrors(t *testing.T) {
	f, srv := newFakeCloudflare()
	defer srv.Close()
	ctx := context.Background()
	p := cfAdapter(t, srv.URL, "tok")
	cur, _ := p.Ensure(ctx, providers.AccessSpec{Name: "n", Host: "a.apps.acme.com", Emails: []string{"a@acme.com"}}, providers.RemoteAccess{})
	if err := p.Remove(ctx, cur); err != nil || len(f.apps) != 0 {
		t.Fatalf("remover: %v apps=%d", err, len(f.apps))
	}
	if err := p.Remove(ctx, cur); err != nil {
		t.Fatalf("remover de novo não é erro: %v", err)
	}
	if err := p.Remove(ctx, providers.RemoteAccess{}); err != nil {
		t.Fatalf("nada a remover: %v", err)
	}

	bad := cfAdapter(t, srv.URL, "errado")
	if err := bad.Test(ctx); providers.CodeOf(err) != providers.CodeCredentialsInvalid {
		t.Fatalf("token inválido = %v", err)
	}
	if _, err := bad.Ensure(ctx, providers.AccessSpec{Host: "x"}, providers.RemoteAccess{}); err == nil {
		t.Fatal("token inválido deve falhar")
	}
	if strings.Contains(fmt.Sprint(f.calls), "errado") {
		t.Fatal("o token não pode aparecer nas chamadas registradas")
	}
}

// A política leva o nome do app, para saber de quem ela é na lista do Cloudflare; as criadas por versões antigas (todas "Averitor")
// são adotadas e renomeadas, nunca duplicadas.
func TestCloudflareNamesThePolicyAfterTheAppAndRenamesTheOldOnes(t *testing.T) {
	f, srv := newFakeCloudflare()
	defer srv.Close()
	p := cfAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	spec := providers.AccessSpec{Name: "Averitor: orcamento", Host: "orcamento.apps.acme.com", Emails: []string{"admin@acme.com"}}
	cur, err := p.Ensure(ctx, spec, providers.RemoteAccess{})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.policies[cur.AppID][0]["name"]; got != "Averitor: orcamento" {
		t.Fatalf("nome da política = %v", got)
	}

	// uma política antiga, só "Averitor", conhecida pelo id: é renomeada no lugar
	f.policies[cur.AppID][0]["name"] = "Averitor"
	if _, err := p.Ensure(ctx, spec, cur); err != nil {
		t.Fatal(err)
	}
	if got := f.policies[cur.AppID][0]["name"]; got != "Averitor: orcamento" || len(f.policies[cur.AppID]) != 1 {
		t.Fatalf("depois de renomear: %v (%d políticas)", got, len(f.policies[cur.AppID]))
	}

	// sem o id guardado, a política antiga é achada pelo nome antigo e renomeada, sem criar outra
	f.policies[cur.AppID][0]["name"] = "Averitor"
	adopted, err := p.Ensure(ctx, spec, providers.RemoteAccess{AppID: cur.AppID})
	if err != nil || adopted.PolicyID != cur.PolicyID {
		t.Fatalf("adotar: %+v %v", adopted, err)
	}
	if got := f.policies[cur.AppID][0]["name"]; got != "Averitor: orcamento" || len(f.policies[cur.AppID]) != 1 {
		t.Fatalf("depois de adotar: %v (%d políticas)", got, len(f.policies[cur.AppID]))
	}

	// dois apps ficam com nomes diferentes
	other, err := p.Ensure(ctx, providers.AccessSpec{Name: "Averitor: relatorio", Host: "relatorio.apps.acme.com", Emails: []string{"a@acme.com"}}, providers.RemoteAccess{})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.policies[other.AppID][0]["name"]; got != "Averitor: relatorio" {
		t.Fatalf("segundo app = %v", got)
	}
}
