package auth

import "strings"

// DomainAllowed diz se o e-mail pertence a um dos domínios autorizados. Lista vazia não restringe por domínio: quem decide
// é o chamador (no login do portal, lista vazia só admite pessoas já cadastradas; nos apps, a política de acesso).
// Subdomínios não valem: "filial.acme.com" precisa estar na lista para entrar.
func DomainAllowed(email string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	_, domain, ok := strings.Cut(strings.ToLower(strings.TrimSpace(email)), "@")
	if !ok || domain == "" {
		return false
	}
	for _, d := range allowed {
		if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(d), "@"), domain) {
			return true
		}
	}
	return false
}
