package contract

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/averitor/averitor/internal/providers"
)

// contentsServer imita a API de conteúdos (igual no GitHub e no Gitea) para um único repositório.
func contentsServer(t *testing.T, prefix, token string, files map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "token ") && !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") ||
			!strings.HasSuffix(r.Header.Get("Authorization"), token) {
			writeJSON(w, 401, map[string]string{})
			return
		}
		path := strings.TrimPrefix(r.URL.Path, prefix+"/repos/acme/orcamento/contents/")
		if path == r.URL.Path {
			writeJSON(w, 404, map[string]string{})
			return
		}
		content, ok := files[path]
		if !ok {
			writeJSON(w, 404, map[string]string{"message": "Not Found"})
			return
		}
		writeJSON(w, 200, map[string]any{
			"type": "file", "encoding": "base64", "size": len(content),
			"content": base64.StdEncoding.EncodeToString([]byte(content)),
			"ref":     r.URL.Query().Get("ref"),
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestReadFileGiteaAndGitHub(t *testing.T) {
	ctx := context.Background()
	repo := providers.RemoteRepo{Owner: "acme", Name: "orcamento", DefaultBranch: "main"}
	big := strings.Repeat("x", (1<<20)+1)
	files := map[string]string{"compose.yaml": "services:\n  app:\n    image: x\n", "grande.txt": big}

	g := giteaAdapter(t, contentsServer(t, "/api/v1", "tok", files).URL, "tok")
	gh := githubAdapter(t, contentsServer(t, "", "tok", files).URL, "tok")
	for name, p := range map[string]providers.RepoProvider{"gitea": g, "github": gh} {
		got, err := p.ReadFile(ctx, repo, "", "compose.yaml")
		if err != nil || string(got) != files["compose.yaml"] {
			t.Fatalf("%s: arquivo existente: %v %q", name, err, got)
		}
		if _, err := p.ReadFile(ctx, repo, "main", "nao-existe.yaml"); providers.CodeOf(err) != providers.CodeNotFound {
			t.Fatalf("%s: ausente deve ser provider.not_found: %v", name, err)
		}
		if _, err := p.ReadFile(ctx, repo, "main", "grande.txt"); providers.CodeOf(err) != providers.CodeConflict {
			t.Fatalf("%s: acima de 1 MB deve ser recusado: %v", name, err)
		}
	}
	bad := giteaAdapter(t, contentsServer(t, "/api/v1", "tok", files).URL, "errado")
	if _, err := bad.ReadFile(ctx, repo, "main", "compose.yaml"); providers.CodeOf(err) != providers.CodeCredentialsInvalid {
		t.Fatalf("credencial inválida: %v", err)
	}
}
