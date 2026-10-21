package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestPlatformDefaults(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != "" {
		t.Errorf("modo = %q; sem AVERITOR_MODE deve ficar vazio (vale o gravado, e o padrão é standalone)", c.Mode)
	}
	if c.TenantDomain != "averitor.example.com" || c.TenantDBOpen != 16 || c.AIProxyAddr != ":8090" || c.ServerProtectPercent != 90 {
		t.Errorf("padrões inesperados: %+v", c)
	}
	if !reflect.DeepEqual(c.SuperAdminEmails, []string{"admin@example.com"}) {
		t.Errorf("super admins = %v; o e-mail do bootstrap é o primeiro", c.SuperAdminEmails)
	}
}

func TestSuperAdminEmailsListKeepsBootstrapFirstAndDeduplicates(t *testing.T) {
	m := validEnv()
	m["SUPER_ADMIN_EMAILS"] = " Ana@x.com, bia@x.com ,ADMIN@example.com,, ana@x.com"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"admin@example.com", "ana@x.com", "bia@x.com"}
	if !reflect.DeepEqual(c.SuperAdminEmails, want) {
		t.Errorf("super admins = %v; esperava %v", c.SuperAdminEmails, want)
	}
}

func TestPlatformValidation(t *testing.T) {
	cases := map[string]struct {
		set  map[string]string
		want string
	}{
		"modo desconhecido":        {map[string]string{"AVERITOR_MODE": "cluster"}, "AVERITOR_MODE"},
		"item que não é e-mail":    {map[string]string{"SUPER_ADMIN_EMAILS": "ana@x.com,naoeemail"}, "SUPER_ADMIN_EMAILS"},
		"poucos bancos abertos":    {map[string]string{"TENANT_DB_OPEN": "1"}, "TENANT_DB_OPEN"},
		"percentual muito baixo":   {map[string]string{"SERVER_PROTECT_PERCENT": "40"}, "SERVER_PROTECT_PERCENT"},
		"percentual muito alto":    {map[string]string{"SERVER_PROTECT_PERCENT": "100"}, "SERVER_PROTECT_PERCENT"},
		"proxy na porta do portal": {map[string]string{"AI_PROXY_ADDR": ":8080"}, "AI_PROXY_ADDR"},
		"proxy sem porta":          {map[string]string{"AI_PROXY_ADDR": "localhost"}, "AI_PROXY_ADDR"},
		"domínio com porta":        {map[string]string{"TENANT_DOMAIN": "acme.com:8080"}, "TENANT_DOMAIN"},
		"AI_PROXY inválido":        {map[string]string{"AI_PROXY": "talvez"}, "AI_PROXY"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			m := validEnv()
			for k, v := range tc.set {
				m[k] = v
			}
			_, err := Load(env(m))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("erro = %v; esperava citar %s", err, tc.want)
			}
		})
	}
}

func TestMultiTenantModeAndTenantDomainOverride(t *testing.T) {
	m := validEnv()
	m["AVERITOR_MODE"] = "Multi-Tenant"
	m["TENANT_DOMAIN"] = ".Apps.Acme.com.br"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeMultiTenant || c.TenantDomain != "apps.acme.com.br" {
		t.Errorf("modo = %q, domínio = %q", c.Mode, c.TenantDomain)
	}
}

func TestAIProxyIsOffByDefaultAndTurnsOnOnlyWhenAsked(t *testing.T) {
	for v, want := range map[string]bool{"": false, "0": false, "false": false, "OFF": false, "1": true, "true": true, " True ": true, "on": true} {
		m := validEnv()
		if v != "" {
			m["AI_PROXY"] = v
		}
		c, err := Load(env(m))
		if err != nil || c.AIProxy != want {
			t.Errorf("AI_PROXY=%q → %v (%v), esperado %v", v, c != nil && c.AIProxy, err, want)
		}
	}
}

func TestAutoMeansUnsetForTheModeAndTheTenantDomain(t *testing.T) {
	m := validEnv()
	m["AVERITOR_MODE"], m["TENANT_DOMAIN"] = "auto", "auto"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != "" || c.TenantDomain != "averitor.example.com" {
		t.Errorf("modo = %q, domínio = %q: auto deve valer como não definido", c.Mode, c.TenantDomain)
	}
}
