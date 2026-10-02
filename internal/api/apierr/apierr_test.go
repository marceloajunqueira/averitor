package apierr

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("corpo não é JSON: %v (%q)", err, rec.Body.String())
	}
	return m
}

func TestWriteAPIError(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(rec, Conflict(CodeWorkspaceInUse, map[string]any{"user": "Fulano"}))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d", rec.Code)
	}
	e := decode(t, rec)["error"].(map[string]any)
	if e["code"] != "workspace.in_use" || e["params"].(map[string]any)["user"] != "Fulano" {
		t.Fatalf("corpo inesperado: %v", e)
	}
}

func TestWriteHidesInternalErrors(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(rec, errors.New("senha do banco: hunter2"))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatal("erro interno não pode vazar detalhes")
	}
	if decode(t, rec)["error"].(map[string]any)["code"] != CodeInternal {
		t.Fatal("código deve ser internal")
	}
}

func TestWriteWrappedError(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(rec, errors.Join(errors.New("contexto"), NotFound()))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestBadRequestDefaultCode(t *testing.T) {
	if BadRequest("", nil).Code != CodeBadRequest {
		t.Fatal("código padrão esperado")
	}
}
