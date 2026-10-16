package integration

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type composeFile struct {
	Services map[string]map[string]any `yaml:"services"`
	Volumes  map[string]any            `yaml:"volumes"`
}

func loadCompose(t *testing.T, path string) composeFile {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c composeFile
	if err := yaml.Unmarshal(raw, &c); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return c
}

func envWithoutGateway(svc map[string]any) map[string]any {
	out := map[string]any{}
	env, _ := svc["environment"].(map[string]any)
	for k, v := range env {
		if !strings.HasPrefix(k, "AVERITOR_GATEWAY_") {
			out[k] = v
		}
	}
	return out
}

// O Coolify usa o arquivo como está (não dá para editá-lo no painel): o padrão não pode exigir nada do gateway, e a versão
// com gateway deve ser a mesma coisa mais o serviço, o volume e as duas variáveis.
func TestComposeVariantsDifferOnlyByTheGateway(t *testing.T) {
	base := loadCompose(t, "../../deploy/compose.coolify.yaml")
	gw := loadCompose(t, "../../deploy/compose.coolify.gateway.yaml")

	if _, ok := base.Services["gateway"]; ok {
		t.Fatal("o compose padrão não pode ter o serviço gateway")
	}
	if _, ok := base.Volumes["averitor_gateway"]; ok {
		t.Fatal("o compose padrão não pode ter o volume do gateway")
	}
	for name, svc := range base.Services {
		env, _ := svc["environment"].(map[string]any)
		if len(envWithoutGateway(svc)) != len(env) {
			t.Fatalf("%s: o compose padrão não pode exigir AVERITOR_GATEWAY_*", name)
		}
	}

	if _, ok := gw.Services["gateway"]; !ok {
		t.Fatal("a versão com gateway precisa do serviço gateway")
	}
	averitor, _ := gw.Services["averitor"]["environment"].(map[string]any)
	for _, k := range []string{"AVERITOR_GATEWAY_TOKEN", "AVERITOR_GATEWAY_KEY"} {
		if _, ok := averitor[k]; !ok {
			t.Fatalf("averitor sem %s na versão com gateway", k)
		}
	}
	for name, svc := range base.Services {
		other := gw.Services[name]
		if other == nil {
			t.Fatalf("serviço %s falta na versão com gateway", name)
		}
		a, b := copyWithout(svc), copyWithout(other)
		a["environment"], b["environment"] = envWithoutGateway(svc), envWithoutGateway(other)
		if !reflect.DeepEqual(a, b) {
			t.Fatalf("o serviço %s difere entre as duas versões:\n%v\n%v", name, a, b)
		}
	}
	for name := range gw.Services {
		if _, ok := base.Services[name]; !ok && name != "gateway" {
			t.Fatalf("serviço extra na versão com gateway: %s", name)
		}
	}
}

func copyWithout(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
