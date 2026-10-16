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
		"AVERITOR_PUBLIC_URL":            "https://averitor.example.com/",
		"AVERITOR_BOOTSTRAP_ADMIN_EMAIL": "Admin@Example.com",
		"AVERITOR_SECRET_KEY":            base64.StdEncoding.EncodeToString(make([]byte, 32)),
		"AVERITOR_OIDC_ISSUER":           "https://gitea.example.com",
		"AVERITOR_OIDC_CLIENT_ID":        "id",
		"AVERITOR_OIDC_CLIENT_SECRET":    "secret",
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

func TestLoadHostPathOverride(t *testing.T) {
	m := validEnv()
	m["AVERITOR_DATA_HOST_PATH"] = "/srv/averitor"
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
	m["AVERITOR_ENABLE_AGENTS"] = " opencode, ,openhands "
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.EnabledAgents) != 2 || c.EnabledAgents[0] != "opencode" || c.EnabledAgents[1] != "openhands" {
		t.Fatalf("EnabledAgents = %v", c.EnabledAgents)
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	cases := map[string]func(map[string]string){
		"chave curta":  func(m map[string]string) { m["AVERITOR_SECRET_KEY"] = "abc" },
		"url invalida": func(m map[string]string) { m["AVERITOR_PUBLIC_URL"] = "averitor" },
		"sem email":    func(m map[string]string) { delete(m, "AVERITOR_BOOTSTRAP_ADMIN_EMAIL") },
		"uid invalido": func(m map[string]string) { m["AVERITOR_WORKSPACE_UID"] = "0" },
		"sem oidc":     func(m map[string]string) { delete(m, "AVERITOR_OIDC_ISSUER") },
		"email sem @":  func(m map[string]string) { m["AVERITOR_BOOTSTRAP_ADMIN_EMAIL"] = "admin" },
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
	for _, k := range []string{"AVERITOR_PUBLIC_URL", "AVERITOR_SECRET_KEY", "AVERITOR_OIDC_ISSUER"} {
		if !strings.Contains(err.Error(), k) {
			t.Errorf("erro não cita %s: %v", k, err)
		}
	}
}

func TestLoginCanBeConfiguredLaterWithTheBootstrapToken(t *testing.T) {
	m := validEnv()
	delete(m, "AVERITOR_OIDC_ISSUER")
	delete(m, "AVERITOR_OIDC_CLIENT_ID")
	delete(m, "AVERITOR_OIDC_CLIENT_SECRET")
	if _, err := Load(env(m)); err == nil {
		t.Fatal("sem OIDC e sem token ninguém conseguiria entrar")
	}
	m["AVERITOR_BOOTSTRAP_TOKEN"] = "curto"
	if _, err := Load(env(m)); err == nil {
		t.Fatal("token curto deve ser recusado")
	}
	m["AVERITOR_BOOTSTRAP_TOKEN"] = "um-token-bem-longo-123"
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
	m["AVERITOR_START_CONCURRENCY"] = "8"
	if c, err = Load(env(m)); err != nil || c.StartConcurrency != 8 {
		t.Fatalf("valor definido: %+v %v", c, err)
	}
	m["AVERITOR_STOP_CONCURRENCY"] = "0"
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
	m["AVERITOR_GATEWAY_TOKEN"] = "token-comprido-1234"
	m["AVERITOR_GATEWAY_KEY"] = strings.Repeat("k", 32)
	if c, err = Load(env(m)); err != nil || !c.GatewayEnabled() {
		t.Fatalf("com gateway: %v", err)
	}
	m["AVERITOR_GATEWAY_KEY"] = "curta"
	if _, err = Load(env(m)); err == nil || !strings.Contains(err.Error(), "AVERITOR_GATEWAY_KEY") {
		t.Fatalf("chave curta deve falhar: %v", err)
	}
	delete(m, "AVERITOR_GATEWAY_TOKEN")
	m["AVERITOR_GATEWAY_KEY"] = strings.Repeat("k", 32)
	if _, err = Load(env(m)); err == nil || !strings.Contains(err.Error(), "AVERITOR_GATEWAY_TOKEN") {
		t.Fatalf("chave sem token deve falhar: %v", err)
	}
}

func TestAgentImageInsertsTheSuffixBeforeTheTagOrDigest(t *testing.T) {
	for _, c := range []struct{ base, suffix, want string }{
		{"ghcr.io/dono/averitor-workspace:latest", "-opencode", "ghcr.io/dono/averitor-workspace-opencode:latest"},
		{"ghcr.io/dono/averitor-workspace:1.2", "-openhands", "ghcr.io/dono/averitor-workspace-openhands:1.2"},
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
	if c.WorkspaceImageOpenCode != "ghcr.io/marceloajunqueira/averitor-workspace-opencode:latest" ||
		c.WorkspaceImageOpenHands != "ghcr.io/marceloajunqueira/averitor-workspace-openhands:latest" {
		t.Fatalf("derivação padrão: %q %q", c.WorkspaceImageOpenCode, c.WorkspaceImageOpenHands)
	}
	m := validEnv()
	m["AVERITOR_WORKSPACE_IMAGE"] = "registro.local/ws:7"
	c, _ = Load(env(m))
	if got := c.ImageForSuffix(ImageSuffixOpenCode); got != "registro.local/ws-opencode:7" {
		t.Fatalf("derivada da padrão da instalação: %q", got)
	}
	if got := c.ImageForSuffix(""); got != "registro.local/ws:7" {
		t.Fatalf("code-server usa a padrão: %q", got)
	}
	m["AVERITOR_WORKSPACE_IMAGE_OPENCODE"] = "outro/opencode:9"
	c, _ = Load(env(m))
	if c.ImageForSuffix(ImageSuffixOpenCode) != "outro/opencode:9" || c.ImageForSuffix(ImageSuffixOpenHands) != "registro.local/ws-openhands:7" {
		t.Fatalf("a variável explícita vence só para o seu agente: %q %q", c.ImageForSuffix(ImageSuffixOpenCode), c.ImageForSuffix(ImageSuffixOpenHands))
	}
}
