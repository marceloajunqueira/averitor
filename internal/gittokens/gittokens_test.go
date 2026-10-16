package gittokens

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/averitor/averitor/internal/auth"
	"github.com/averitor/averitor/internal/db/dbtest"
	"github.com/averitor/averitor/internal/secrets"
	"github.com/averitor/averitor/internal/users"
)

type fakeIDP struct {
	refreshed int
	err       error
}

func (f *fakeIDP) AuthCodeURL(string, string) string { return "" }
func (f *fakeIDP) Exchange(context.Context, string, string) (auth.Identity, error) {
	return auth.Identity{}, nil
}
func (f *fakeIDP) Refresh(_ context.Context, tok *oauth2.Token) (*oauth2.Token, error) {
	f.refreshed++
	if f.err != nil {
		return nil, f.err
	}
	return &oauth2.Token{AccessToken: "novo", RefreshToken: "refresh-2", Expiry: time.Now().Add(time.Hour)}, nil
}

type fakeLogins struct{ idp *fakeIDP }

func (fakeLogins) Options(context.Context, string) ([]auth.LoginOption, error) { return nil, nil }
func (l fakeLogins) Provider(context.Context, string, string) (auth.IdentityProvider, []string, error) {
	return l.idp, nil, nil
}

func setup(t *testing.T) (*Store, *fakeIDP, string, string) {
	t.Helper()
	d := dbtest.Open(t)
	org := dbtest.SeedOrg(t, d)
	u, err := users.New(d).UpsertLogin(context.Background(), org, "maria@acme.com", "Maria", "")
	if err != nil {
		t.Fatal(err)
	}
	sealer, _ := secrets.New(bytes.Repeat([]byte{7}, 32))
	idp := &fakeIDP{}
	return &Store{DB: d, Sealer: sealer, Logins: fakeLogins{idp}}, idp, org, u.ID
}

func TestAccessReturnsTheSavedTokenWithoutRefreshingWhileValid(t *testing.T) {
	s, idp, org, uid := setup(t)
	ctx := context.Background()
	if err := s.Save(ctx, org, uid, "c1", &oauth2.Token{AccessToken: "abc", RefreshToken: "r1", Expiry: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	tok, ok, err := s.Access(ctx, org, uid)
	if err != nil || !ok || tok != "abc" || idp.refreshed != 0 {
		t.Fatalf("tok=%q ok=%v err=%v refreshed=%d", tok, ok, err, idp.refreshed)
	}
}

func TestAccessWithoutTokenIsNotOk(t *testing.T) {
	s, _, org, uid := setup(t)
	if _, ok, err := s.Access(context.Background(), org, uid); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
}

func TestAccessRefreshesNearExpiryAndKeepsTheRotatedRefreshToken(t *testing.T) {
	s, idp, org, uid := setup(t)
	ctx := context.Background()
	_ = s.Save(ctx, org, uid, "c1", &oauth2.Token{AccessToken: "velho", RefreshToken: "r1", Expiry: time.Now().Add(time.Minute)})
	tok, ok, err := s.Access(ctx, org, uid)
	if err != nil || !ok || tok != "novo" || idp.refreshed != 1 {
		t.Fatalf("tok=%q ok=%v err=%v refreshed=%d", tok, ok, err, idp.refreshed)
	}
	r, _ := s.load(ctx, uid)
	if r.refresh != "refresh-2" {
		t.Fatalf("refresh token = %q", r.refresh)
	}
	_, _, _ = s.Access(ctx, org, uid)
	if idp.refreshed != 1 {
		t.Fatalf("renovou de novo com o token novo válido: %d", idp.refreshed)
	}
}

func TestAccessForgetsATokenTheProviderRefuses(t *testing.T) {
	s, idp, org, uid := setup(t)
	ctx := context.Background()
	_ = s.Save(ctx, org, uid, "c1", &oauth2.Token{AccessToken: "velho", RefreshToken: "r1", Expiry: time.Now().Add(-time.Minute)})
	idp.err = &oauth2.RetrieveError{Response: &http.Response{StatusCode: http.StatusBadRequest}}
	if _, ok, err := s.Access(ctx, org, uid); ok || err != nil {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if r, _ := s.load(ctx, uid); r != nil {
		t.Fatal("token recusado deve ser apagado")
	}
}
