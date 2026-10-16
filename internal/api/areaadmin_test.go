package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/users"
)

func TestAreaAdminManagesOnlyTheirAreas(t *testing.T) {
	e, areaA, recipe := setupAppEnv(t)
	ctx := context.Background()
	areaB := decodeJSON[idJSON](t, e.call("POST", "/api/v1/areas", e.admin, map[string]any{"name": "Vendas"})).ID
	if rr := e.call("PUT", "/api/v1/recipes/"+recipe+"/areas", e.admin, map[string]any{"areaIds": []string{areaA, areaB}}); rr.Code != http.StatusNoContent {
		t.Fatalf("receita nas áreas = %d %s", rr.Code, rr.Body)
	}
	lead := e.mkUser("lead@acme.com", users.RoleUser)
	leadUser, err := e.users.GetByEmail(ctx, e.org, "lead@acme.com")
	if err != nil {
		t.Fatal(err)
	}

	appA := decodeJSON[idJSON](t, e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "app-a", "areaId": areaA, "recipeId": recipe})).ID
	appB := decodeJSON[idJSON](t, e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "app-b", "areaId": areaB, "recipeId": recipe})).ID

	// sem ser admin de área, nada de administração
	if rr := e.call("GET", "/api/v1/apps", lead, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("user comum listando apps = %d", rr.Code)
	}
	if rr := e.call("PUT", "/api/v1/areas/"+areaA+"/members/"+leadUser.ID, e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("entrar na área = %d", rr.Code)
	}
	if rr := e.call("GET", "/api/v1/apps", lead, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("só membro listando apps = %d", rr.Code)
	}
	if rr := e.call("PUT", "/api/v1/areas/"+areaA+"/members/"+leadUser.ID+"/admin", lead, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("admin de área não se promove sozinho = %d", rr.Code)
	}
	if rr := e.call("PUT", "/api/v1/areas/"+areaA+"/members/"+leadUser.ID+"/admin", e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("virar admin da área = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", "/api/v1/areas/"+areaB+"/members/"+leadUser.ID+"/admin", e.admin, nil); rr.Code != http.StatusNotFound {
		t.Fatalf("admin de uma área em que não é membro = %d", rr.Code)
	}

	if me := e.call("GET", "/api/v1/me", lead, nil); !strings.Contains(me.Body.String(), `"adminAreaIds":["`+areaA+`"]`) {
		t.Fatalf("/me = %s", me.Body)
	}

	// só vê e mexe nos apps da área dele
	list := e.call("GET", "/api/v1/apps", lead, nil)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"name":"app-a"`) || strings.Contains(list.Body.String(), `"name":"app-b"`) {
		t.Fatalf("lista do admin de área = %d %s", list.Code, list.Body)
	}
	if rr := e.call("GET", "/api/v1/apps/"+appA, lead, nil); rr.Code != http.StatusOK {
		t.Fatalf("app da área = %d", rr.Code)
	}
	for _, p := range []string{"/api/v1/apps/" + appB, "/api/v1/apps/" + appB + "/log"} {
		if rr := e.call("GET", p, lead, nil); rr.Code != http.StatusForbidden {
			t.Errorf("%s de outra área = %d", p, rr.Code)
		}
	}
	if rr := e.call("POST", "/api/v1/apps/"+appB+"/retry", lead, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("retry de app de outra área = %d", rr.Code)
	}
	if rr := e.call("POST", "/api/v1/apps", lead, map[string]any{"name": "app-b2", "areaId": areaB, "recipeId": recipe}); rr.Code != http.StatusForbidden {
		t.Fatalf("criar app em outra área = %d", rr.Code)
	}
	if rr := e.call("POST", "/api/v1/apps", lead, map[string]any{"name": "app-a2", "areaId": areaA, "recipeId": recipe}); rr.Code != http.StatusAccepted {
		t.Fatalf("criar app na própria área = %d %s", rr.Code, rr.Body)
	}

	// áreas e Receitas: só as dele, e a Receita sem o conteúdo
	if rr := e.call("GET", "/api/v1/areas", lead, nil); !strings.Contains(rr.Body.String(), `"name":"Financeiro"`) || strings.Contains(rr.Body.String(), "Vendas") {
		t.Fatalf("áreas do admin de área = %s", rr.Body)
	}
	if rr := e.call("GET", "/api/v1/recipes", lead, nil); !strings.Contains(rr.Body.String(), `"name":"Web"`) || strings.Contains(rr.Body.String(), areaB) || strings.Contains(rr.Body.String(), "compose.yaml") {
		t.Fatalf("receitas do admin de área = %s", rr.Body)
	}

	// o resto da administração continua só do admin
	for _, p := range []string{"/api/v1/settings", "/api/v1/connections", "/api/v1/users", "/api/v1/audit", "/api/v1/operations", "/api/v1/alerts"} {
		if rr := e.call("GET", p, lead, nil); rr.Code != http.StatusForbidden {
			t.Errorf("%s = %d", p, rr.Code)
		}
	}
	if rr := e.call("POST", "/api/v1/areas", lead, map[string]any{"name": "Nova"}); rr.Code != http.StatusForbidden {
		t.Fatalf("criar área = %d", rr.Code)
	}
	if rr := e.call("PATCH", "/api/v1/apps/"+appA, lead, map[string]any{"terminalEnabled": true}); rr.Code != http.StatusForbidden {
		t.Fatalf("liberar terminal = %d", rr.Code)
	}

	// tirar o papel fecha o acesso
	if rr := e.call("DELETE", "/api/v1/areas/"+areaA+"/members/"+leadUser.ID+"/admin", e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("tirar admin de área = %d", rr.Code)
	}
	if rr := e.call("GET", "/api/v1/apps", lead, nil); rr.Code != http.StatusForbidden {
		t.Fatalf("depois de perder o papel = %d", rr.Code)
	}
}

func TestAIKeysAreLinkedToAreas(t *testing.T) {
	e, areaA, recipe := setupAppEnv(t)
	ctx := context.Background()
	areaB := decodeJSON[idJSON](t, e.call("POST", "/api/v1/areas", e.admin, map[string]any{"name": "Vendas"})).ID
	lead := e.mkUser("lead@acme.com", users.RoleUser)
	leadUser, err := e.users.GetByEmail(ctx, e.org, "lead@acme.com")
	if err != nil {
		t.Fatal(err)
	}
	e.call("PUT", "/api/v1/areas/"+areaA+"/members/"+leadUser.ID, e.admin, nil)
	e.call("PUT", "/api/v1/areas/"+areaA+"/members/"+leadUser.ID+"/admin", e.admin, nil)

	mk := func(name string, areaIDs []string) string {
		body := map[string]any{"name": name, "baseUrl": "https://llm/v1", "model": "m", "apiKey": "sk-" + name}
		if areaIDs != nil {
			body["areaIds"] = areaIDs
		}
		rr := e.call("POST", "/api/v1/ai-keys", e.admin, body)
		if rr.Code != http.StatusCreated {
			t.Fatalf("criar chave %s = %d %s", name, rr.Code, rr.Body)
		}
		return decodeJSON[struct {
			ID      string   `json:"id"`
			AreaIDs []string `json:"areaIds"`
		}](t, rr).ID
	}
	keyA := mk("chave-a", []string{areaA})
	keyB := mk("chave-b", []string{areaB})
	keyAdmin := mk("chave-admin", nil)

	if rr := e.call("POST", "/api/v1/ai-keys", e.admin, map[string]any{"name": "ruim", "baseUrl": "https://llm/v1", "apiKey": "x", "areaIds": []string{"nao-existe"}}); rr.Code != http.StatusBadRequest {
		t.Fatalf("área inexistente = %d %s", rr.Code, rr.Body)
	}

	// o admin vê tudo, com as áreas de cada chave
	all := e.call("GET", "/api/v1/ai-keys", e.admin, nil)
	for _, name := range []string{"chave-a", "chave-b", "chave-admin"} {
		if !strings.Contains(all.Body.String(), name) {
			t.Fatalf("admin não vê %s: %s", name, all.Body)
		}
	}
	// o admin de área só vê as ligadas à área dele
	mine := e.call("GET", "/api/v1/ai-keys", lead, nil)
	if mine.Code != http.StatusOK || !strings.Contains(mine.Body.String(), "chave-a") || strings.Contains(mine.Body.String(), "chave-b") || strings.Contains(mine.Body.String(), "chave-admin") || strings.Contains(mine.Body.String(), "sk-") {
		t.Fatalf("chaves do admin de área = %d %s", mine.Code, mine.Body)
	}
	if rr := e.call("POST", "/api/v1/ai-keys", lead, map[string]any{"name": "x", "baseUrl": "https://llm/v1", "apiKey": "x"}); rr.Code != http.StatusForbidden {
		t.Fatalf("admin de área criando chave = %d", rr.Code)
	}

	// só usa as chaves da área ao criar e ao trocar a chave de um app
	create := func(name, key string) int {
		return e.call("POST", "/api/v1/apps", lead, map[string]any{"name": name, "areaId": areaA, "recipeId": recipe, "aiKeyId": key}).Code
	}
	if code := create("com-chave-a", keyA); code != http.StatusAccepted {
		t.Fatalf("chave da área = %d", code)
	}
	for _, k := range []string{keyB, keyAdmin} {
		if code := create("com-"+k, k); code != http.StatusForbidden {
			t.Fatalf("chave alheia %s = %d", k, code)
		}
	}
	app := decodeJSON[idJSON](t, e.call("POST", "/api/v1/apps", e.admin, map[string]any{"name": "do-admin", "areaId": areaA, "recipeId": recipe})).ID
	if rr := e.call("PATCH", "/api/v1/apps/"+app, lead, map[string]any{"aiKeyId": keyB}); rr.Code != http.StatusForbidden {
		t.Fatalf("trocar para chave alheia = %d", rr.Code)
	}
	if rr := e.call("PATCH", "/api/v1/apps/"+app, lead, map[string]any{"aiKeyId": keyA}); rr.Code != http.StatusNoContent {
		t.Fatalf("trocar para chave da área = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PATCH", "/api/v1/apps/"+app, e.admin, map[string]any{"aiKeyId": keyAdmin}); rr.Code != http.StatusNoContent {
		t.Fatalf("admin usa qualquer chave = %d %s", rr.Code, rr.Body)
	}

	// manter as áreas quando a alteração não manda a lista; esvaziar quando manda vazia
	if rr := e.call("PATCH", "/api/v1/ai-keys/"+keyA, e.admin, map[string]any{"name": "chave-a2", "baseUrl": "https://llm/v1", "model": "m"}); rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), areaA) {
		t.Fatalf("alterar sem areaIds = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PATCH", "/api/v1/ai-keys/"+keyA, e.admin, map[string]any{"name": "chave-a2", "baseUrl": "https://llm/v1", "model": "m", "areaIds": []string{}}); rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), areaA) {
		t.Fatalf("alterar com areaIds vazio = %d %s", rr.Code, rr.Body)
	}
}
