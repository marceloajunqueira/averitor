package scheduler

import (
	"context"
	"errors"

	"github.com/craftero/craftero/internal/aikeys"
	"github.com/craftero/craftero/internal/alerts"
)

// AIKeyProbe testa cada chave de IA em uso com uma chamada barata ao endpoint e gera o alerta
// ai_key_invalid quando ela deixa de valer (revogada, expirada). Falha de rede não gera alerta: o endpoint pode
// estar só indisponível, e o problema aparece nos outros sinais.
type AIKeyProbe struct {
	Keys     *aikeys.Service
	Alerts   *alerts.Service
	Validate func(ctx context.Context, ai aikeys.AI, key string) error
}

// Run é a tarefa do agendador (a cada hora).
func (p *AIKeyProbe) Run(ctx context.Context) error {
	probes, err := p.Keys.InUse(ctx)
	if err != nil {
		return err
	}
	for _, k := range probes {
		if err := p.Validate(ctx, k.Key.AI, k.Secret); errors.Is(err, aikeys.ErrKeyRejected) {
			if err := p.Alerts.Create(ctx, alerts.Alert{
				OrgID: k.OrgID, Kind: alerts.KindAIKeyInvalid, Severity: alerts.SeverityHigh,
				MessageKey: "alert.ai_key_invalid", Params: map[string]any{"name": k.Key.Name, "model": k.Key.Model},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
