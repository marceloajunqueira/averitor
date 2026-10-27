package config

import (
	"testing"
	"time"
)

func TestHostsDefaults(t *testing.T) {
	c, err := Load(env(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	h := c.Hosts
	if h.HealthInterval != 30*time.Second || h.FailThreshold != 3 || h.ReconcileInterval != 5*time.Minute || h.Workers != 8 {
		t.Fatalf("padrões dos hosts = %+v", h)
	}
	if c.AIProxyPublicURL != "" {
		t.Fatalf("AIProxyPublicURL deveria vir vazia, veio %q", c.AIProxyPublicURL)
	}
}

func TestHostsOverridesAndValidation(t *testing.T) {
	m := validEnv()
	m["AI_PROXY_PUBLIC_URL"] = "https://ai.example.com/"
	m["HOSTS_HEALTH_INTERVAL"] = "10s"
	m["HOSTS_FAIL_THRESHOLD"] = "2"
	m["HOSTS_WORKERS"] = "4"
	c, err := Load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if c.AIProxyPublicURL != "https://ai.example.com" || c.Hosts.HealthInterval != 10*time.Second || c.Hosts.FailThreshold != 2 || c.Hosts.Workers != 4 {
		t.Fatalf("valores = %+v %q", c.Hosts, c.AIProxyPublicURL)
	}
	bad := map[string]map[string]string{
		"url http":        {"AI_PROXY_PUBLIC_URL": "http://ai.example.com"},
		"intervalo curto": {"HOSTS_HEALTH_INTERVAL": "1s"},
		"intervalo ruim":  {"HOSTS_RECONCILE_INTERVAL": "abc"},
		"limiar zero":     {"HOSTS_FAIL_THRESHOLD": "0"},
		"workers zero":    {"HOSTS_WORKERS": "0"},
	}
	for name, extra := range bad {
		t.Run(name, func(t *testing.T) {
			m := validEnv()
			for k, v := range extra {
				m[k] = v
			}
			if _, err := Load(env(m)); err == nil {
				t.Fatal("esperava erro")
			}
		})
	}
}
