package db

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// TestAIKeysMigrationMovesLegacySettings aplica as migrações antigas, grava o estado de antes (modelo de IA e sufixo de
// domínio nas configurações) e confere que a 0006 leva isso para ai_keys, para os apps e para a conexão de publicação.
func TestAIKeysMigrationMovesLegacySettings(t *testing.T) {
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "legacy.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)

	files, _ := filepath.Glob("migrations/*.sql")
	sort.Strings(files)
	var last string
	for _, f := range files {
		if strings.HasSuffix(f, "0006_ai_keys_integrations.sql") {
			last = f
			break
		}
		body, _ := os.ReadFile(f)
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if last == "" {
		t.Fatal("migração 0006 não encontrada")
	}
	for _, q := range []string{
		`INSERT INTO orgs (id, name, created_at) VALUES ('o1', 'Acme', 'x')`,
		`INSERT INTO org_settings (org_id, key, value) VALUES ('o1', 'general', CAST('{"domainSuffix":"apps.acme.com","ai":{"baseUrl":"https://llm/v1","model":"m","contextWindow":64000,"supportsImages":true}}' AS BLOB))`,
		`INSERT INTO org_settings (org_id, key, value) VALUES ('o1', 'ai_api_key', X'AABBCC')`,
		`INSERT INTO areas (id, org_id, name, slug, created_at) VALUES ('a1', 'o1', 'F', 'f', 'x')`,
		`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c1', 'o1', 'repo', 'gitea', 'g', '{}')`,
		`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c2', 'o1', 'publisher', 'coolify', 'p', '{"baseUrl":"https://c"}')`,
		`INSERT INTO recipes (id, org_id, name, created_at) VALUES ('r1', 'o1', 'R', 'x')`,
		`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, created_at) VALUES ('v1', 'r1', 1, 'c1', 'c2', 'x')`,
		`INSERT INTO apps (id, org_id, area_id, recipe_id, recipe_version_id, name, created_at) VALUES ('app1', 'o1', 'a1', 'r1', 'v1', 'orcamento', 'x')`,
	} {
		if _, err := raw.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	body, _ := os.ReadFile(last)
	if _, err := raw.Exec(string(body)); err != nil {
		t.Fatalf("0006: %v", err)
	}

	var name, base, model string
	var window, images int
	var enc []byte
	if err := raw.QueryRow(`SELECT name, base_url, model, context_window, supports_images, api_key_enc FROM ai_keys WHERE org_id='o1'`).
		Scan(&name, &base, &model, &window, &images, &enc); err != nil {
		t.Fatal(err)
	}
	if name != "Chave padrão" || base != "https://llm/v1" || model != "m" || window != 64000 || images != 1 || len(enc) != 3 {
		t.Fatalf("chave migrada = %q %q %q %d %d %x", name, base, model, window, images, enc)
	}
	var appKey, cfg string
	_ = raw.QueryRow(`SELECT COALESCE(ai_key_id, '') FROM apps WHERE id='app1'`).Scan(&appKey)
	if appKey == "" {
		t.Fatal("o app existente deve apontar para a chave migrada")
	}
	_ = raw.QueryRow(`SELECT json_extract(config, '$.domainSuffix') FROM connections WHERE id='c2'`).Scan(&cfg)
	if cfg != "apps.acme.com" {
		t.Fatalf("sufixo na conexão de publicação = %q", cfg)
	}
	var left int
	_ = raw.QueryRow(`SELECT COUNT(1) FROM org_settings WHERE key='ai_api_key'`).Scan(&left)
	if left != 0 {
		t.Fatal("o segredo antigo deve sair das configurações")
	}
}

// TestDefaultComposeMigrationReplacesOnlyTheOriginalText confere que a 0009 troca "ports" por "expose" na Receita
// padrão intacta e não mexe em uma Receita editada.
func TestDefaultComposeMigrationReplacesOnlyTheOriginalText(t *testing.T) {
	raw, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "legacy.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	raw.SetMaxOpenConns(1)

	files, _ := filepath.Glob("migrations/*.sql")
	sort.Strings(files)
	var last string
	for _, f := range files {
		if strings.HasSuffix(f, "0009_default_compose_expose.sql") {
			last = f
			break
		}
		body, _ := os.ReadFile(f)
		if _, err := raw.Exec(string(body)); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	if last == "" {
		t.Fatal("migração 0009 não encontrada")
	}
	original, _ := json.Marshal([]map[string]string{{"path": "compose.yaml", "content": "services:\n  app:\n    build: .\n    ports:\n      - \"8501:8501\"\n    restart: unless-stopped\n"}})
	edited, _ := json.Marshal([]map[string]string{{"path": "compose.yaml", "content": "services:\n  app:\n    ports:\n      - \"8501:8501\"\n    environment: {A: b}\n"}})
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO orgs (id, name, created_at) VALUES ('o1', 'Acme', 'x')`, nil},
		{`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c1', 'o1', 'repo', 'gitea', 'g', '{}')`, nil},
		{`INSERT INTO connections (id, org_id, kind, provider, name, config) VALUES ('c2', 'o1', 'publisher', 'coolify', 'p', '{}')`, nil},
		{`INSERT INTO recipes (id, org_id, name, created_at) VALUES ('r1', 'o1', 'R', 'x')`, nil},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, initial_files, created_at) VALUES ('v1', 'r1', 1, 'c1', 'c2', ?, 'x')`, []any{string(original)}},
		{`INSERT INTO recipe_versions (id, recipe_id, version, repo_connection_id, publisher_connection_id, initial_files, created_at) VALUES ('v2', 'r1', 2, 'c1', 'c2', ?, 'x')`, []any{string(edited)}},
	} {
		if _, err := raw.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("%s: %v", q.sql, err)
		}
	}
	body, _ := os.ReadFile(last)
	if _, err := raw.Exec(string(body)); err != nil {
		t.Fatalf("0009: %v", err)
	}
	var v1, v2 string
	_ = raw.QueryRow(`SELECT initial_files FROM recipe_versions WHERE id='v1'`).Scan(&v1)
	_ = raw.QueryRow(`SELECT initial_files FROM recipe_versions WHERE id='v2'`).Scan(&v2)
	if strings.Contains(v1, "8501:8501") || !strings.Contains(v1, "expose") {
		t.Fatalf("a Receita intacta deveria usar expose: %s", v1)
	}
	if v2 != string(edited) {
		t.Fatalf("a Receita editada não pode mudar: %s", v2)
	}
}
