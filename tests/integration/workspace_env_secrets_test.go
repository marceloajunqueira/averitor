package integration

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/appenv"
	"github.com/averitor/averitor/internal/recipes"
	"github.com/averitor/averitor/internal/secrets"
)

// O ambiente de qualquer agente não recebe as variáveis da publicação (internal/appenv) nem os valores que a pessoa
// definiu: nem no Env do contêiner, nem nos arquivos montados, nem na auditoria (FR-026).
func TestWorkspaceNeverReceivesPublicationVariables(t *testing.T) {
	const canary = "valor-secreto-da-publicacao-9f3a"
	for _, agent := range []string{recipes.AgentZoo, recipes.AgentCopilot, recipes.AgentOpenCode} {
		e := newWSEnv(t)
		e.useAgent(t, agent)
		sl, _ := secrets.New(bytes.Repeat([]byte{9}, 32))
		repo := appenv.NewRepo(e.d, sl)
		if err := repo.Create(e.ctx, e.org, e.app.ID, e.admin.ID, "DATABASE_URL", canary, true); err != nil {
			t.Fatal(err)
		}
		if err := repo.Create(e.ctx, e.org, e.app.ID, e.admin.ID, "FEATURE_FLAG", canary+"-b", false); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.Open(e.ctx, e.maria, e.app.ID); err != nil {
			t.Fatalf("%s: %v", agent, err)
		}
		spec := e.dock.started[e.app.ID]
		for _, kv := range spec.Env {
			if strings.Contains(kv, canary) || strings.HasPrefix(kv, "DATABASE_URL=") || strings.HasPrefix(kv, "FEATURE_FLAG=") {
				t.Errorf("%s: variável da publicação no Env: %q", agent, kv)
			}
		}
		_ = filepath.WalkDir(e.dock.LocalRunDir(e.app.ID), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if data, _ := os.ReadFile(path); bytes.Contains(data, []byte(canary)) {
				t.Errorf("%s: %s contém variável da publicação", agent, path)
			}
			return nil
		})
		rows, err := e.d.Read.Query(`SELECT COALESCE(details, '') FROM audit_log`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var details string
			_ = rows.Scan(&details)
			if strings.Contains(details, canary) {
				t.Errorf("%s: valor da variável na auditoria: %s", agent, details)
			}
		}
		_ = rows.Close()
	}
}
