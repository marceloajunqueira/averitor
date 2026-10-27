package platform

import (
	"context"
	"encoding/json"
	"github.com/averitor/averitor/internal/orgctx"
	"os"
	"path/filepath"
	"time"
)

// RemovalSummary lista o que existe fora do Averitor e continua existindo depois da remoção (FR-008a): o Averitor nunca
// apaga repositórios, apps publicados nem conexões do tenant, só os dados dele.
type RemovalSummary struct {
	Repos         []string `json:"repos"`
	PublishedApps []string `json:"publishedApps"`
	Connections   []string `json:"connections"`
}

// RemovalSummary consulta o banco do tenant.
func (t *Tenants) RemovalSummary(ctx context.Context, id string) (*RemovalSummary, error) {
	if _, err := t.Get(ctx, id); err != nil {
		return nil, err
	}
	out := &RemovalSummary{Repos: []string{}, PublishedApps: []string{}, Connections: []string{}}
	err := t.Pool.With(ctx, id, func(c context.Context) error {
		d := t.Pool.DB()
		rows, err := d.Read.QueryContext(c, `SELECT name, repo_ref, public_url FROM apps ORDER BY name`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var name, repoRef, publicURL string
			if err := rows.Scan(&name, &repoRef, &publicURL); err != nil {
				rows.Close()
				return err
			}
			var ref map[string]any
			_ = json.Unmarshal([]byte(repoRef), &ref)
			if len(ref) > 0 {
				out.Repos = append(out.Repos, name)
			}
			if publicURL != "" {
				out.PublishedApps = append(out.PublishedApps, name+" ("+publicURL+")")
			}
		}
		rows.Close()
		crows, err := d.Read.QueryContext(c, `SELECT name || ' (' || provider || ')' FROM connections ORDER BY name`)
		if err != nil {
			return err
		}
		defer crows.Close()
		for crows.Next() {
			var n string
			if err := crows.Scan(&n); err != nil {
				return err
			}
			out.Connections = append(out.Connections, n)
		}
		return crows.Err()
	})
	return out, err
}

// Remove leva o tenant a "removing": ele fica bloqueado e os dados são mantidos por tenant_removal_days, durante os quais
// CancelRemoval desfaz. confirm tem de ser o slug.
func (t *Tenants) Remove(ctx context.Context, actor, id, confirm, reason string) error {
	tn, err := t.Get(ctx, id)
	if err != nil {
		return err
	}
	if tn.State != StateActive && tn.State != StateSuspended && tn.State != StateMigrationFailed {
		return ErrStateInvalid
	}
	if NormalizeSlug(confirm) != tn.Slug {
		return ErrConfirmMismatch
	}
	if err := t.guard(ctx, id); err != nil {
		return err
	}
	now := t.now().UTC()
	due := now.Add(time.Duration(IntSetting(ctx, t.Plat, SettingRemovalDays)) * 24 * time.Hour)
	if _, err := t.Plat.Write.ExecContext(ctx,
		`UPDATE tenants SET state = 'removing', suspend_reason = ?, removal_requested_at = ?, removal_due_at = ?, apps_stopped = 0 WHERE id = ?`,
		reason, now.Format(time.RFC3339Nano), due.Format(time.RFC3339Nano), id); err != nil {
		return err
	}
	t.reload(ctx)
	t.record(ctx, actor, "tenant.remove", id, reason, map[string]any{"dueAt": due.Format(time.RFC3339)})
	if tn.State == StateActive {
		if t.Hooks.Suspend != nil {
			if err := t.Hooks.Suspend(orgctx.With(ctx, id), id); err != nil {
				t.log().Warn("falha ao desligar a fila e os ambientes do tenant em remoção", "tenant", id, "err", err)
			}
		}
	}
	return nil
}

// CancelRemoval volta o tenant a suspenso durante o prazo de retenção.
func (t *Tenants) CancelRemoval(ctx context.Context, actor, id string) error {
	tn, err := t.Get(ctx, id)
	if err != nil {
		return err
	}
	if tn.State != StateRemoving {
		return ErrStateInvalid
	}
	if _, err := t.Plat.Write.ExecContext(ctx, `UPDATE tenants SET state = 'suspended', removal_requested_at = NULL, removal_due_at = NULL WHERE id = ?`, id); err != nil {
		return err
	}
	t.reload(ctx)
	t.record(ctx, actor, "tenant.cancel_removal", id, "", nil)
	return nil
}

// PurgeDue é a tarefa global que conclui as remoções vencidas: apaga tenants/<id>/ e o que vive fora do banco, e deixa só a
// linha de tenants (estado removed) para a auditoria. Recursos externos não são tocados. Devolve quantos removeu.
func (t *Tenants) PurgeDue(ctx context.Context) (int, error) {
	rows, err := t.Plat.Read.QueryContext(ctx, `SELECT id FROM tenants WHERE state = 'removing' AND removal_due_at IS NOT NULL AND removal_due_at <= ?`, t.now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	n := 0
	for _, id := range ids {
		if err := t.purge(ctx, id); err != nil {
			t.log().Warn("não foi possível concluir a remoção do tenant", "tenant", id, "err", err)
			continue
		}
		n++
	}
	return n, nil
}

func (t *Tenants) purge(ctx context.Context, id string) error {
	if t.Hooks.RemoveData != nil {
		if err := t.Hooks.RemoveData(orgctx.With(ctx, id), id); err != nil {
			return err
		}
	}
	t.Pool.Forget(id)
	if err := os.RemoveAll(filepath.Dir(t.Pool.Path(id))); err != nil {
		return err
	}
	tx, err := t.Plat.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM tenant_hosts WHERE tenant_id = ?`,
		`DELETE FROM tenant_bootstrap_sessions WHERE tenant_id = ?`,
		`DELETE FROM tenant_invites WHERE tenant_id = ?`,
		`UPDATE tenants SET state = 'removed', company = '{}', apps_stopped = 0 WHERE id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	t.reload(ctx)
	t.record(ctx, "sistema", "tenant.purged", id, "", nil)
	return nil
}
