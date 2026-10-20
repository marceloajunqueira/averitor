package appenv

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/secrets"
)

// Erros do repositório de variáveis.
var (
	ErrNotFound      = errors.New("variável não encontrada")
	ErrExists        = errors.New("já existe uma variável com esse nome")
	ErrInvalidName   = errors.New("nome de variável inválido")
	ErrValueTooLong  = errors.New("valor acima de 8 KB")
	ErrDeclaredInUse = errors.New("a variável ainda é usada pelo app")
)

// MaxValueBytes é o maior valor de uma variável (data-model.md: até 8 KB).
const MaxValueBytes = 8 << 10

// Origem e estado de uma variável (data-model.md).
const (
	SourceDeclared = "declared"
	SourceManual   = "manual"

	StateDeclared = "declared" // sem valor
	StateSet      = "set"
	StateUnused   = "unused" // deixou de ser declarada no repositório
)

// Row é uma variável como o Averitor a guarda. Value só vem preenchido por OpenValue.
type Row struct {
	ID         string
	OrgID      string
	AppID      string
	Name       string
	IsSecret   bool
	Required   bool
	Source     string
	State      string
	HasValue   bool
	ValueHash  string
	AppliedHex string
	UpdatedBy  string
	UpdatedAt  string
}

// PendingSet diz se há valor novo para enviar ao destino.
func (r Row) PendingSet() bool { return r.HasValue && r.ValueHash != r.AppliedHex }

// PendingRemove diz se a variável deve ser removida do destino (valor retirado depois de aplicado).
func (r Row) PendingRemove() bool { return !r.HasValue && r.AppliedHex != "" }

// Pending diz se algo muda no destino ao aplicar.
func (r Row) Pending() bool { return r.PendingSet() || r.PendingRemove() }

// Repo acessa app_env_vars.
type Repo struct {
	db     *db.DB
	sealer secrets.Sealer
}

func NewRepo(d *db.DB, s secrets.Sealer) *Repo { return &Repo{db: d, sealer: s} }

const cols = `id, org_id, app_id, name, is_secret, required, source, state, value_sealed IS NOT NULL, value_hash, applied_hash, COALESCE(updated_by, ''), updated_at`

