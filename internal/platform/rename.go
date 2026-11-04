package platform

import (
	"context"
	"strconv"
	"time"
)

// RenameResult é o que a central mostra depois de renomear.
type RenameResult struct {
	Tenant    *Tenant `json:"tenant"`
	OldHost   string  `json:"oldHost"`
	AliasDays int     `json:"aliasDays"`
	// Warning lembra o que a pessoa precisa atualizar fora do Averitor: o endereço de retorno do login e os webhooks.
	Warning string `json:"warning"`
}

// Rename troca o slug: o endereço novo vira o principal, o antigo vira alias (redireciona GET/HEAD com 308 e continua
// aceitando webhooks) por alias_days, o slug antigo fica reservado, e as sessões do tenant são encerradas porque o cookie é
// do host.
func (t *Tenants) Rename(ctx context.Context, actor, id, newSlug string) (*RenameResult, error) {
	tn, err := t.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if tn.State != StateActive && tn.State != StateSuspended {
		return nil, ErrStateInvalid
	}
	slug, err := t.Slugs.Check(ctx, newSlug, id)
	if err != nil {
		return nil, err
	}
	if slug == tn.Slug {
		return nil, ErrSlugTaken
	}
	days := IntSetting(ctx, t.Plat, SettingAliasDays)
	now := t.now().UTC()
	until := now.Add(time.Duration(days) * 24 * time.Hour)
	oldHost, newHost := tn.Host, t.HostFor(slug)

	tx, err := t.Plat.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	stamp := now.Format(time.RFC3339Nano)
	// voltar a um endereço que ainda é alias do próprio tenant apaga o alias
	if _, err := tx.ExecContext(ctx, `DELETE FROM tenant_hosts WHERE host = ? AND tenant_id = ? AND kind = 'alias'`, newHost, id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tenant_hosts SET kind = 'alias', expires_at = ? WHERE tenant_id = ? AND kind = 'primary'`, until.Format(time.RFC3339Nano), id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tenant_hosts (host, tenant_id, kind, created_at) VALUES (?, ?, 'primary', ?)`, newHost, id, stamp); err != nil {
		return nil, ErrSlugTaken
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tenants SET slug = ? WHERE id = ?`, slug, id); err != nil {
		return nil, ErrSlugTaken
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO slug_reservations (slug, tenant_id, reserved_until) VALUES (?, ?, ?)
		 ON CONFLICT(slug) DO UPDATE SET tenant_id = excluded.tenant_id, reserved_until = excluded.reserved_until`, tn.Slug, id, until.Format(time.RFC3339Nano)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	t.reload(ctx)
	if t.AfterRename != nil {
		t.AfterRename(ctx, id)
	}
	if err := t.EndSessions(ctx, id); err != nil {
		t.log().Warn("não foi possível encerrar as sessões do tenant renomeado", "tenant", id, "err", err)
	}
	t.record(ctx, actor, "tenant.rename", id, "", map[string]any{"from": tn.Slug, "to": slug, "aliasDays": days})
	out, err := t.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return &RenameResult{Tenant: out, OldHost: oldHost, AliasDays: days,
		Warning: "atualize o endereço de retorno do login e os webhooks para o endereço novo; o antigo redireciona por " + strconv.Itoa(days) + " dias"}, nil
}

// EndSessions encerra as sessões de login do tenant (o cookie é do host e o host mudou).
func (t *Tenants) EndSessions(ctx context.Context, id string) error {
	return t.Pool.With(ctx, id, func(c context.Context) error {
		_, err := t.Pool.DB().Write.ExecContext(c, `DELETE FROM sessions`)
		return err
	})
}
