package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func validEnv() map[string]string {
	return map[string]string{
		"PUBLIC_URL":            "https://averitor.example.com/",
		"BOOTSTRAP_ADMIN_EMAIL": "Admin@Example.com",
		"SECRET_KEY":            base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"OIDC_ISSUER":           "https://gitea.example.com",
		"OIDC_CLIENT_ID":        "id",
		"OIDC_CLIENT_SECRET":    "secret",
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.DataDir != "/data" || c.DataHostPath != "/data" || c.WorkspaceUID != 1000 {
		t.Fatalf("padrões inesperados: %+v", c)
	}
	if c.PublicURL != "https://averitor.example.com" {
		t.Fatalf("PublicURL não normalizada: %q", c.PublicURL)
	}
	if c.BootstrapAdminEmail != "admin@example.com" {
		t.Fatalf("e-mail do admin deve ficar em minúsculas: %q", c.BootstrapAdminEmail)
	}
	if len(c.SecretKey) != 32 {
		t.Fatalf("chave deve ter 32 bytes, tem %d", len(c.SecretKey))
	}
}

func TestLoadPublishedBackupConcurrency(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil || c.PublishedBackupConcurrency != 1 {
		t.Fatalf("padrão = %d, %v", c.PublishedBackupConcurrency, err)
	}
	m := validEnv()
	m["PUBLISHED_BACKUP_CONCURRENCY"] = "3"
	if c, err = Load(env(m)); err != nil || c.PublishedBackupConcurrency != 3 {
		t.Fatalf("3 = %d, %v", c.PublishedBackupConcurrency, err)
	}
}

func TestLoadHostPathOverride(t *testing.T) {
	m := validEnv()
	m["DATA_HOST_PATH"] = "/srv/averitor"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.DataHostPath != "/srv/averitor" {
		t.Fatalf("DataHostPath = %q", c.DataHostPath)
	}
}

func TestLoadEnabledAgents(t *testing.T) {
	m := validEnv()
	if c, _ := Load(env(m)); len(c.EnabledAgents) != 0 {
		t.Fatalf("sem a variável nenhum agente em validação é liberado: %v", c.EnabledAgents)
	}
	m["ENABLE_AGENTS"] = " opencode, ,outro "
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.EnabledAgents) != 2 || c.EnabledAgents[0] != "opencode" || c.EnabledAgents[1] != "outro" {
		t.Fatalf("EnabledAgents = %v", c.EnabledAgents)
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	cases := map[string]func(map[string]string){
		"chave curta":            func(m map[string]string) { m["SECRET_KEY"] = "abc" },
		"url invalida":           func(m map[string]string) { m["PUBLIC_URL"] = "averitor" },
		"sem email":              func(m map[string]string) { delete(m, "BOOTSTRAP_ADMIN_EMAIL") },
		"uid invalido":           func(m map[string]string) { m["WORKSPACE_UID"] = "0" },
		"sem oidc":               func(m map[string]string) { delete(m, "OIDC_ISSUER") },
		"email sem @":            func(m map[string]string) { m["BOOTSTRAP_ADMIN_EMAIL"] = "admin" },
		"backup publicado zero":  func(m map[string]string) { m["PUBLISHED_BACKUP_CONCURRENCY"] = "0" },
		"backup publicado 5":     func(m map[string]string) { m["PUBLISHED_BACKUP_CONCURRENCY"] = "5" },
		"backup publicado texto": func(m map[string]string) { m["PUBLISHED_BACKUP_CONCURRENCY"] = "x" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			m := validEnv()
			mutate(m)
			if _, err := Load(env(m)); err == nil {
				t.Fatal("esperava erro")
			}
		})
	}
}

func TestLoadReportsAllMissing(t *testing.T) {
	_, err := Load(env(map[string]string{}))
	if err == nil {
		t.Fatal("esperava erro")
	}
	for _, k := range []string{"PUBLIC_URL", "SECRET_KEY", "OIDC_ISSUER"} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("erro não cita %s: %v", k, err)
		}
	}
}

func TestLoginCanBeConfiguredLaterWithTheBootstrapToken(t *testing.T) {
	m := validEnv()
	delete(m, "OIDC_ISSUER")
	delete(m, "OIDC_CLIENT_ID")
	delete(m, "OIDC_CLIENT_SECRET")
	if _, err := Load(env(m)); err == nil {
		t.Fatal("sem OIDC e sem token ninguém conseguiria entrar")
	}
	m["BOOTSTRAP_TOKEN"] = "curto"
	if _, err := Load(env(m)); err == nil {
		t.Fatal("token curto deve ser recusado")
	}
	m["BOOTSTRAP_TOKEN"] = "um-token-bem-longo-123"
	c, err := Load(env(m))
	if err != nil || c.OIDC.Configured() || c.BootstrapToken != "um-token-bem-longo-123" {
		t.Fatalf("OIDC opcional com token: %+v %v", c, err)
	}
}

