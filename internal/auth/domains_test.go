package auth

import "testing"

func TestDomainAllowed(t *testing.T) {
	list := []string{"acme.com", "@Filial.Acme.com"}
	cases := map[string]bool{
		"maria@acme.com":        true,
		"Maria@ACME.com":        true,
		"joao@filial.acme.com":  true,
		"eve@evil.com":          false,
		"eve@sub.acme.com":      false,
		"eve@acme.com.evil.com": false,
		"semarroba":             false,
		"":                      false,
		"x@":                    false,
	}
	for email, want := range cases {
		if got := DomainAllowed(email, list); got != want {
			t.Errorf("DomainAllowed(%q) = %v, quer %v", email, got, want)
		}
	}
	if !DomainAllowed("qualquer@lugar.com", nil) || !DomainAllowed("qualquer@lugar.com", []string{}) {
		t.Fatal("lista vazia autoriza qualquer domínio")
	}
}
