// Package pubbackup faz o backup, a restauração e o monitoramento dos apps publicados (spec 007): volumes persistentes e variáveis do
// destino de publicação, guardados cifrados nos mesmos destinos dos demais backups, e o limite de tamanho dos volumes.
package pubbackup

import (
	"context"
	"errors"
	"net/http"

	"github.com/averitor/averitor/internal/api/apierr"
)

// CodeVolumeLimit é o código da recusa por limite de volumes (422 na API).
const CodeVolumeLimit = "volume_limit_exceeded"

// ErrVolumeLimit é o erro-sentinela da recusa: errors.Is(err, ErrVolumeLimit) vale para qualquer *VolumeLimitError.
var ErrVolumeLimit = errors.New("os dados do app passaram do limite de volumes")

// VolumeLimitError diz quanto o app usa, qual é o limite e a quem pedir aumento; vira 422 com esses parâmetros.
type VolumeLimitError struct {
	UsedBytes  int64
	LimitBytes int64
	Contact    string
}

func (e *VolumeLimitError) Error() string { return ErrVolumeLimit.Error() }

// Is faz errors.Is(err, ErrVolumeLimit) valer.
func (e *VolumeLimitError) Is(target error) bool { return target == ErrVolumeLimit }

// APIError implementa apierr.Coded.
func (e *VolumeLimitError) APIError() *apierr.Error {
	return apierr.New(http.StatusUnprocessableEntity, CodeVolumeLimit, map[string]any{
		"usedBytes": e.UsedBytes, "limitBytes": e.LimitBytes, "contact": e.Contact,
	})
}

// Gate é consultado antes de ligar, reiniciar ou republicar um app pelo Averitor. Devolve *VolumeLimitError quando os volumes passaram
// do limite. Parar um app nunca passa pelo Gate, e o app em execução não é derrubado.
type Gate interface {
	Check(ctx context.Context, appID string) error
}

// NopGate sempre libera; vale onde o limite não está configurado.
type NopGate struct{}

// Check implementa Gate.
func (NopGate) Check(context.Context, string) error { return nil }
