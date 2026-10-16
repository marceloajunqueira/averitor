package github

import (
	"reflect"
	"testing"
)

// O mesmo GitHub App serve ao login do portal e ao dos apps: os dois retornos precisam estar registrados.
func TestManifestRegistersBothLoginCallbacks(t *testing.T) {
	u := ManifestURLs{
		Home: "https://averitor.acme.com", Redirect: "https://averitor.acme.com/api/v1/github-app/callback",
		Login: "https://averitor.acme.com/auth/callback", AppsLogin: "https://averitor.acme.com/apps-auth/callback",
		Setup: "https://averitor.acme.com/admin/integrations", Authorized: "https://averitor.acme.com/api/v1/github-app/authorized",
	}
	org := Manifest("averitor-x", u, false)
	if got, want := org["callback_urls"], []string{u.Login, u.AppsLogin}; !reflect.DeepEqual(got, want) {
		t.Fatalf("organização: %v", got)
	}
	personal := Manifest("averitor-x", u, true)
	if got, want := personal["callback_urls"], []string{u.Authorized, u.Login, u.AppsLogin}; !reflect.DeepEqual(got, want) {
		t.Fatalf("conta pessoal: %v", got)
	}
}
