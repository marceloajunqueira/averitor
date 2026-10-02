package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/craftero/craftero/internal/db/dbtest"
	"github.com/craftero/craftero/internal/recipes"
	"github.com/craftero/craftero/internal/secrets"
)

type fakeTester struct {
	gotCreds string
	err      error
}

func (f *fakeTester) Test(_ context.Context, _ Connection, creds string) error {
	f.gotCreds = creds
	return f.err
}

func newSvc(t *testing.T, tester Tester) (*Service, string, *recipes.Repo) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	sl, _ := secrets.New(bytes.Repeat([]byte{5}, 32))
	return New(d, sl, tester), org, recipes.NewRepo(d)
}

func TestCredentialsAreWriteOnlyAndEncrypted(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	c, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "gitea", Name: "Gitea", Config: json.RawMessage(`{"baseUrl":"https://g.acme"}`), Credentials: "tok-123"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(c)
	if bytes.Contains(b, []byte("tok-123")) || !c.HasCredentials {
		t.Fatalf("a resposta vazou a credencial ou perdeu a marca: %s", b)
	}
	var enc []byte
	_ = s.db.Read.QueryRow(`SELECT credentials_enc FROM connections WHERE id=?`, c.ID).Scan(&enc)
	if bytes.Contains(enc, []byte("tok-123")) {
		t.Fatal("credencial em claro no banco")
	}
	if got, _ := s.Credentials(ctx, org, c.ID); got != "tok-123" {
		t.Fatalf("Credentials = %q", got)
	}

	up, err := s.Update(ctx, org, c.ID, Input{Name: "Gitea interno"})
	if err != nil || up.Name != "Gitea interno" || !up.HasCredentials || string(up.Config) != `{"baseUrl":"https://g.acme"}` {
		t.Fatalf("update sem credencial deve mantê-la: %+v %v", up, err)
	}
	if got, _ := s.Credentials(ctx, org, c.ID); got != "tok-123" {
		t.Fatal("credencial perdida")
	}
	if _, err := s.Update(ctx, org, c.ID, Input{Credentials: "novo"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Credentials(ctx, org, c.ID); got != "novo" {
		t.Fatalf("Credentials = %q", got)
	}
}

func TestValidationAndUniqueName(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	if _, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "coolify", Name: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("provedor de outro tipo: %v", err)
	}
	if _, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "gitea", Name: " "}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nome vazio: %v", err)
	}
	if _, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "gitea", Name: "a", Config: json.RawMessage(`{`)}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("config inválida: %v", err)
	}
	if _, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "gitea", Name: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "github", Name: "a"}); !errors.Is(err, ErrNameUsed) {
		t.Fatalf("nome repetido: %v", err)
	}
}

func TestTestRecordsResult(t *testing.T) {
	ft := &fakeTester{}
	s, org, _ := newSvc(t, ft)
	ctx := context.Background()
	c, _ := s.Create(ctx, org, Input{Kind: KindPublisher, Provider: "coolify", Name: "Coolify", Credentials: "abc"})
	got, err := s.Test(ctx, org, c.ID)
	if err != nil || got.LastTestOK == nil || !*got.LastTestOK || ft.gotCreds != "abc" {
		t.Fatalf("teste ok: %+v %v", got, err)
	}
	ft.err = errors.New("fora do ar")
	if _, err := s.Test(ctx, org, c.ID); err == nil {
		t.Fatal("falha deve ser propagada")
	}
	cur, _ := s.Get(ctx, org, c.ID)
	if cur.LastTestOK == nil || *cur.LastTestOK {
		t.Fatalf("resultado da falha não registrado: %+v", cur)
	}
}

func TestDeleteBlockedWhenUsedByRecipe(t *testing.T) {
	s, org, rr := newSvc(t, nil)
	ctx := context.Background()
	repo, _ := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "gitea", Name: "g"})
	pub, _ := s.Create(ctx, org, Input{Kind: KindPublisher, Provider: "coolify", Name: "c"})
	if _, _, err := rr.Create(ctx, org, "Web", recipes.VersionSpec{RepoConnectionID: repo.ID, PublisherConnectionID: pub.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, org, repo.ID); !errors.Is(err, ErrInUse) {
		t.Fatalf("err = %v", err)
	}
	other, _ := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "gitea", Name: "livre"})
	if err := s.Delete(ctx, org, other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, org, other.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestOtherOrgCannotSeeConnection(t *testing.T) {
	s, org, _ := newSvc(t, nil)
	ctx := context.Background()
	c, _ := s.Create(ctx, org, Input{Kind: KindRepo, Provider: "gitea", Name: "g"})
	if _, err := s.Get(ctx, "outra-org", c.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}
