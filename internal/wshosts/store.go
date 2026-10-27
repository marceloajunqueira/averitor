package wshosts

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
)

// LocalID é o id fixo do servidor local (onde o Averitor roda): existe sempre, sem cadastro nem credenciais.
const LocalID = "local"

// Tipos de host.
const (
	KindLocal  = "local"
	KindRemote = "remote"
)

// Estados guardados de um host (o "indisponível" é derivado de UnreachableSince).
const (
	StateAvailable = "available"
	StateDisabled  = "disabled"
	StateDraining  = "draining"
	StateLost      = "lost"
)

// Estado exibido (Host.Display): os guardados mais o indisponível.
const DisplayUnreachable = "unreachable"

// Erros do registro.
var (
	ErrNotFound      = errors.New("host.not_found")
	ErrNameTaken     = errors.New("host.name_taken")
	ErrBadState      = errors.New("host.bad_state")
	ErrLimitRange    = errors.New("host.limit_range")
	ErrHasPlacements = errors.New("host.has_environments")
	// ErrHasTenants: o servidor é o servidor de algum tenant e só pode ser removido depois de mover os tenants.
	ErrHasTenants = errors.New("host.has_tenants")
	// ErrBadOrigin: AGENT_ALLOW_CIDR inválido (IP ou CIDR malformado, ou mais de 16 itens).
	ErrBadOrigin  = errors.New("host.bad_origin")
	ErrLocalFixed = errors.New("host.local_fixed")
	ErrIsLost     = errors.New("host.lost")
)

// Host é um servidor com Docker onde ambientes rodam.
type Host struct {
	ID               string
	Kind             string
	Name             string
	Address          string
	SecretEnc        []byte
	State            string
	MemLimitPct      int
	DiskLimitPct     int
	LostReason       string
	LostAt           string
	UnreachableSince string
	FailCount        int
	LastError        string
	AgentVersion     string
	APIVersion       int
	DockerVersion    string
	DockerID         string
	Arch             string
	MemTotal         int64
	MemAvailable     int64
	DiskTotal        int64
	DiskFree         int64
	EnvMemUsed       int64
	CPUs             int
	CPUPercent       float64
	// AllowedOrigins é o AGENT_ALLOW_CIDR do agente, em forma canônica (vazio = sem restrição); a central só o guarda para montar o ambiente de instalação.
	AllowedOrigins string
	ImageRef       string
	ImageDigest    string
	CheckedAt      string
	CreatedAt      string
	UpdatedAt      string
}

// Display é o estado mostrado: perdido > indisponível > em esvaziamento > desativado > disponível.
func (h *Host) Display() string {
	switch {
	case h.State == StateLost:
		return StateLost
	case h.UnreachableSince != "":
		return DisplayUnreachable
	default:
		return h.State
	}
}

// Store é o registro de hosts, colocações, regras e movimentos no platform.db.
type Store struct {
	DB *db.DB
	// DefaultLimitPct é o limite de segurança inicial de um host novo (SERVER_PROTECT_PERCENT, padrão 90).
	DefaultLimitPct int
	Now             func() time.Time
}

func (s *Store) now() string {
	t := time.Now()
	if s.Now != nil {
		t = s.Now()
	}
	return t.UTC().Format(time.RFC3339)
}

func (s *Store) defaultPct() int {
	if s.DefaultLimitPct >= 50 && s.DefaultLimitPct <= 99 {
		return s.DefaultLimitPct
	}
	return 90
}

const hostCols = `id, kind, name, address, secret_enc, state, mem_limit_pct, disk_limit_pct, lost_reason, COALESCE(lost_at, ''),
  COALESCE(unreachable_since, ''), fail_count, last_error, agent_version, api_version, docker_version, docker_id, arch,
  mem_total, mem_available, disk_total, disk_free, env_mem_used, cpus, cpu_percent, allowed_origins, image_ref, image_digest, COALESCE(checked_at, ''), created_at, updated_at`

type scanner interface{ Scan(dest ...any) error }

