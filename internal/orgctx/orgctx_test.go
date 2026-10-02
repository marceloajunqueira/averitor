package orgctx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/craftero/craftero/internal/db/dbtest"
)

func TestEnsureDefaultCreatesOnceAndReuses(t *testing.T) {
	d := dbtest.Open(t)
	ctx := context.Background()
	a, err := EnsureDefault(ctx, d, "Acme")
	if err != nil || a.OrgID == "" {
		t.Fatalf("EnsureDefault: %v", err)
	}
	b, err := EnsureDefault(ctx, d, "Outro")
	if err != nil || b.OrgID != a.OrgID {
		t.Fatalf("deve reutilizar a organização: %v vs %v (%v)", a, b, err)
	}
	var n int
	_ = d.Read.QueryRow(`SELECT COUNT(1) FROM orgs`).Scan(&n)
	if n != 1 {
		t.Fatalf("esperava 1 organização, tem %d", n)
	}
}

func TestMiddlewareInjectsOrg(t *testing.T) {
	var got string
	h := Middleware(Single{OrgID: "org-1"})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = ID(r.Context())
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	if got != "org-1" {
		t.Fatalf("org = %q", got)
	}
}

func TestMustFailsWithoutOrg(t *testing.T) {
	if _, err := Must(context.Background()); err == nil {
		t.Fatal("esperava erro")
	}
}
