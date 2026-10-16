package cloudflare

import (
	"reflect"
	"testing"

	"github.com/averitor/averitor/internal/providers"
)

func TestPolicyBodyUsesEmailsAndDomains(t *testing.T) {
	deny := policyBody(providers.AccessSpec{})
	if deny["decision"] != "deny" {
		t.Fatalf("sem e-mails nem domínios ninguém entra: %v", deny)
	}
	body := policyBody(providers.AccessSpec{Emails: []string{"admin@acme.com"}, Domains: []string{"acme.com"}})
	want := []any{
		map[string]any{"email": map[string]any{"email": "admin@acme.com"}},
		map[string]any{"email_domain": map[string]any{"domain": "acme.com"}},
	}
	if body["decision"] != "allow" || !reflect.DeepEqual(body["include"], want) {
		t.Fatalf("política = %v", body)
	}
	onlyDomain := policyBody(providers.AccessSpec{Domains: []string{"acme.com"}})
	if onlyDomain["decision"] != "allow" || len(onlyDomain["include"].([]any)) != 1 {
		t.Fatalf("só domínio = %v", onlyDomain)
	}
	if pub := policyBody(providers.AccessSpec{Public: true, Domains: []string{"acme.com"}}); pub["decision"] != "bypass" {
		t.Fatalf("público vale sobre o domínio: %v", pub)
	}
}