func scanRow(row interface{ Scan(...any) error }) (*Row, error) {
	var v Row
	var secret, required, has int
	if err := row.Scan(&v.ID, &v.OrgID, &v.AppID, &v.Name, &secret, &required, &v.Source, &v.State, &has, &v.ValueHash, &v.AppliedHex, &v.UpdatedBy, &v.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	v.IsSecret, v.Required, v.HasValue = secret != 0, required != 0, has != 0
	return &v, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func hashValue(name, value string) string {
	h := sha256.Sum256([]byte(name + "\x00" + value))
	return hex.EncodeToString(h[:])
}

// List devolve as variáveis do app, por nome.
func (r *Repo) List(ctx context.Context, appID string) ([]Row, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT `+cols+` FROM app_env_vars WHERE app_id = ? ORDER BY name`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		v, err := scanRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

func (r *Repo) Get(ctx context.Context, appID, name string) (*Row, error) {
	return scanRow(r.db.Read.QueryRowContext(ctx, `SELECT `+cols+` FROM app_env_vars WHERE app_id = ? AND name = ?`, appID, name))
}

// OpenValue devolve o valor aberto de uma variável (uso interno: envio ao destino e máscara de logs; nunca para a API).
func (r *Repo) OpenValue(ctx context.Context, appID, name string) (string, bool, error) {
	var sealed []byte
	err := r.db.Read.QueryRowContext(ctx, `SELECT value_sealed FROM app_env_vars WHERE app_id = ? AND name = ?`, appID, name).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, ErrNotFound
	}
	if err != nil || sealed == nil {
		return "", false, err
	}
	plain, err := r.sealer.Open(ctx, sealed)
	if err != nil {
		return "", false, err
	}
	return string(plain), true, nil
}

// SecretValues devolve os valores abertos dos segredos do app, para mascarar logs.
func (r *Repo) SecretValues(ctx context.Context, appID string) ([]string, error) {
	rows, err := r.db.Read.QueryContext(ctx, `SELECT value_sealed FROM app_env_vars WHERE app_id = ? AND is_secret = 1 AND value_sealed IS NOT NULL`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var sealed []byte
		if err := rows.Scan(&sealed); err != nil {
			return nil, err
		}
		if plain, err := r.sealer.Open(ctx, sealed); err == nil {
			out = append(out, string(plain))
		}
	}
	return out, rows.Err()
}

// Values devolve os valores abertos das variáveis com valor, para enviar ao destino.
func (r *Repo) Values(ctx context.Context, appID string, names []string) (map[string]string, error) {
	out := make(map[string]string, len(names))
	for _, n := range names {
		v, ok, err := r.OpenValue(ctx, appID, n)
		if err != nil {
			return nil, err
		}
		if ok {
			out[n] = v
		}
	}
	return out, nil
}

// SyncDeclared atualiza as variáveis declaradas pelo compose.yaml: cria as novas (sem valor), marca como não usadas as
// declaradas que sumiram e reativa as que voltaram. Devolve os nomes das novas.
func (r *Repo) SyncDeclared(ctx context.Context, orgID, appID string, declared []Declared) ([]string, error) {
	existing, err := r.List(ctx, appID)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]Row, len(existing))
	for _, v := range existing {
		byName[v.Name] = v
	}
	now := db.Now()
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var added []string
	seen := map[string]bool{}
	for _, d := range declared {
		seen[d.Name] = true
		cur, ok := byName[d.Name]
		if !ok {
			if _, err := tx.ExecContext(ctx, `INSERT INTO app_env_vars (id, org_id, app_id, name, is_secret, required, source, state, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, 'declared', 'declared', ?)`, db.NewID(), orgID, appID, d.Name, boolInt(d.Secret), boolInt(d.Required), now); err != nil {
				return nil, err
			}
			added = append(added, d.Name)
			continue
		}
		state := cur.State
		if state == StateUnused {
			state = StateDeclared
			if cur.HasValue {
				state = StateSet
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE app_env_vars SET required = ?, state = ?, updated_at = ? WHERE id = ?`, boolInt(d.Required), state, now, cur.ID); err != nil {
			return nil, err
		}
		if !cur.HasValue && cur.State == StateUnused {
			added = append(added, d.Name) // voltou a ser usada, ainda sem valor
		}
	}
	for _, v := range existing {
		if !seen[v.Name] && v.Source == SourceDeclared && v.State != StateUnused {
			if _, err := tx.ExecContext(ctx, `UPDATE app_env_vars SET state = 'unused', updated_at = ? WHERE id = ?`, now, v.ID); err != nil {
				return nil, err
			}
		}
	}
	return added, tx.Commit()
}