func TestQueueLimitsHaveDefaultsAndMustBePositive(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil || c.ProvisionConcurrency != 2 || c.StartConcurrency != 4 || c.StopConcurrency != 4 {
		t.Fatalf("padrões: %+v %v", c, err)
	}
	m := validEnv()
	m["START_CONCURRENCY"] = "8"
	if c, err = Load(env(m)); err != nil || c.StartConcurrency != 8 {
		t.Fatalf("valor definido: %+v %v", c, err)
	}
	m["STOP_CONCURRENCY"] = "0"
	if _, err = Load(env(m)); err == nil {
		t.Fatal("zero não é um limite válido")
	}
}

func TestDeleteConcurrencyDefaultsToTwo(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil || c.DeleteConcurrency != 2 {
		t.Fatalf("padrão: %+v %v", c, err)
	}
}

func TestGatewayConfigIsOptionalButAllOrNothing(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil || c.GatewayEnabled() {
		t.Fatalf("sem gateway: %v enabled=%v", err, c != nil && c.GatewayEnabled())
	}
	m := validEnv()
	m["GATEWAY_TOKEN"] = "token-comprido-1234"
	m["GATEWAY_KEY"] = strings.Repeat("k", 32)
	if c, err = Load(env(m)); err != nil || !c.GatewayEnabled() {
		t.Fatalf("com gateway: %v", err)
	}
	m["GATEWAY_KEY"] = "curta"
	if _, err = Load(env(m)); err == nil || !strings.Contains(err.Error(), "GATEWAY_KEY") {
		t.Fatalf("chave curta deve falhar: %v", err)
	}
	delete(m, "GATEWAY_TOKEN")
	m["GATEWAY_KEY"] = strings.Repeat("k", 32)
	if _, err = Load(env(m)); err == nil || !strings.Contains(err.Error(), "GATEWAY_TOKEN") {
		t.Fatalf("chave sem token deve falhar: %v", err)
	}
}

func TestAgentImageInsertsTheSuffixBeforeTheTagOrDigest(t *testing.T) {
	for _, c := range []struct{ base, suffix, want string }{
		{"ghcr.io/dono/averitor-workspace:latest", "-opencode", "ghcr.io/dono/averitor-workspace-opencode:latest"},
		{"ghcr.io/dono/averitor-workspace:1.2", "-opencode", "ghcr.io/dono/averitor-workspace-opencode:1.2"},
		{"averitor-workspace", "-opencode", "averitor-workspace-opencode"},
		{"localhost:5000/ws", "-opencode", "localhost:5000/ws-opencode"},
		{"localhost:5000/ws:2", "-opencode", "localhost:5000/ws-opencode:2"},
		{"ghcr.io/dono/ws@sha256:abc", "-opencode", "ghcr.io/dono/ws-opencode@sha256:abc"},
		{"ghcr.io/dono/ws:latest", "", "ghcr.io/dono/ws:latest"},
	} {
		if got := AgentImage(c.base, c.suffix); got != c.want {
			t.Errorf("AgentImage(%q, %q) = %q, esperava %q", c.base, c.suffix, got, c.want)
		}
	}
}

func TestAgentImagesFollowTheDefaultImageUnlessOverridden(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.WorkspaceImageOpenCode != "ghcr.io/marceloajunqueira/averitor-workspace-opencode:latest" {
		t.Fatalf("derivação padrão: %q", c.WorkspaceImageOpenCode)
	}
	m := validEnv()
	m["WORKSPACE_IMAGE"] = "registro.local/ws:7"
	c, _ = Load(env(m))
	if got := c.ImageForSuffix(ImageSuffixOpenCode); got != "registro.local/ws-opencode:7" {
		t.Fatalf("derivada da padrão da instalação: %q", got)
	}
	if got := c.ImageForSuffix(""); got != "registro.local/ws:7" {
		t.Fatalf("code-server usa a padrão: %q", got)
	}
	m["WORKSPACE_IMAGE_OPENCODE"] = "outro/opencode:9"
	c, _ = Load(env(m))
	if got := c.ImageForSuffix(ImageSuffixOpenCode); got != "outro/opencode:9" {
		t.Fatalf("a variável explícita vence a derivação: %q", got)
	}
}
