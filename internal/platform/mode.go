package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/averitor/averitor/internal/config"
	"github.com/averitor/averitor/internal/db"
)

// Mode é o modo de instalação (spec 004).
type Mode string

// Modos de instalação.
const (
	Standalone  Mode = config.ModeStandalone
	MultiTenant Mode = config.ModeMultiTenant
)

// ErrModeConflict é devolvido quando AVERITOR_MODE contradiz o modo já gravado na instalação.
var ErrModeConflict = errors.New("o AVERITOR_MODE contradiz o modo gravado na instalação")

const modeKey = "mode"

// ResolveMode devolve o modo da instalação. Na primeira subida vale o pedido (AVERITOR_MODE; vazio = standalone) e ele é
// gravado em install_meta; nas seguintes vale o gravado, e um pedido diferente recusa a subida, para ninguém voltar a um
// modo por engano (a troca de standalone para multi-tenant é a conversão guiada, e a volta não existe).
func ResolveMode(ctx context.Context, plat *db.DB, requested string) (Mode, error) {
	var stored string
	err := plat.Read.QueryRowContext(ctx, `SELECT value FROM install_meta WHERE key = ?`, modeKey).Scan(&stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		m := Mode(requested)
		if m == "" {
			m = Standalone
		}
		if m != Standalone && m != MultiTenant {
			return "", fmt.Errorf("modo desconhecido %q", requested)
		}
		if _, err := plat.Write.ExecContext(ctx, `INSERT OR IGNORE INTO install_meta (key, value) VALUES (?, ?)`, modeKey, string(m)); err != nil {
			return "", err
		}
		return m, nil
	case err != nil:
		return "", err
	}
	if requested != "" && requested != stored {
		return "", fmt.Errorf("%w: a instalação está gravada como %q e AVERITOR_MODE pede %q; remova a variável ou use a conversão guiada",
			ErrModeConflict, stored, requested)
	}
	return Mode(stored), nil
}

// SetMode grava o modo (usado só pela conversão guiada).
func SetMode(ctx context.Context, plat *db.DB, m Mode) error {
	_, err := plat.Write.ExecContext(ctx, `INSERT OR REPLACE INTO install_meta (key, value) VALUES (?, ?)`, modeKey, string(m))
	return err
}
