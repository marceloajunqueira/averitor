package appaccess

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/gateway"
	"github.com/averitor/averitor/internal/providers"
)

// Syncer leva a política de cada app ao provedor de acesso (Cloudflare Zero Trust) e guarda o resultado. Só chama o
// provedor quando o que ele deve ter mudou (hash) ou quando a última tentativa falhou.
type Syncer struct {
	DB  *db.DB
	Svc *Service
	// Provider devolve o provedor de acesso da organização e o nome dele; (nil, "", nil) se não há nenhum.
	Provider func(ctx context.Context, orgID string) (providers.AccessProvider, string, error)
	Log      *slog.Logger
	Now      func() time.Time

	mu sync.Mutex // uma sincronização por vez: duas criações em paralelo duplicariam a aplicação no provedor
}

func (y *Syncer) now() time.Time {
	if y.Now != nil {
		return y.Now()
	}
	return time.Now()
}

type syncRow struct {
	Provider, Host, RemoteApp, RemotePolicy, Hash, State, Error string
	SyncedAt                                                    string
}

func (y *Syncer) load(ctx context.Context, appID string) (*syncRow, error) {
	var r syncRow
	var at sql.NullString
	err := y.DB.Read.QueryRowContext(ctx, `SELECT provider, host, remote_app_id, remote_policy_id, hash, state, error, synced_at FROM app_access_sync WHERE app_id = ?`, appID).
		Scan(&r.Provider, &r.Host, &r.RemoteApp, &r.RemotePolicy, &r.Hash, &r.State, &r.Error, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	r.SyncedAt = at.String
	return &r, err
}

func (y *Syncer) save(ctx context.Context, appID string, r syncRow) error {
	_, err := y.DB.Write.ExecContext(ctx, `INSERT INTO app_access_sync (app_id, provider, host, remote_app_id, remote_policy_id, hash, state, error, synced_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(app_id) DO UPDATE SET provider = excluded.provider, host = excluded.host, remote_app_id = excluded.remote_app_id,
		  remote_policy_id = excluded.remote_policy_id, hash = excluded.hash, state = excluded.state, error = excluded.error, synced_at = excluded.synced_at`,
		appID, r.Provider, r.Host, r.RemoteApp, r.RemotePolicy, r.Hash, r.State, r.Error, nullIfEmpty(r.SyncedAt))
	return err
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (y *Syncer) forget(ctx context.Context, appID string) error {
	_, err := y.DB.Write.ExecContext(ctx, `DELETE FROM app_access_sync WHERE app_id = ?`, appID)
	return err
}

func specHash(provider string, spec providers.AccessSpec) string {
	emails := append([]string(nil), spec.Emails...)
	sort.Strings(emails)
	domains := append([]string(nil), spec.Domains...)
	sort.Strings(domains)
	// o "v2" força uma nova sincronização de tudo quando muda o que o provedor guarda além da política (aqui, o nome dela por app)
	sum := sha256.Sum256([]byte("v2\n" + provider + "\n" + spec.Name + "\n" + spec.Host + "\n" + boolStr(spec.Public) + "\n" + strings.Join(emails, ",") + "\n" + strings.Join(domains, ",")))
	return hex.EncodeToString(sum[:])
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (y *Syncer) warn(msg string, args ...any) {
	if y.Log != nil {
		y.Log.Warn(msg, args...)
	}
}

// one sincroniza um app (desired nil = não é mais gerenciado: some do provedor).
func (y *Syncer) one(ctx context.Context, prov providers.AccessProvider, pname, appID string, d *AppAccess, row *syncRow) error {
	host := ""
	if d != nil {
		host = gateway.HostOf(d.App.PublicURL)
	}
	if d == nil || host == "" {
		if row == nil {
			return nil
		}
		if row.RemoteApp != "" && row.Provider == pname {
			if err := prov.Remove(ctx, providers.RemoteAccess{AppID: row.RemoteApp, PolicyID: row.RemotePolicy}); err != nil {
				return err
			}
		}
		return y.forget(ctx, appID)
	}
	spec := providers.AccessSpec{Name: "Averitor: " + d.App.Name, Host: host, Public: d.Policy.Mode == ModePublic, Emails: d.Emails, Domains: d.Domains}
	hash := specHash(pname, spec)
	var cur providers.RemoteAccess
	if row != nil && row.Provider == pname {
		if row.State == "synced" && row.Hash == hash && row.Host == host {
			return nil
		}
		cur = providers.RemoteAccess{AppID: row.RemoteApp, PolicyID: row.RemotePolicy}
		if row.Host != "" && row.Host != host && cur.AppID != "" { // o endereço do app mudou: a aplicação antiga sai
			if err := prov.Remove(ctx, cur); err != nil {
				return y.fail(ctx, appID, pname, host, row, err)
			}
			cur = providers.RemoteAccess{}
		}
	}
	res, err := prov.Ensure(ctx, spec, cur)
	if err != nil {
		return y.fail(ctx, appID, pname, host, row, err)
	}
	return y.save(ctx, appID, syncRow{Provider: pname, Host: host, RemoteApp: res.AppID, RemotePolicy: res.PolicyID, Hash: hash, State: "synced",
		SyncedAt: y.now().UTC().Format(time.RFC3339)})
}

// fail grava o erro (sem segredos) mantendo o que já se sabe do provedor, para a próxima tentativa continuar dali.
func (y *Syncer) fail(ctx context.Context, appID, pname, host string, row *syncRow, cause error) error {
	r := syncRow{Provider: pname, Host: host, State: "error", Error: providers.Redact(cause.Error())}
	if len(r.Error) > 400 {
		r.Error = r.Error[:400]
	}
	if row != nil && row.Provider == pname {
		r.RemoteApp, r.RemotePolicy, r.SyncedAt = row.RemoteApp, row.RemotePolicy, row.SyncedAt
	}
	if err := y.save(ctx, appID, r); err != nil {
		y.warn("não foi possível gravar o erro da sincronização de acesso", "app", appID, "err", err)
	}
	return cause
}

// SyncApp sincroniza um app. Sem provedor de acesso, não faz nada.
func (y *Syncer) SyncApp(ctx context.Context, orgID, appID string) error {
	y.mu.Lock()
	defer y.mu.Unlock()
	prov, pname, err := y.Provider(ctx, orgID)
	if err != nil || prov == nil {
		return err
	}
	desired, err := y.Svc.Desired(ctx, orgID)
	if err != nil {
		return err
	}
	row, err := y.load(ctx, appID)
	if err != nil {
		return err
	}
	return y.one(ctx, prov, pname, appID, desired[appID], row)
}

// SyncAll sincroniza todos os apps da organização (tarefa do agendador): corrige o que mudou sem passar pelo portal, como
// entrada e saída de membros das áreas, e tenta de novo o que falhou. Devolve o primeiro erro, depois de tentar todos.
func (y *Syncer) SyncAll(ctx context.Context, orgID string) error {
	y.mu.Lock()
	defer y.mu.Unlock()
	prov, pname, err := y.Provider(ctx, orgID)
	if err != nil || prov == nil {
		return err
	}
	desired, err := y.Svc.Desired(ctx, orgID)
	if err != nil {
		return err
	}
	rows, err := y.DB.Read.QueryContext(ctx, `SELECT s.app_id FROM app_access_sync s JOIN apps a ON a.id = s.app_id WHERE a.org_id = ?`, orgID)
	if err != nil {
		return err
	}
	ids := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids[id] = true
	}
	rows.Close()
	for id := range desired {
		ids[id] = true
	}
	order := make([]string, 0, len(ids))
	for id := range ids {
		order = append(order, id)
	}
	sort.Strings(order)
	var first error
	for _, id := range order {
		row, err := y.load(ctx, id)
		if err == nil {
			err = y.one(ctx, prov, pname, id, desired[id], row)
		}
		if err != nil {
			y.warn("falha ao sincronizar o acesso do app", "app", id, "err", err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// Remove tira a proteção do app do provedor (antes de excluir o app, que apaga o registro dos ids remotos).
func (y *Syncer) Remove(ctx context.Context, orgID, appID string) error {
	y.mu.Lock()
	defer y.mu.Unlock()
	prov, pname, err := y.Provider(ctx, orgID)
	if err != nil || prov == nil {
		return err
	}
	row, err := y.load(ctx, appID)
	if err != nil || row == nil {
		return err
	}
	if row.RemoteApp != "" && row.Provider == pname {
		if err := prov.Remove(ctx, providers.RemoteAccess{AppID: row.RemoteApp, PolicyID: row.RemotePolicy}); err != nil {
			return err
		}
	}
	return y.forget(ctx, appID)
}

// Status devolve o estado da última sincronização; nil quando ainda não houve nenhuma.
func (y *Syncer) Status(ctx context.Context, appID string) (*SyncView, error) {
	row, err := y.load(ctx, appID)
	if err != nil || row == nil {
		return nil, err
	}
	return &SyncView{State: row.State, Error: row.Error, SyncedAt: row.SyncedAt}, nil
}
