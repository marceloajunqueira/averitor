package appaccess

import (
	"testing"
	"time"
)

func TestNormalizeEmailAndDomains(t *testing.T) {
	for in, want := range map[string]string{" Ana@Acme.COM ": "ana@acme.com", "a.b+c@sub.acme.com.br": "a.b+c@sub.acme.com.br"} {
		if got, err := NormalizeEmail(in); err != nil || got != want {
			t.Fatalf("%q -> %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "sem-arroba", "a@b", "a b@acme.com", "@acme.com", "a@@acme.com"} {
		if _, err := NormalizeEmail(bad); err == nil {
			t.Fatalf("%q deveria ser inválido", bad)
		}
	}
	if !domainIn("ana@acme.com", []string{"@ACME.com"}) || !domainIn("ana@mail.acme.com", []string{"acme.com"}) || domainIn("ana@evilacme.com", []string{"acme.com"}) {
		t.Fatal("regra de domínio")
	}
}

func TestHeartbeatsTrackGatewayAndHosts(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := &Heartbeats{Now: func() time.Time { return now }}
	if h.Alive(time.Minute) || h.Receiving("a.apps.acme.com", time.Minute) {
		t.Fatal("sem aviso nenhum não há gateway")
	}
	h.Record(4, map[string]time.Time{"a.apps.acme.com": now.Add(-time.Minute)})
	if !h.Alive(3*time.Minute) || !h.Receiving("a.apps.acme.com", 10*time.Minute) || h.Receiving("b.apps.acme.com", 10*time.Minute) || h.Version() != 4 {
		t.Fatal("aviso recente")
	}
	now = now.Add(20 * time.Minute)
	if h.Alive(3*time.Minute) || h.Receiving("a.apps.acme.com", 10*time.Minute) {
		t.Fatal("aviso antigo")
	}
}

func TestEmailInDomainsIsExact(t *testing.T) {
	list := []string{"acme.com"}
	for email, want := range map[string]bool{
		"ana@acme.com": true, "ANA@ACME.COM": true, "ana@sub.acme.com": false, "ana@evilacme.com": false, "ana@": false, "sem-arroba": false,
	} {
		if got := EmailInDomains(email, list); got != want {
			t.Errorf("EmailInDomains(%q) = %v, quer %v", email, got, want)
		}
	}
}