func scanHost(r scanner) (*Host, error) {
	var h Host
	err := r.Scan(&h.ID, &h.Kind, &h.Name, &h.Address, &h.SecretEnc, &h.State, &h.MemLimitPct, &h.DiskLimitPct, &h.LostReason, &h.LostAt,
		&h.UnreachableSince, &h.FailCount, &h.LastError, &h.AgentVersion, &h.APIVersion, &h.DockerVersion, &h.DockerID, &h.Arch,
		&h.MemTotal, &h.MemAvailable, &h.DiskTotal, &h.DiskFree, &h.EnvMemUsed, &h.CPUs, &h.CPUPercent, &h.AllowedOrigins, &h.ImageRef, &h.ImageDigest, &h.CheckedAt, &h.CreatedAt, &h.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &h, err
}

// EnsureLocal cria, se faltar, o host "servidor local": disponível, com o limite de segurança padrão e sem credenciais.
func (s *Store) EnsureLocal(ctx context.Context) error {
	now := s.now()
	_, err := s.DB.Write.ExecContext(ctx,
		`INSERT OR IGNORE INTO workspace_hosts (id, kind, name, state, mem_limit_pct, disk_limit_pct, created_at, updated_at)
		 VALUES (?, 'local', 'Servidor local', 'available', ?, ?, ?, ?)`, LocalID, s.defaultPct(), s.defaultPct(), now, now)
	return err
}

// Get devolve o host pelo id.
func (s *Store) Get(ctx context.Context, id string) (*Host, error) {
	return scanHost(s.DB.Read.QueryRowContext(ctx, `SELECT `+hostCols+` FROM workspace_hosts WHERE id = ?`, id))
}

// List devolve todos os hosts, o local primeiro.
func (s *Store) List(ctx context.Context) ([]*Host, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT `+hostCols+` FROM workspace_hosts ORDER BY CASE kind WHEN 'local' THEN 0 ELSE 1 END, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Host
	for rows.Next() {
		h, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// HasRemote diz se há algum host remoto cadastrado (qualquer estado, menos perdido).
func (s *Store) HasRemote(ctx context.Context) (bool, error) {
	var n int
	err := s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM workspace_hosts WHERE kind = 'remote' AND state <> 'lost'`).Scan(&n)
	return n > 0, err
}

func checkPct(v int) error {
	if v < 50 || v > 99 {
		return ErrLimitRange
	}
	return nil
}

// Create cadastra um host remoto, que nasce desativado (só ativa depois de um teste de conexão bem-sucedido).
func (s *Store) Create(ctx context.Context, h *Host) error {
	if strings.TrimSpace(h.Name) == "" {
		return ErrBadState
	}
	if h.MemLimitPct == 0 {
		h.MemLimitPct = s.defaultPct()
	}
	if h.DiskLimitPct == 0 {
		h.DiskLimitPct = s.defaultPct()
	}
	if err := checkPct(h.MemLimitPct); err != nil {
		return err
	}
	if err := checkPct(h.DiskLimitPct); err != nil {
		return err
	}
	h.ID, h.Kind, h.State = db.NewID(), KindRemote, StateDisabled
	h.CreatedAt = s.now()
	h.UpdatedAt = h.CreatedAt
	_, err := s.DB.Write.ExecContext(ctx,
		`INSERT INTO workspace_hosts (id, kind, name, address, secret_enc, state, mem_limit_pct, disk_limit_pct, created_at, updated_at)
		 VALUES (?, 'remote', ?, ?, ?, 'disabled', ?, ?, ?, ?)`,
		h.ID, h.Name, h.Address, h.SecretEnc, h.MemLimitPct, h.DiskLimitPct, h.CreatedAt, h.UpdatedAt)
	if isUnique(err) {
		return ErrNameTaken
	}
	return err
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// Update altera nome, endereço e limites. O servidor local aceita só os limites.
func (s *Store) Update(ctx context.Context, id string, name, address *string, memPct, diskPct *int) error {
	h, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if h.State == StateLost {
		return ErrIsLost
	}
	if h.Kind == KindLocal && (name != nil || address != nil) {
		return ErrLocalFixed
	}
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return ErrBadState
		}
		h.Name = strings.TrimSpace(*name)
	}
	if address != nil {
		h.Address = *address
	}
	if memPct != nil {
		if err := checkPct(*memPct); err != nil {
			return err
		}
		h.MemLimitPct = *memPct
	}
	if diskPct != nil {
		if err := checkPct(*diskPct); err != nil {
			return err
		}
		h.DiskLimitPct = *diskPct
	}
	_, err = s.DB.Write.ExecContext(ctx, `UPDATE workspace_hosts SET name = ?, address = ?, mem_limit_pct = ?, disk_limit_pct = ?, updated_at = ? WHERE id = ?`,
		h.Name, h.Address, h.MemLimitPct, h.DiskLimitPct, s.now(), id)
	if isUnique(err) {
		return ErrNameTaken
	}
	return err
}

// SetSecret troca as credenciais cifradas do host remoto.
func (s *Store) SetSecret(ctx context.Context, id string, enc []byte) error {
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE workspace_hosts SET secret_enc = ?, updated_at = ? WHERE id = ? AND kind = 'remote'`, enc, s.now(), id)
	return affected(res, err)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetState muda o estado manualmente: disponível, desativado ou em esvaziamento. Perdido tem MarkLost; o servidor local
// aceita só disponível e desativado; um host perdido não volta.
func (s *Store) SetState(ctx context.Context, id, to string) error {
	if to != StateAvailable && to != StateDisabled && to != StateDraining {
		return ErrBadState
	}
	h, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if h.State == StateLost {
		return ErrIsLost
	}
	if h.Kind == KindLocal && to == StateDraining {
		return ErrLocalFixed
	}
	_, err = s.DB.Write.ExecContext(ctx, `UPDATE workspace_hosts SET state = ?, updated_at = ? WHERE id = ?`, to, s.now(), id)
	return err
}

// MarkLost declara o host perdido (irreversível): as colocações dele passam a "lost" e o registro é mantido.
func (s *Store) MarkLost(ctx context.Context, id, reason string) error {
	h, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if h.Kind == KindLocal {
		return ErrLocalFixed
	}
	if h.State == StateLost {
		return ErrIsLost
	}
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := s.now()
	if _, err := tx.ExecContext(ctx, `UPDATE workspace_hosts SET state = 'lost', lost_reason = ?, lost_at = ?, unreachable_since = NULL, updated_at = ? WHERE id = ?`, reason, now, now, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE host_placements SET state = 'lost', running = 0, pending_since = NULL, updated_at = ? WHERE host_id = ?`, now, id); err != nil {
		return err
	}
	return tx.Commit()
}

// Delete remove um host remoto sem ambientes; o servidor local não pode ser removido.
func (s *Store) Delete(ctx context.Context, id string) error {
	h, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if h.Kind == KindLocal {
		return ErrLocalFixed
	}
	var n int
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM host_placements WHERE host_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrHasPlacements
	}
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenants WHERE host_id = ? AND state != 'removed'`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrHasTenants
	}
	// uma movimentação de tenant ainda ativa (na fila, desligando ou copiando) aponta para o servidor: só sai depois
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM tenant_moves WHERE (from_host = ? OR to_host = ?) AND state IN ('queued', 'stopping', 'copying')`, id, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrHasTenants
	}
	tx, err := s.DB.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// o histórico de movimentações (com chave estrangeira para o servidor) e as amostras saem junto com ele
	for _, q := range []string{
		`DELETE FROM host_tenant_rules WHERE host_id = ?`,
		`DELETE FROM host_moves WHERE from_host = ? OR to_host = ?`,
		`DELETE FROM tenant_move_apps WHERE move_id IN (SELECT id FROM tenant_moves WHERE from_host = ? OR to_host = ?)`,
		`DELETE FROM tenant_moves WHERE from_host = ? OR to_host = ?`,
		`DELETE FROM host_samples WHERE host_id = ?`,
		`DELETE FROM workspace_hosts WHERE id = ?`,
	} {
		args := []any{id}
		if strings.Contains(q, "OR") {
			args = []any{id, id}
		}
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StatusInfo é o que o `status` de um host informa (do agente ou do Docker local).
type StatusInfo struct {
	AgentVersion  string
	APIVersion    int
	DockerVersion string
	DockerID      string
	Arch          string
	MemTotal      int64
	MemAvailable  int64
	DiskTotal     int64
	DiskFree      int64
	EnvMemUsed    int64
	CPUs          int
	CPUPercent    float64
	ImageRef      string
	ImageDigest   string
}

// RecordStatus guarda uma verificação bem-sucedida: zera a falha e o "indisponível" e atualiza as capacidades.
func (s *Store) RecordStatus(ctx context.Context, id string, st StatusInfo) error {
	now := s.now()
	_, err := s.DB.Write.ExecContext(ctx,
		`UPDATE workspace_hosts SET fail_count = 0, unreachable_since = NULL, last_error = '', agent_version = ?, api_version = ?, docker_version = ?,
		   docker_id = ?, arch = ?, mem_total = ?, mem_available = ?, disk_total = ?, disk_free = ?, env_mem_used = ?, cpus = ?, cpu_percent = ?, image_ref = ?, image_digest = ?,
		   checked_at = ?, updated_at = ? WHERE id = ?`,
		st.AgentVersion, st.APIVersion, st.DockerVersion, st.DockerID, st.Arch, st.MemTotal, st.MemAvailable, st.DiskTotal, st.DiskFree, st.EnvMemUsed,
		st.CPUs, st.CPUPercent, st.ImageRef, st.ImageDigest, now, now, id)
	return err
}

// RecordFailure registra uma verificação que falhou: soma a falha e, ao chegar em threshold, marca o host como
// indisponível (desde agora). Devolve se acabou de ficar indisponível. A mensagem não pode conter segredos.
func (s *Store) RecordFailure(ctx context.Context, id, reason string, threshold int) (becameUnreachable bool, err error) {
	h, err := s.Get(ctx, id)
	if err != nil {
		return false, err
	}
	now := s.now()
	fails := h.FailCount + 1
	since := h.UnreachableSince
	if since == "" && fails >= threshold {
		since = now
		becameUnreachable = true
	}
	_, err = s.DB.Write.ExecContext(ctx, `UPDATE workspace_hosts SET fail_count = ?, unreachable_since = NULLIF(?, ''), last_error = ?, checked_at = ?, updated_at = ? WHERE id = ?`,
		fails, since, truncate(reason, 300), now, now, id)
	return becameUnreachable, err
}

func truncate(v string, n int) string {
	if r := []rune(v); len(r) > n {
		return string(r[:n]) + "…"
	}
	return v
}

// SetAllowedOrigins guarda o AGENT_ALLOW_CIDR do host remoto (já validado e canônico; vazio remove a restrição).
func (s *Store) SetAllowedOrigins(ctx context.Context, id, origins string) error {
	res, err := s.DB.Write.ExecContext(ctx, `UPDATE workspace_hosts SET allowed_origins = ?, updated_at = ? WHERE id = ? AND kind = 'remote'`, origins, s.now(), id)
	return affected(res, err)
}
