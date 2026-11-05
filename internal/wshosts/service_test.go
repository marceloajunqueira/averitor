package wshosts

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/agentwire"
	"github.com/averitor/averitor/internal/runtime/docker"
	"github.com/averitor/averitor/internal/secrets"
)

// agentRT é um host remoto de teste: HostRuntime + AgentProber com o status que o teste definir.
type agentRT struct {
	HostRuntime
	st      agentwire.Status
	err     error
	pullErr error
	pulls   int
}

func (a *agentRT) StatusFull(context.Context) (*agentwire.Status, error) {
	if a.err != nil {
		return nil, a.err
	}
	st := a.st
	return &st, nil
}

// CheckImage simula o download da imagem: sem pullErr, a imagem passa a existir no host.
func (a *agentRT) CheckImage(context.Context, string) error {
	a.pulls++
	if a.pullErr != nil {
		return a.pullErr
	}
	a.st.ImageDigest = "sha256:pulled"
	return nil
}

type localRT struct {
	HostRuntime
	arch, dockerID string
}

func (l localRT) Status(context.Context) (*docker.Status, error) {
	return &docker.Status{Arch: l.arch, DockerID: l.dockerID}, nil
}

func goodStatus() agentwire.Status {
	return agentwire.Status{
		AgentVersion: "abc1234", APIVersion: APIVersion, DockerVersion: "27.0", DockerID: "REMOTE-1", Arch: "amd64", DockerOK: true,
		MemTotal: 16 * gib, MemAvailable: 12 * gib, DiskTotal: 200 * gib, DiskFree: 150 * gib, ImageRef: "ghcr.io/x/ws:latest", ImageDigest: "sha256:aa",
		AIForward: true, Features: []string{"web", "tty", "backups", "files"},
	}
}

func svcEnv(t *testing.T) (*Service, *agentRT) {
	t.Helper()
	s := newStore(t)
	_ = s.EnsureLocal(context.Background())
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	remote := &agentRT{st: goodStatus()}
	r := &Router{Store: s, Local: localRT{arch: "amd64", dockerID: "LOCAL-1"}, Dial: func(*Host) (HostRuntime, error) { return remote, nil }}
	return &Service{Store: s, Router: r, Sealer: box, AIUpstream: "https://ai.example.com"}, remote
}

func TestCreateValidatesAndNeverStoresTheTokenInClear(t *testing.T) {
	svc, _ := svcEnv(t)
	ctx := context.Background()
	h, info, err := svc.Create(ctx, "  vps-1 ", "https://Host1.Example.com/", 0, 0)
	if err != nil || h.Name != "vps-1" || h.Address != "https://host1.example.com" || h.State != StateDisabled {
		t.Fatalf("Create = %+v %v", h, err)
	}
	if len(info.Token) < 32 || info.Env["AGENT_TOKEN"] != info.Token || info.Env["AI_UPSTREAM"] != "https://ai.example.com" {
		t.Fatalf("install = %+v", info)
	}
	got, _ := svc.Store.Get(ctx, h.ID)
	if strings.Contains(string(got.SecretEnc), info.Token) || len(got.SecretEnc) == 0 {
		t.Fatal("o token precisa ficar cifrado")
	}
	if plain, err := svc.Sealer.Open(ctx, got.SecretEnc); err != nil || string(plain) != info.Token {
		t.Fatalf("o token cifrado deve abrir: %v", err)
	}

	for name, addr := range map[string]string{"sem esquema": "host1.example.com", "http público": "http://host1.example.com", "com caminho": "https://h.example.com/api", "com senha": "https://u:p@h.example.com", "vazio": ""} {
		if _, _, err := svc.Create(ctx, "x"+name, addr, 0, 0); !errors.Is(err, ErrBadAddress) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := svc.Create(ctx, "outro", "https://HOST1.example.com", 0, 0); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("mesmo endereço = %v", err)
	}
	if _, _, err := svc.Create(ctx, "vps-1", "https://h2.example.com", 0, 0); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("mesmo nome = %v", err)
	}
	if _, _, err := svc.Create(ctx, "teste", "http://127.0.0.1:9000", 0, 0); err != nil {
		t.Fatalf("http em loopback vale para testes: %v", err)
	}

	old := string(got.SecretEnc)
	info2, err := svc.RotateCredentials(ctx, h.ID)
	if err != nil || info2.Token == info.Token {
		t.Fatalf("Rotate = %v", err)
	}
	if got2, _ := svc.Store.Get(ctx, h.ID); string(got2.SecretEnc) == old {
		t.Fatal("as credenciais deveriam ter mudado")
	}
	if _, err := svc.RotateCredentials(ctx, LocalID); !errors.Is(err, ErrNeedsTestable) {
		t.Fatalf("o local não tem credenciais: %v", err)
	}
}

