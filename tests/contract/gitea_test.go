package contract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/providers"
	"github.com/averitor/averitor/internal/providers/repo/gitea"
)

func giteaAdapter(t *testing.T, url, token string) providers.RepoProvider {
	t.Helper()
	p, err := gitea.New(providers.Config{Name: "g", BaseURL: url, Token: token})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// provisionRepo executa a sequência de etapas de repositório usada pelo provisionamento.
func provisionRepo(ctx context.Context, p providers.RepoProvider) (providers.RemoteRepo, error) {
	area, err := p.EnsureArea(ctx, providers.AreaRef{ID: "a1", Name: "Financeiro", Slug: "financeiro"})
	if err != nil {
		return providers.RemoteRepo{}, err
	}
	repo, err := p.EnsureRepo(ctx, providers.RepoSpec{Area: area, Name: "orcamento"})
	if err != nil {
		return repo, err
	}
	if err := p.SeedFiles(ctx, repo, []providers.File{{Path: "app.py", Content: "print(1)"}, {Path: "Dockerfile", Content: "FROM x"}}); err != nil {
		return repo, err
	}
	if err := p.EnsureDeployKey(ctx, repo, providers.DeployKey{Title: "coolify-leitura", Key: "ssh-ed25519 AAAAread coolify", ReadOnly: true}); err != nil {
		return repo, err
	}
	if err := p.EnsureDeployKey(ctx, repo, providers.DeployKey{Title: "workspace-escrita", Key: "ssh-ed25519 AAAAwrite ws", ReadOnly: false}); err != nil {
		return repo, err
	}
	return repo, p.EnsureWebhook(ctx, repo, providers.Webhook{URL: "https://coolify.test/deploy?uuid=1", AuthHeader: "Bearer x", Secret: "s"})
}

func TestGiteaCreatesFromScratchThenRepeatsWithoutDuplicating(t *testing.T) {
	f, srv := newFakeGitea("tok")
	defer srv.Close()
	p := giteaAdapter(t, srv.URL, "tok")
	ctx := context.Background()

	repo, err := provisionRepo(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if repo.Owner != "financeiro" || repo.Name != "orcamento" || repo.SSHURL == "" || repo.DefaultBranch != "main" {
		t.Fatalf("repo = %+v", repo)
	}
	if f.repos["financeiro/orcamento"]["private"] != true {
		t.Fatal("o repositório deve ser privado")
	}
	if got := f.files["financeiro/orcamento"]; len(got) != 2 {
		t.Fatalf("arquivos iniciais = %v", got)
	}
	want := map[string]int{"org": 1, "team": 1, "repo": 1, "seed": 1, "key": 2, "hook": 1}
	for k, v := range want {
		if f.creates[k] != v {
			t.Errorf("criações de %s = %d, quer %d", k, f.creates[k], v)
		}
	}

	if _, err := provisionRepo(ctx, p); err != nil {
		t.Fatalf("repetir: %v", err)
	}
	for k, v := range want {
		if f.creates[k] != v {
			t.Errorf("após repetir, criações de %s = %d, quer %d (duplicou)", k, f.creates[k], v)
		}
	}
}

func TestGiteaSSHHostOverridesAddressReportedByGitea(t *testing.T) {
	_, srv := newFakeGitea("tok")
	defer srv.Close()
	p, err := gitea.New(providers.Config{Name: "g", BaseURL: srv.URL, Token: "tok", Raw: []byte(`{"sshHost":"gitea"}`)})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := provisionRepo(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if repo.SSHURL != "ssh://git@gitea/financeiro/orcamento.git" {
		t.Fatalf("SSHURL = %q", repo.SSHURL)
	}
	if _, err := gitea.New(providers.Config{Name: "g", BaseURL: srv.URL, Raw: []byte(`{"sshHost":"git@x/y"}`)}); err == nil {
		t.Fatal("sshHost inválido deve falhar")
	}
}

func TestGiteaResumesAfterMidwayFailure(t *testing.T) {
	f, srv := newFakeGitea("tok")
	defer srv.Close()
	p := giteaAdapter(t, srv.URL, "tok")
	ctx := context.Background()

	f.failOnce["POST /api/v1/repos/financeiro/orcamento/keys"] = true
	_, err := provisionRepo(ctx, p)
	if providers.CodeOf(err) != providers.CodeUnreachable {
		t.Fatalf("falha no meio deve ser provider.unreachable, veio %v", err)
	}
	if f.creates["repo"] != 1 || f.creates["seed"] != 1 {
		t.Fatalf("o que já estava feito deve permanecer: %v", f.creates)
	}
	if _, err := provisionRepo(ctx, p); err != nil {
		t.Fatalf("retomar: %v", err)
	}
	if f.creates["repo"] != 1 || f.creates["seed"] != 1 || f.creates["key"] != 2 || f.creates["hook"] != 1 {
		t.Fatalf("retomada duplicou ou perdeu algo: %v", f.creates)
	}
}

func TestGiteaSeedNeverOverwritesExistingContent(t *testing.T) {
	f, srv := newFakeGitea("tok")
	defer srv.Close()
	p := giteaAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	repo, _ := provisionRepo(ctx, p)
	f.repos["financeiro/orcamento"]["empty"] = false
	if err := p.SeedFiles(ctx, repo, []providers.File{{Path: "novo.py", Content: "x"}}); err != nil {
		t.Fatal(err)
	}
	if f.creates["seed"] != 1 {
		t.Fatal("repositório com conteúdo não pode receber os arquivos iniciais")
	}
}

func TestGiteaReplacesDeployKeyWhenContentChanges(t *testing.T) {
	f, srv := newFakeGitea("tok")
	defer srv.Close()
	p := giteaAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	repo, _ := provisionRepo(ctx, p)
	if err := p.EnsureDeployKey(ctx, repo, providers.DeployKey{Title: "coolify-leitura", Key: "ssh-ed25519 AAAAnova x", ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	keys := f.keys["financeiro/orcamento"]
	if len(keys) != 2 {
		t.Fatalf("chaves = %d, quer 2 (troca sem duplicar)", len(keys))
	}
}

func TestGiteaSyncMembersAddsAndRemoves(t *testing.T) {
	f, srv := newFakeGitea("tok")
	defer srv.Close()
	f.users = []map[string]string{{"login": "maria", "email": "maria@acme.com"}, {"login": "joao", "email": "joao@acme.com"}}
	p := giteaAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	area, _ := p.EnsureArea(ctx, providers.AreaRef{Name: "Financeiro", Slug: "financeiro"})

	err := p.SyncMembers(ctx, area, []providers.Member{{Email: "maria@acme.com"}, {Email: "joao@acme.com"}, {Email: "ninguem@acme.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if m := f.members[area.TeamID]; len(m) != 2 || !m["maria"] || !m["joao"] {
		t.Fatalf("membros = %v", m)
	}
	if err := p.SyncMembers(ctx, area, []providers.Member{{Email: "maria@acme.com"}}); err != nil {
		t.Fatal(err)
	}
	if m := f.members[area.TeamID]; len(m) != 1 || !m["maria"] {
		t.Fatalf("depois de remover, membros = %v", m)
	}
}

func TestGiteaInvalidCredentialsAndUnreachable(t *testing.T) {
	_, srv := newFakeGitea("tok")
	ctx := context.Background()
	bad := giteaAdapter(t, srv.URL, "errado")
	if err := bad.Test(ctx); providers.CodeOf(err) != providers.CodeCredentialsInvalid {
		t.Fatalf("Test com token errado = %v", err)
	}
	if _, err := provisionRepo(ctx, bad); providers.CodeOf(err) != providers.CodeCredentialsInvalid {
		t.Fatalf("provisionar com token errado = %v", err)
	}
	if err := giteaAdapter(t, srv.URL, "tok").Test(ctx); err != nil {
		t.Fatalf("Test ok = %v", err)
	}
	srv.Close()
	if err := giteaAdapter(t, srv.URL, "tok").Test(ctx); providers.CodeOf(err) != providers.CodeUnreachable {
		t.Fatalf("servidor fora do ar = %v", err)
	}
}

func TestGiteaFetchSnapshotExtractsSafely(t *testing.T) {
	f, srv := newFakeGitea("tok")
	defer srv.Close()
	p := giteaAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	repo, _ := provisionRepo(ctx, p)

	dst := filepath.Join(t.TempDir(), "snap")
	if err := p.FetchSnapshot(ctx, repo, "main", dst); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "app.py")); err != nil || string(b) != "print('oi')\n" {
		t.Fatalf("app.py = %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "sub", ".env")); err != nil {
		t.Fatal(err)
	}

	f.evil = true
	parent := t.TempDir()
	if err := p.FetchSnapshot(ctx, repo, "main", filepath.Join(parent, "snap")); err == nil {
		t.Fatal("caminho fora do destino deve ser recusado")
	}
	if _, err := os.Stat(filepath.Join(parent, "fora2")); err == nil {
		t.Fatal("arquivo escapou do diretório de destino")
	}
}

func TestGiteaDeleteRepoIsIdempotent(t *testing.T) {
	f, srv := newFakeGitea("tok")
	defer srv.Close()
	p := giteaAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	repo, _ := provisionRepo(ctx, p)
	for i := 0; i < 2; i++ {
		if err := p.DeleteRepo(ctx, repo); err != nil {
			t.Fatalf("delete #%d: %v", i, err)
		}
	}
	if len(f.repos) != 0 {
		t.Fatal("repositório não foi removido")
	}
}

func TestGiteaTransferRepoBetweenAreas(t *testing.T) {
	f, srv := newFakeGitea("tok")
	defer srv.Close()
	p := giteaAdapter(t, srv.URL, "tok")
	ctx := context.Background()
	repo, _ := provisionRepo(ctx, p)
	f.orgs["rh"] = true
	to := providers.RemoteArea{Org: "rh", TeamID: "9"}

	moved, err := p.TransferRepo(ctx, repo, to)
	if err != nil || moved.Owner != "rh" || !strings.Contains(moved.SSHURL, "/rh/orcamento.git") {
		t.Fatalf("transferência = %+v %v", moved, err)
	}
	if _, ok := f.repos["rh/orcamento"]; !ok || len(f.repos) != 1 {
		t.Fatalf("repos = %v", f.repos)
	}
	// repetir com o repositório já no destino não transfere de novo
	again, err := p.TransferRepo(ctx, moved, to)
	if err != nil || again.Owner != "rh" || f.creates["transfer"] != 1 {
		t.Fatalf("repetir: %+v %v transfers=%d", again, err, f.creates["transfer"])
	}
}
