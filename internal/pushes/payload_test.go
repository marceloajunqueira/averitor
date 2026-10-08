package pushes

import "testing"

const githubPush = `{
  "ref": "refs/heads/main", "before": "0000", "after": "9fceb02d0ae598e95dc970b74767f19372d61af8", "forced": false, "deleted": false,
  "pusher": {"name": "ana-dev", "email": "ana@acme.com"},
  "sender": {"login": "ana-dev", "id": 1},
  "head_commit": {"id": "9fceb02d0ae598e95dc970b74767f19372d61af8", "message": "feat: tela de orçamento\n\ndetalhes longos",
                  "author": {"name": "Ana Souza", "email": "ana@acme.com", "username": "ana-dev"}},
  "commits": [{"id": "a1", "message": "x", "author": {"name": "Ana", "email": "ana@acme.com"}}, {"id": "9fceb02d", "message": "feat: tela de orçamento\n\ndetalhes longos",
              "author": {"name": "Ana Souza", "email": "ana@acme.com"}}]
}`

const giteaPush = `{
  "ref": "refs/heads/release", "before": "1111", "after": "2222333344445555",
  "total_commits": 3,
  "pusher": {"id": 5, "login": "bruno", "username": "bruno", "email": "bruno@acme.com"},
  "sender": {"id": 5, "login": "bruno", "username": "bruno"},
  "commits": [{"id": "c1", "message": "um", "author": {"name": "B", "email": "b@x"}}, {"id": "2222333344445555", "message": "corrige\noutra linha", "author": {"name": "Bruno", "email": "bruno@acme.com", "username": "bruno"}}],
  "head_commit": {"id": "2222333344445555", "message": "corrige\noutra linha", "author": {"name": "Bruno", "email": "bruno@acme.com"}}
}`

func TestParsePushGitHub(t *testing.T) {
	p, err := ParsePush("github", []byte(githubPush))
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "main" || p.Pusher != "ana-dev" || p.PusherEmail != "ana@acme.com" || p.Commits != 2 || p.HeadSHA != "9fceb02d0ae598e95dc970b74767f19372d61af8" ||
		p.HeadMessage != "feat: tela de orçamento" || p.AuthorName != "Ana Souza" || p.AuthorEmail != "ana@acme.com" || p.Forced || p.Deleted {
		t.Fatalf("push = %+v", p)
	}
}

func TestParsePushGitea(t *testing.T) {
	p, err := ParsePush("gitea", []byte(giteaPush))
	if err != nil {
		t.Fatal(err)
	}
	if p.Branch != "release" || p.Pusher != "bruno" || p.Commits != 3 || p.HeadMessage != "corrige" || p.AuthorEmail != "bruno@acme.com" {
		t.Fatalf("push = %+v", p)
	}
}

func TestParsePushTagDeletionAndInvalid(t *testing.T) {
	p, err := ParsePush("github", []byte(`{"ref":"refs/tags/v1","after":"abc","deleted":true,"sender":{"login":"x"}}`))
	if err != nil || p.Branch != "" || !p.Deleted || p.HeadSHA != "abc" || p.Pusher != "x" {
		t.Fatalf("tag: %v %+v", err, p)
	}
	if _, err := ParsePush("github", []byte(`{"after":"abc"}`)); err == nil {
		t.Fatal("sem ref deve falhar")
	}
	if _, err := ParsePush("gitea", []byte(`not json`)); err == nil {
		t.Fatal("JSON inválido deve falhar")
	}
	long := make([]byte, 0)
	long = append(long, `{"ref":"refs/heads/main","head_commit":{"id":"a","message":"`...)
	for i := 0; i < 300; i++ {
		long = append(long, 'é')
	}
	long = append(long, `"}}`...)
	if p, err := ParsePush("gitea", long); err != nil || len([]rune(p.HeadMessage)) != 200 {
		t.Fatalf("mensagem limitada a 200 caracteres: %v %d", err, len([]rune(p.HeadMessage)))
	}
}