func TestConnectionTestMustPassBeforeTheHostIsActivated(t *testing.T) {
	svc, remote := svcEnv(t)
	ctx := context.Background()
	h, _, _ := svc.Create(ctx, "vps-1", "https://h1.example.com", 0, 0)

	res, err := svc.Test(ctx, h.ID)
	if err != nil || !res.OK {
		t.Fatalf("host bom: %+v %v", res, err)
	}
	got, _ := svc.Store.Get(ctx, h.ID)
	if got.MemTotal != 16*gib || got.Arch != "amd64" || got.AgentVersion != "abc1234" || got.State != StateDisabled {
		t.Fatalf("o teste guarda a capacidade e não ativa sozinho: %+v", got)
	}
	if _, err := svc.SetState(ctx, h.ID, StateAvailable); err != nil {
		t.Fatalf("ativar com teste aprovado: %v", err)
	}

	// cada falha reprova o teste e deixa o host inativo
	cases := map[string]struct {
		mutate func(*agentwire.Status)
		failed string // o item do teste que deve reprovar
	}{
		"docker-fora":  {func(s *agentwire.Status) { s.DockerOK = false }, "docker"},
		"sem-imagem":   {func(s *agentwire.Status) { s.ImageDigest = ""; remote.pullErr = errors.New("sem acesso") }, "image"},
		"versao-nova":  {func(s *agentwire.Status) { s.APIVersion = APIVersion + 3 }, "version"},
		"sem-memoria":  {func(s *agentwire.Status) { s.MemTotal = 0 }, "memory"},
		"permissoes":   {func(s *agentwire.Status) { s.Features = []string{"web"} }, "permissions"},
		"mesmo-docker": {func(s *agentwire.Status) { s.DockerID = "LOCAL-1" }, "unique"},
	}
	for name, tc := range cases {
		h2, _, err := svc.Create(ctx, "h-"+name, "https://"+name+".example.com", 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		remote.st, remote.pullErr = goodStatus(), nil
		remote.st.DockerID = "ID-" + name
		tc.mutate(&remote.st)
		res, err := svc.SetState(ctx, h2.ID, StateAvailable)
		if !errors.Is(err, ErrTestFailed) || res == nil || res.OK {
			t.Errorf("%s: deveria reprovar (%v %+v)", name, err, res)
			continue
		}
		var failed []string
		for _, c := range res.Checks {
			if !c.OK {
				failed = append(failed, c.Name)
			}
		}
		if len(failed) != 1 || failed[0] != tc.failed {
			t.Errorf("%s: reprovou %v, esperava só %s", name, failed, tc.failed)
		}
		if got, _ := svc.Store.Get(ctx, h2.ID); got.State != StateDisabled {
			t.Errorf("%s: o host reprovado fica inativo, está %s", name, got.State)
		}
	}

	// a falta do encaminhador de IA é só um aviso
	remote.st = goodStatus()
	remote.st.AIForward = false
	remote.st.DockerID = "OUTRO"
	h3, _, _ := svc.Create(ctx, "sem-ia", "https://semia.example.com", 0, 0)
	if res, _ := svc.Test(ctx, h3.ID); !res.OK {
		t.Fatalf("sem IA deveria só avisar: %+v", res)
	}
}

// uma arquitetura diferente da central não impede o host de receber ambientes novos: o teste só avisa
func TestADifferentArchitectureOnlyWarnsInTheConnectionTest(t *testing.T) {
	svc, remote := svcEnv(t)
	ctx := context.Background()
	remote.st = goodStatus()
	remote.st.Arch = "arm64"
	h, _, _ := svc.Create(ctx, "arm", "https://arm.example.com", 0, 0)
	res, err := svc.Test(ctx, h.ID)
	if err != nil || !res.OK {
		t.Fatalf("arquitetura diferente deveria só avisar: %+v %v", res, err)
	}
	var found bool
	for _, c := range res.Checks {
		if c.Name == "arch" {
			found = c.OK && c.Warning && strings.Contains(c.Detail, "arm64") && strings.Contains(c.Detail, "amd64")
		}
	}
	if !found {
		t.Fatalf("faltou o aviso de arquitetura: %+v", res.Checks)
	}
	if _, err := svc.SetState(ctx, h.ID, StateAvailable); err != nil {
		t.Fatalf("o host deveria ativar: %v", err)
	}
}

// o agente só baixa a imagem ao ligar um ambiente; o teste de conexão a baixa, senão um host novo nunca poderia ser ativado
func TestConnectionTestPullsAMissingImageAndExplainsAFailedPull(t *testing.T) {
	svc, remote := svcEnv(t)
	ctx := context.Background()
	h, _, _ := svc.Create(ctx, "novo", "https://novo.example.com", 0, 0)
	remote.st.ImageDigest = ""
	res, err := svc.Test(ctx, h.ID)
	if err != nil || !res.OK || remote.pulls != 1 {
		t.Fatalf("deveria baixar a imagem e passar: %+v %v (downloads: %d)", res, err, remote.pulls)
	}
	if got, _ := svc.Store.Get(ctx, h.ID); got.ImageDigest != "sha256:pulled" {
		t.Fatalf("o status guardado deve ser o de depois do download: %q", got.ImageDigest)
	}

	remote.st.ImageDigest = ""
	remote.pullErr = errors.New("imagem ghcr.io/x/ws:latest indisponível: denied")
	res, _ = svc.Test(ctx, h.ID)
	var detail string
	for _, c := range res.Checks {
		if c.Name == "image" && !c.OK {
			detail = c.Detail
		}
	}
	if res.OK || !strings.Contains(detail, "não foi possível baixar") || !strings.Contains(detail, "denied") {
		t.Fatalf("a falha do download deve ser explicada: %+v", res.Checks)
	}
}

func TestConnectionTestReportsUnreachableHostsWithoutLeakingTheAddress(t *testing.T) {
	svc, remote := svcEnv(t)
	ctx := context.Background()
	h, _, _ := svc.Create(ctx, "vps-1", "https://h1.example.com", 0, 0)
	remote.err = &HostUnavailableError{HostID: h.ID, Err: errors.New("conexão recusada")}
	res, err := svc.Test(ctx, h.ID)
	if err != nil || res.OK || res.Checks[0].Name != "connection" || res.Checks[0].OK {
		t.Fatalf("res = %+v %v", res, err)
	}
	for _, c := range res.Checks {
		if strings.Contains(c.Detail, "h1.example.com") {
			t.Fatal("o detalhe não pode trazer o endereço")
		}
	}
	if _, err := svc.Test(ctx, LocalID); !errors.Is(err, ErrNeedsTestable) {
		t.Fatalf("o local não se testa por aqui: %v", err)
	}
}

func TestTheSameServerCannotBeRegisteredTwice(t *testing.T) {
	svc, remote := svcEnv(t)
	ctx := context.Background()
	a, _, _ := svc.Create(ctx, "a", "https://a.example.com", 0, 0)
	b, _, _ := svc.Create(ctx, "b", "https://b.example.com", 0, 0)
	remote.st.DockerID = "SAME"
	if res, _ := svc.Test(ctx, a.ID); !res.OK {
		t.Fatalf("o primeiro passa: %+v", res)
	}
	res, _ := svc.Test(ctx, b.ID)
	if res.OK {
		t.Fatal("o mesmo Docker em outro endereço deve ser recusado")
	}
	var detail string
	for _, c := range res.Checks {
		if c.Name == "unique" {
			detail = c.Detail
		}
	}
	if !strings.Contains(detail, "já está cadastrado") {
		t.Fatalf("detalhe = %q", detail)
	}
}

func TestConnectionTestExplainsAnUnauthorizedOriginDistinctlyFromABadToken(t *testing.T) {
	svc, remote := svcEnv(t)
	ctx := context.Background()
	h, _, _ := svc.Create(ctx, "vps-1", "https://h1.example.com", 0, 0)
	remote.err = agentwire.ErrOriginForbidden
	res, err := svc.Test(ctx, h.ID)
	if err != nil || res.OK || len(res.Checks) == 0 || res.Checks[0].Name != "connection" || res.Checks[0].OK || !strings.Contains(res.Checks[0].Detail, "origem não autorizada") || !strings.Contains(res.Checks[0].Detail, "AGENT_ALLOW_CIDR") {
		t.Fatalf("origem recusada = %+v %v", res, err)
	}
	remote.err = errors.New("o host recusou as credenciais (token inválido)")
	res, _ = svc.Test(ctx, h.ID)
	if strings.Contains(res.Checks[0].Detail, "origem") {
		t.Fatalf("token inválido não pode falar de origem: %+v", res.Checks[0])
	}
}