// Create cria uma variável manual (nome novo).
func (r *Repo) Create(ctx context.Context, orgID, appID, actorID, name, value string, isSecret bool) error {
	if !NamePattern.MatchString(name) {
		return ErrInvalidName
	}
	if len(value) > MaxValueBytes {
		return ErrValueTooLong
	}
	if _, err := r.Get(ctx, appID, name); err == nil {
		return ErrExists
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	var sealed any
	hash, state := "", StateDeclared
	if value != "" {
		b, err := r.sealer.Seal(ctx, []byte(value))
		if err != nil {
			return err
		}
		sealed, hash, state = b, hashValue(name, value), StateSet
	}
	_, err := r.db.Write.ExecContext(ctx, `INSERT INTO app_env_vars (id, org_id, app_id, name, is_secret, source, state, value_sealed, value_hash, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, 'manual', ?, ?, ?, ?, ?)`, db.NewID(), orgID, appID, name, boolInt(isSecret), state, sealed, hash, nullable(actorID), db.Now())
	return err
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Update altera o valor (value != nil; vazio retira o valor) e/ou o indicador de segredo (isSecret != nil).
func (r *Repo) Update(ctx context.Context, appID, actorID, name string, value *string, isSecret *bool) error {
	cur, err := r.Get(ctx, appID, name)
	if err != nil {
		return err
	}
	now := db.Now()
	if isSecret != nil {
		if _, err := r.db.Write.ExecContext(ctx, `UPDATE app_env_vars SET is_secret = ?, updated_by = ?, updated_at = ? WHERE id = ?`, boolInt(*isSecret), nullable(actorID), now, cur.ID); err != nil {
			return err
		}
	}
	if value == nil {
		return nil
	}
	if len(*value) > MaxValueBytes {
		return ErrValueTooLong
	}
	if *value == "" {
		state := cur.State
		if state == StateSet {
			state = StateDeclared
		}
		_, err := r.db.Write.ExecContext(ctx, `UPDATE app_env_vars SET value_sealed = NULL, value_hash = '', state = ?, updated_by = ?, updated_at = ? WHERE id = ?`,
			state, nullable(actorID), now, cur.ID)
		return err
	}
	sealed, err := r.sealer.Seal(ctx, []byte(*value))
	if err != nil {
		return err
	}
	state := cur.State
	if state == StateDeclared {
		state = StateSet
	}
	_, err = r.db.Write.ExecContext(ctx, `UPDATE app_env_vars SET value_sealed = ?, value_hash = ?, state = ?, updated_by = ?, updated_at = ? WHERE id = ?`,
		sealed, hashValue(name, *value), state, nullable(actorID), now, cur.ID)
	return err
}

// Delete exclui a variável. Declarada e ainda usada não pode ser excluída. Se já foi aplicada ao destino, a linha fica
// como pendente de remoção (sem valor, applied_hash preenchido, estado "unused") até o próximo Apply; senão some na hora.
func (r *Repo) Delete(ctx context.Context, appID, name string) error {
	cur, err := r.Get(ctx, appID, name)
	if err != nil {
		return err
	}
	if cur.Source == SourceDeclared && cur.State != StateUnused {
		return ErrDeclaredInUse
	}
	if cur.AppliedHex == "" {
		_, err := r.db.Write.ExecContext(ctx, `DELETE FROM app_env_vars WHERE id = ?`, cur.ID)
		return err
	}
	_, err = r.db.Write.ExecContext(ctx, `UPDATE app_env_vars SET value_sealed = NULL, value_hash = '', state = 'unused', updated_at = ? WHERE id = ?`, db.Now(), cur.ID)
	return err
}

// MarkApplied registra o que foi enviado ao destino: valores aplicados (hash) e nomes removidos. Variáveis removidas e
// em estado "unused" somem do banco.
func (r *Repo) MarkApplied(ctx context.Context, appID string, applied map[string]string, removed []string) error {
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for name, hash := range applied {
		if _, err := tx.ExecContext(ctx, `UPDATE app_env_vars SET applied_hash = ? WHERE app_id = ? AND name = ?`, hash, appID, name); err != nil {
			return err
		}
	}
	for _, name := range removed {
		if _, err := tx.ExecContext(ctx, `DELETE FROM app_env_vars WHERE app_id = ? AND name = ? AND state = 'unused' AND value_sealed IS NULL`, appID, name); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE app_env_vars SET applied_hash = '' WHERE app_id = ? AND name = ?`, appID, name); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ImportApplied registra variáveis que já existiam no destino (apps anteriores à gestão pelo portal): o valor é
// selado e já conta como aplicado.
func (r *Repo) ImportApplied(ctx context.Context, orgID, appID string, vars map[string]string) error {
	tx, err := r.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for name, value := range vars {
		if !NamePattern.MatchString(name) || len(value) > MaxValueBytes || strings.TrimSpace(name) == "" || reserved(name) {
			continue
		}
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM app_env_vars WHERE app_id = ? AND name = ?`, appID, name).Scan(&exists); err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		sealed, err := r.sealer.Seal(ctx, []byte(value))
		if err != nil {
			return err
		}
		h := hashValue(name, value)
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_env_vars (id, org_id, app_id, name, is_secret, source, state, value_sealed, value_hash, applied_hash, updated_at)
			VALUES (?, ?, ?, ?, ?, 'manual', 'set', ?, ?, ?, ?)`, db.NewID(), orgID, appID, name, boolInt(InferSecret(name)), sealed, h, h, db.Now()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// HashOf calcula o hash que identifica um valor (comparação com o destino, sem guardar o texto).
func HashOf(name, value string) string { return hashValue(name, value) }
