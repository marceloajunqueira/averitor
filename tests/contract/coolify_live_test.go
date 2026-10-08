package contract

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/craftero/craftero/internal/providers"
	"github.com/craftero/craftero/internal/providers/publisher/coolify"
)

// Valida V1 a V6 contra um Coolify de verdade. Só roda com COOLIFY_LIVE_URL, COOLIFY_LIVE_TOKEN e COOLIFY_LIVE_APP (uuid de
// um app dockercompose de teste já criado); o token vem do ambiente e nunca é registrado.
func TestCoolifyLiveManagement(t *testing.T) {
	base, token, uuid := os.Getenv("COOLIFY_LIVE_URL"), os.Getenv("COOLIFY_LIVE_TOKEN"), os.Getenv("COOLIFY_LIVE_APP")
	if base == "" || token == "" || uuid == "" {
		t.Skip("defina COOLIFY_LIVE_URL, COOLIFY_LIVE_TOKEN e COOLIFY_LIVE_APP para rodar contra um Coolify real")
	}
	raw, _ := json.Marshal(map[string]string{"environmentName": "production"})
	pub, err := coolify.New(providers.Config{Name: "live", BaseURL: base, Token: token, Raw: raw})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	app := providers.RemoteApp{UUID: uuid, Name: "spec002-teste"}

	if err := pub.Test(ctx); err != nil {
		t.Fatalf("Test: %v", err)
	}
	t.Logf("capacidades: %+v", pub.Capabilities())

	// V1: variáveis por lote, com valores na leitura
	names := []string{"CRAFTERO_T1", "CRAFTERO_T2", "CRAFTERO_T3"}
	t.Cleanup(func() { _ = pub.SyncEnv(ctx, app, nil, names) })
	if err := pub.SyncEnv(ctx, app, []providers.EnvVar{{Name: "CRAFTERO_T1", Value: "um"}, {Name: "CRAFTERO_T2", Value: "segredo-xyz", IsSecret: true}}, nil); err != nil {
		t.Errorf("V1 criar em lote: %v", err)
	}
	got, err := pub.ListEnv(ctx, app)
	if err != nil {
		t.Fatalf("V1 listar: %v", err)
	}
	byName := map[string]providers.EnvVar{}
	for _, e := range got {
		byName[e.Name] = e
	}
	t.Logf("V1 lidas: T1=%+v T2=%+v (total no app: %d)", byName["CRAFTERO_T1"], byName["CRAFTERO_T2"], len(got))
	if byName["CRAFTERO_T1"].Value != "um" || byName["CRAFTERO_T2"].Value != "segredo-xyz" {
		t.Errorf("V1: os valores não voltaram na leitura")
	}
	if err := pub.SyncEnv(ctx, app, []providers.EnvVar{{Name: "CRAFTERO_T1", Value: "dois"}, {Name: "CRAFTERO_T3", Value: "novo"}}, []string{"CRAFTERO_T2"}); err != nil {
		t.Errorf("V1 atualizar e remover: %v", err)
	}
	got, _ = pub.ListEnv(ctx, app)
	byName = map[string]providers.EnvVar{}
	for _, e := range got {
		byName[e.Name] = e
	}
	if byName["CRAFTERO_T1"].Value != "dois" || byName["CRAFTERO_T3"].Value != "novo" {
		t.Errorf("V1: atualização não refletida: %+v", byName)
	}
	if _, still := byName["CRAFTERO_T2"]; still {
		t.Errorf("V1: a variável removida continua no app")
	}

	// publicação: acompanha até terminar (V6: etapas e log)
	before, _ := pub.ListDeployments(ctx, app, 5)
	if err := pub.Deploy(ctx, app); err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	var dep *providers.Deployment
	seen := map[string]bool{}
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		list, err := pub.ListDeployments(ctx, app, 5)
		if err != nil {
			t.Fatalf("ListDeployments: %v", err)
		}
		if len(list) > 0 && list[0].Ref != firstRef(before) {
			d := list[0]
			seen[d.State+"/"+d.Stage] = true
			if d.State != "queued" && d.State != "running" {
				dep = &d
			}
		}
		if dep != nil {
			break
		}
		time.Sleep(4 * time.Second)
	}
	t.Logf("V6 estados e etapas vistos: %v", keys(seen))
	if dep == nil {
		t.Fatalf("a publicação não terminou em 8 minutos")
	}
	t.Logf("publicação %s: estado=%s etapa=%s falhouEm=%q commit=%q", dep.Ref, dep.State, dep.Stage, dep.FailedStage, dep.Commit)
	text, next, done, err := pub.DeploymentLog(ctx, app, dep.Ref, 0)
	if err != nil {
		t.Errorf("DeploymentLog: %v", err)
	}
	t.Logf("V6 log: %d bytes, próximo=%d, terminou=%v", len(text), next, done)
	if tail, _, _, err := pub.DeploymentLog(ctx, app, dep.Ref, next/2); err != nil || len(tail) >= len(text) {
		t.Errorf("deslocamento do log: err=%v len=%d/%d", err, len(tail), len(text))
	}

	// V2: reinício
	if err := pub.Restart(ctx, app); err != nil {
		t.Errorf("V2 Restart: %v", err)
	} else {
		t.Log("V2: Restart aceito")
	}

	// V3: log do app em execução
	// o Coolify responde 400 enquanto o contêiner novo sobe; tenta por até 90 s
	var out string
	for end := time.Now().Add(90 * time.Second); ; time.Sleep(5 * time.Second) {
		if out, err = pub.AppLog(ctx, app, 20); err == nil || time.Now().After(end) {
			break
		}
	}
	if err != nil {
		t.Errorf("V3 AppLog: %v", err)
	} else {
		t.Logf("V3: log do app com %d bytes", len(out))
	}

	// V4: fixar o commit publicado e voltar a seguir o ramo
	if dep.Commit != "" {
		if err := pub.PinCommit(ctx, app, dep.Commit); err != nil {
			t.Errorf("V4 fixar: %v", err)
		}
		if err := pub.PinCommit(ctx, app, ""); err != nil {
			t.Errorf("V4 voltar ao ramo: %v", err)
		}
		t.Log("V4: PinCommit aceito nos dois sentidos")
	} else {
		t.Log("V4: a publicação não informou o commit; fixação não testada")
	}
}

func firstRef(l []providers.Deployment) string {
	if len(l) == 0 {
		return ""
	}
	return l[0].Ref
}

func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
