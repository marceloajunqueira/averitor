package contract

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/providers/repo/github"
)

func githubAdapter(t *testing.T, url, token string) providers.RepoProvider {
	t.Helper()
	p, err := github.New(providers.Config{Name: "gh", BaseURL: url, Token: token, Raw: json.RawMessage(`{"org":"acme"}`)})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func provisionGitHub(ctx context.Context, p providers.RepoProvider) (providers.RemoteRepo, error) {
	area, err := p.EnsureArea(ctx, providers.AreaRef{Name: "Financeiro", Slug: "financeiro"})
	if err != nil {
		return providers.RemoteRepo{}, err
	}
	repo, err := p.EnsureRepo(ctx, providers.RepoSpec{Area: area, Name: "orcamento"})
	if err != nil {
		return repo, err
	}
	if err := p.SeedFiles(ctx, repo, []providers.File{{Path: "app.py", Content: "print(1)"}, {Path: "src/util.py", Content: "x=1"}}); err != nil {
		return repo, err
	}
	if err := p.EnsureDeployKey(ctx, repo, providers.DeployKey{Title: "leitura", Key: "ssh-ed25519 AAAAr r", ReadOnly: true}); err != nil {
		return repo, err
	}
	if err := p.EnsureDeployKey(ctx, repo, providers.DeployKey{Title: "escrita", Key: "ssh-ed25519 AAAAw w", ReadOnly: false}); err != nil {
		return repo, err
	}
	return repo, p.EnsureWebhook(ctx, repo, providers.Webhook{URL: "https://averitor.test/hooks/repo/github/1", Secret: "s"})
}

func TestGitHubDoesNotMirrorAreasAndCreatesFromScratchThenRepeats(t *testing.T) {
	f, srv := newFakeGitHub("tok")
	defer srv.Close()
	p := githubAdapter(t, srv.URL, "tok")
	ctx := context.Background()

	caps := p.Capabilities()
	if caps.MirrorsAreas || caps.WebhookAuthHeader {
		t.Fatalf("GitHub não espelha áreas nem aceita cabeçalho de autorização no webhook: %+v", caps)
	}
	repo, err := provisionGitHub(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if repo.Owner != "acme" || repo.Name != "orcamento" || repo.SSHURL != "git@github.com:acme/orcamento.git" || repo.DefaultBranch != "main" {
		t.Fatalf("repo = %+v", repo)
	}
	want := map[string]int{"repo": 1, "seed": 2, "key": 2, "hook": 1}
	for k, v := range want {
		if f.creates[k] != v {
			t.Errorf("criações de %s = %d, quer %d", k, f.creates[k], v)
		}
	}
	if _, err := provisionGitHub(ctx, p); err != nil {
		t.Fatalf("repetir: %v", err)
	}
	for k, v := range want {
		if f.creates[k] != v {
			t.Errorf("após repetir, criações de %s = %d, quer %d (duplicou)", k, f.creates[k], v)
		}
	}
	// sem espelhamento: sincronizar membros e transferir não fazem nada
	if err := p.SyncMembers(ctx, providers.RemoteArea{}, []providers.Member{{Email: "a@b.c"}}); err != nil {
		t.Fatal(err)
	}
	if moved, err := p.TransferRepo(ctx, repo, providers.RemoteArea{Org: "outra"}); err != nil || moved.Owner != "acme" {
		t.Fatalf("transferência: %+v %v", moved, err)
	}
}

func TestGitHubResumesAfterMidwayFailure(t *testing.T) {
	f, srv := newFakeGitHub("tok")
	defer srv.Close()
	p := githubAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	f.failOnce["POST /repos/acme/orcamento/keys"] = true
	if _, err := provisionGitHub(ctx, p); providers.CodeOf(err) != providers.CodeUnreachable {
		t.Fatalf("falha no meio = %v", err)
	}
	if f.creates["repo"] != 1 || f.creates["seed"] != 2 {
		t.Fatalf("o que já estava feito deve permanecer: %v", f.creates)
	}
	if _, err := provisionGitHub(ctx, p); err != nil {
		t.Fatalf("retomar: %v", err)
	}
	if f.creates["repo"] != 1 || f.creates["seed"] != 2 || f.creates["key"] != 2 || f.creates["hook"] != 1 {
		t.Fatalf("retomada: %v", f.creates)
	}
}

func TestGitHubInvalidCredentialsAndUnreachable(t *testing.T) {
	_, srv := newFakeGitHub("tok")
	ctx := context.Background()
	if err := githubAdapter(t, srv.URL, "errado").Test(ctx); providers.CodeOf(err) != providers.CodeCredentialsInvalid {
		t.Fatalf("token errado = %v", err)
	}
	if err := githubAdapter(t, srv.URL, "tok").Test(ctx); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if err := githubAdapter(t, srv.URL, "tok").Test(ctx); providers.CodeOf(err) != providers.CodeUnreachable {
		t.Fatalf("fora do ar = %v", err)
	}
	if _, err := github.New(providers.Config{Name: "x", Token: "t", Raw: json.RawMessage(`{"authMode":"app","appId":"1"}`)}); err == nil {
		t.Fatal("GitHub App sem organização deve recusar a configuração")
	}
}

func TestGitHubSeedSkipsRepositoryWithContentAndFetchesSnapshot(t *testing.T) {
	f, srv := newFakeGitHub("tok")
	defer srv.Close()
	p := githubAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	repo, _ := provisionGitHub(ctx, p)
	if err := p.SeedFiles(ctx, repo, []providers.File{{Path: "novo.py", Content: "x"}}); err != nil {
		t.Fatal(err)
	}
	if f.creates["seed"] != 2 {
		t.Fatal("repositório com conteúdo não recebe os arquivos iniciais")
	}
	dst := filepath.Join(t.TempDir(), "snap")
	if err := p.FetchSnapshot(ctx, repo, "main", dst); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "app.py")); err != nil || string(b) != "x = 1\n" {
		t.Fatalf("app.py = %q %v", b, err)
	}
	for i := 0; i < 2; i++ {
		if err := p.DeleteRepo(ctx, repo); err != nil {
			t.Fatalf("delete #%d: %v", i, err)
		}
	}
	if len(f.repos) != 0 {
		t.Fatal("repositório não removido")
	}
}
