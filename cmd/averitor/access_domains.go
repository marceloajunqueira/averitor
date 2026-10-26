package main

import (
	"context"
	"encoding/json"

	"github.com/averitor/averitor/internal/connections"
)

// accessDomains devolve de onde vêm os domínios de e-mail da opção "Aberto para o domínio" dos apps. Com a integração do Cloudflare
// Access ligada, quem controla o acesso é o Cloudflare e a lista fica na integração dele (o login dos apps do Averitor só existe
// com o gateway, que não é usado nesse caso). Sem a integração, vale o login dos apps, como sempre foi. A integração do Cloudflare
// sem domínios deixa a opção indisponível: a lista nunca cai no login dos apps, porque seria outra fonte de acesso.
func accessDomains(access, login func(ctx context.Context, orgID string) *connections.Connection) func(ctx context.Context, orgID string) ([]string, error) {
	return func(ctx context.Context, orgID string) ([]string, error) {
		c := access(ctx, orgID)
		if c == nil {
			c = login(ctx, orgID)
		}
		if c == nil {
			return nil, nil
		}
		var lc struct {
			Domains []string `json:"allowedEmailDomains"`
		}
		_ = json.Unmarshal(c.Config, &lc)
		return lc.Domains, nil
	}
}
