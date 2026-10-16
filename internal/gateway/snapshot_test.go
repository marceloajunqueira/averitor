package gateway

import "testing"

func TestStoreAllowedByEmailOrExactDomain(t *testing.T) {
	s := &Store{}
	snap := &Snapshot{Routes: map[string]Route{
		"a.apps.acme.com": {AppID: "a", Visibility: VisibilityProtected, Emails: []string{"Admin@Acme.com"}, Domains: []string{"Acme.com"}},
		"b.apps.acme.com": {AppID: "b", Visibility: VisibilityProtected, Emails: []string{"admin@acme.com"}},
	}}
	s.cur = newView(snap, ETagOf(snap))

	for _, c := range []struct {
		host, email string
		want        bool
	}{
		{"a.apps.acme.com", "admin@acme.com", true},
		{"a.apps.acme.com", "ANA@ACME.COM", true},
		{"a.apps.acme.com", "ana@sub.acme.com", false},
		{"a.apps.acme.com", "ana@evilacme.com", false},
		{"a.apps.acme.com", "sem-arroba", false},
		{"a.apps.acme.com", "ana@", false},
		{"b.apps.acme.com", "ana@acme.com", false},
		{"b.apps.acme.com", "admin@acme.com", true},
		{"c.apps.acme.com", "ana@acme.com", false},
	} {
		if got := s.Allowed(c.host, c.email); got != c.want {
			t.Errorf("Allowed(%q, %q) = %v, quer %v", c.host, c.email, got, c.want)
		}
	}
}

func TestSnapshotETagChangesWithDomains(t *testing.T) {
	a := &Snapshot{Routes: map[string]Route{"h": {AppID: "a", Emails: []string{"x@acme.com"}}}}
	b := &Snapshot{Routes: map[string]Route{"h": {AppID: "a", Emails: []string{"x@acme.com"}, Domains: []string{"acme.com"}}}}
	if ETagOf(a) == ETagOf(b) {
		t.Fatal("abrir para o domínio precisa mudar o ETag, senão o gateway não busca o snapshot novo")
	}
}
