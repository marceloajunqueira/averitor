package integration

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/averitor/averitor/internal/runtime/docker"
)

// Testes que precisam de um Docker de verdade. Rodam com AVERITOR_TEST_DOCKER=1 em uma máquina em que
// o diretório temporário é visto igual pelo Averitor e pelo Docker (por exemplo, o host de desenvolvimento).
// AVERITOR_TEST_IMAGE troca a imagem (padrão alpine:3.21, que basta para estes testes).
func dockerClient(t *testing.T) (*docker.Client, string) {
	t.Helper()
	if os.Getenv("AVERITOR_TEST_DOCKER") != "1" {
		t.Skip("defina AVERITOR_TEST_DOCKER=1 para rodar os testes com Docker")
	}
	img := os.Getenv("AVERITOR_TEST_IMAGE")
	if img == "" {
		img = "alpine:3.21"
	}
	dir := t.TempDir()
	c, err := docker.New(docker.Config{Host: os.Getenv("AVERITOR_TEST_DOCKER_HOST"), DataDir: dir, HostPath: dir, HelperImage: img, UID: 1000})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Ping(context.Background()); err != nil {
		t.Skipf("Docker indisponível: %v", err)
	}
	return c, img
}

func uniqueID(prefix string) string { return fmt.Sprintf("%s%x", prefix, time.Now().UnixNano()) }

func startSleeper(t *testing.T, c *docker.Client, id, img string, cmd ...string) {
	t.Helper()
	if len(cmd) == 0 {
		cmd = []string{"sleep", "600"}
	}
	if _, err := c.Start(context.Background(), docker.StartSpec{AppID: id, OrgID: "org", Image: img, Cmd: cmd}); err != nil {
		t.Fatalf("start %s: %v", id, err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background(), id); _ = c.RemoveDataDir(context.Background(), id) })
}

// T058: o diretório do app pertence ao uid do workspace e o estado sobrevive a parar e religar (contêiner recriado).
func TestPersistenceAcrossStopAndRestart(t *testing.T) {
	c, img := dockerClient(t)
	ctx := context.Background()
	id := uniqueID("persist")
	if err := c.EnsureDataDir(ctx, id); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(c.LocalDir(id) + "/home")
	if err != nil {
		t.Fatal(err)
	}
	if uid := fileUID(st); uid != 1000 {
		t.Fatalf("o diretório do app deve pertencer ao uid 1000, é %d", uid)
	}

	startSleeper(t, c, id, img)
	if _, err := c.ExecOutput(ctx, id, "1000", []string{"sh", "-c", "echo conversa > /home/averitor/memoria.txt"}, nil); err != nil {
		t.Fatal(err)
	}
	first := runningID(t, c, id)

	if err := c.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if runningID(t, c, id) != "" {
		t.Fatal("o contêiner deve ser removido ao parar")
	}
	startSleeper(t, c, id, img)
	out, err := c.ExecOutput(ctx, id, "1000", []string{"cat", "/home/averitor/memoria.txt"}, nil)
	if err != nil || strings.TrimSpace(out) != "conversa" {
		t.Fatalf("o estado deve persistir: %q %v", out, err)
	}
	if second := runningID(t, c, id); second == first || second == "" {
		t.Fatalf("o contêiner deve ser recriado (antes %s, agora %s)", first, second)
	}
}

func runningID(t *testing.T, c *docker.Client, appID string) string {
	t.Helper()
	list, err := c.Reconcile(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list {
		if r.AppID == appID && r.Running {
			return r.ContainerID
		}
	}
	return ""
}

// T059: um ambiente não alcança o editor de outro; cada app tem a sua rede.
func TestNetworkIsolationBetweenWorkspaces(t *testing.T) {
	c, img := dockerClient(t)
	ctx := context.Background()
	a, b := uniqueID("isola"), uniqueID("isolb")
	for _, id := range []string{a, b} {
		if err := c.EnsureDataDir(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	startSleeper(t, c, a, img, "sh", "-c", "while true; do echo ok | nc -l -p 13337; done")
	startSleeper(t, c, b, img)

	if out, err := c.ExecOutput(ctx, b, "1000", []string{"nc", "-z", "-w", "2", docker.ContainerName(a), "13337"}, nil); err == nil {
		t.Fatalf("o ambiente B alcançou o editor de A: %q", out)
	}
	if docker.NetworkName(a) == docker.NetworkName(b) {
		t.Fatal("cada app precisa da sua rede")
	}
}
