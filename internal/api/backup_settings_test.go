package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestBackupStorageSettingsAndTheConnectionThatServesIt(t *testing.T) {
	e := newAdminEnv(t, fakeValidator{})

	// o destino externo pede uma integração; a de outro tipo não serve
	if rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"backupStorage": "external"}); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"backupConnectionId"`) {
		t.Fatalf("externo sem integração = %d %s", rr.Code, rr.Body)
	}
	repo := decodeJSON[map[string]any](t, e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "repo", "provider": "gitea", "name": "Gitea", "config": map[string]any{"baseUrl": "https://g.acme"}, "credentials": "t"}))
	if rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"backupStorage": "both", "backupConnectionId": repo["id"]}); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"backupConnectionId"`) {
		t.Fatalf("integração de outro tipo = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"backupStorage": "nuvem"}); rr.Code != http.StatusBadRequest || !strings.Contains(rr.Body.String(), `"field":"backupStorage"`) {
		t.Fatalf("valor desconhecido = %d %s", rr.Code, rr.Body)
	}

	rr := e.call("POST", "/api/v1/connections", e.admin, map[string]any{"kind": "backup", "provider": "gdrive", "name": "Drive", "credentials": `{"client_id":"a","client_secret":"b","refresh_token":"c"}`})
	if rr.Code != http.StatusCreated || strings.Contains(rr.Body.String(), "refresh_token") {
		t.Fatalf("criar a integração de backup = %d %s", rr.Code, rr.Body)
	}
	drive := decodeJSON[map[string]any](t, rr)["id"].(string)

	if rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"backupStorage": "both", "backupConnectionId": drive}); rr.Code != http.StatusOK {
		t.Fatalf("salvar = %d %s", rr.Code, rr.Body)
	}
	got := decodeJSON[map[string]any](t, e.call("GET", "/api/v1/settings", e.admin, nil))
	if got["backupStorage"] != "both" || got["backupConnectionId"] != drive {
		t.Fatalf("settings = %+v", got)
	}

	// a integração em uso como destino não pode ser apagada
	if rr := e.call("DELETE", "/api/v1/connections/"+drive, e.admin, nil); rr.Code != http.StatusConflict || !strings.Contains(rr.Body.String(), "connection.backup_in_use") {
		t.Fatalf("apagar em uso = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("PUT", "/api/v1/settings", e.admin, map[string]any{"backupStorage": "local", "backupConnectionId": drive}); rr.Code != http.StatusOK {
		t.Fatalf("voltar ao local = %d %s", rr.Code, rr.Body)
	}
	if rr := e.call("DELETE", "/api/v1/connections/"+drive, e.admin, nil); rr.Code != http.StatusNoContent {
		t.Fatalf("apagar livre = %d %s", rr.Code, rr.Body)
	}
}
