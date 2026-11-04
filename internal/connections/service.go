// Package connections guarda as conexões externas (origem do repositório, destino de publicação e
// login) com credenciais só de escrita: elas são gravadas criptografadas e nunca devolvidas.
package connections

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/secrets"
)

const (
	KindRepo      = "repo"
	KindPublisher = "publisher"
	KindIdentity  = "identity"
	// KindAccess é o provedor que controla quem abre os apps publicados (Cloudflare Zero Trust).
	KindAccess = "access"
	// KindBackup é o destino externo das cópias de backup (Google Drive).
	KindBackup = "backup"
)

var (
	ErrNotFound = errors.New("conexão não encontrada")
	ErrInvalid  = errors.New("conexão inválida")
	ErrNameUsed = errors.New("já existe uma conexão com esse nome")
	ErrInUse    = errors.New("a conexão é usada por Receitas")
	// ErrLastIdentity impede apagar o último provedor de login: sem ele ninguém entraria na plataforma.
	ErrLastIdentity = errors.New("é preciso manter ao menos um provedor de login")
)

var providersByKind = map[string][]string{
	KindRepo:      {"gitea", "github"},
	KindPublisher: {"coolify"},
	KindIdentity:  {"oidc", "github"},
	KindAccess:    {"cloudflare"},
	KindBackup:    {"gdrive", "s3"},
}

// Connection é o que a API mostra; credenciais aparecem só como HasCredentials.
type Connection struct {
	ID             string          `json:"id"`
	OrgID          string          `json:"-"`
	Kind           string          `json:"kind"`
	Provider       string          `json:"provider"`
	Name           string          `json:"name"`
	Config         json.RawMessage `json:"config"`
	HasCredentials bool            `json:"credentialsSet"`
	LastTestedAt   string          `json:"lastTestedAt,omitempty"`
	LastTestOK     *bool           `json:"lastTestOk,omitempty"`
}

// Input cria ou altera uma conexão; Credentials vazio mantém as atuais na alteração.
type Input struct {
	Kind        string
	Provider    string
	Name        string
	Config      json.RawMessage
	Credentials string
}

// Tester verifica se a conexão funciona (implementado pelos adaptadores dos provedores).
type Tester interface {
	Test(ctx context.Context, c Connection, credentials string) error
}

// Service acessa a tabela connections.
type Service struct {
	db     *db.DB
	sealer secrets.Sealer
	tester Tester
}

// New cria o serviço; tester pode ser nil até os adaptadores serem registrados.
func New(d *db.DB, s secrets.Sealer, t Tester) *Service {
	return &Service{db: d, sealer: s, tester: t}
}

func validate(in *Input, creating bool) error {
	if strings.TrimSpace(in.Name) == "" {
		return fmt.Errorf("%w: nome vazio", ErrInvalid)
	}
	if creating {
		ok := false
		for _, p := range providersByKind[in.Kind] {
			ok = ok || p == in.Provider
		}
		if !ok {
			return fmt.Errorf("%w: provedor %q não existe para %q", ErrInvalid, in.Provider, in.Kind)
		}
	}
	if len(in.Config) > 0 && !json.Valid(in.Config) {
		return fmt.Errorf("%w: configuração não é JSON", ErrInvalid)
	}
	cfg, err := normalizeConfig(in.Kind, in.Provider, in.Config)
	if err != nil {
		return err
	}
	in.Config = cfg
	return nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// Create grava a conexão nova.
func (s *Service) Create(ctx context.Context, orgID string, in Input) (*Connection, error) {
	if err := validate(&in, true); err != nil {
		return nil, err
	}
	cfg := in.Config
	if len(cfg) == 0 {
		cfg = json.RawMessage(`{}`)
	}
	var enc []byte
	if in.Credentials != "" {
		var err error
		if enc, err = s.sealer.Seal(ctx, []byte(in.Credentials)); err != nil {
			return nil, err
		}
	}
	id := db.NewID()
	_, err := s.db.Write.ExecContext(ctx,
		`INSERT INTO connections (id, org_id, kind, provider, name, config, credentials_enc) VALUES (?,?,?,?,?,?,?)`,
		id, orgID, in.Kind, in.Provider, strings.TrimSpace(in.Name), string(cfg), enc)
	if isUnique(err) {
		return nil, ErrNameUsed
	}
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, orgID, id)
}

// Update altera nome e configuração; envia credenciais só se forem trocadas.
func (s *Service) Update(ctx context.Context, orgID, id string, in Input) (*Connection, error) {
	cur, err := s.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if in.Name == "" {
		in.Name = cur.Name
	}
	if len(in.Config) == 0 {
		in.Config = cur.Config
	}
	in.Kind, in.Provider = cur.Kind, cur.Provider
	if err := validate(&in, false); err != nil {
		return nil, err
	}
	if cur.Kind == KindIdentity && loginEnabled(cur.Config) && !loginEnabled(in.Config) {
		if err := s.requireOtherLogin(ctx, orgID, id); err != nil {
			return nil, err
		}
	}
	res, err := s.db.Write.ExecContext(ctx,
		`UPDATE connections SET name=?, config=?, last_tested_at=NULL, last_test_ok=NULL WHERE id=? AND org_id=?`,
		strings.TrimSpace(in.Name), string(in.Config), id, orgID)
	if isUnique(err) {
		return nil, ErrNameUsed
	}
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	if in.Credentials != "" {
		enc, err := s.sealer.Seal(ctx, []byte(in.Credentials))
		if err != nil {
			return nil, err
		}
		if _, err := s.db.Write.ExecContext(ctx, `UPDATE connections SET credentials_enc=? WHERE id=? AND org_id=?`, enc, id, orgID); err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, orgID, id)
}

// Delete remove a conexão se nenhuma Receita a usa.
func (s *Service) Delete(ctx context.Context, orgID, id string) error {
	cur, err := s.Get(ctx, orgID, id)
	if err != nil {
		return err
	}
	if cur.Kind == KindIdentity && loginEnabled(cur.Config) {
		if err := s.requireOtherLogin(ctx, orgID, id); err != nil {
			return err
		}
	}
	// só origem e destino de publicação são usados por Receitas (e as conexões de backup da central nem têm essa tabela)
	if cur.Kind == KindRepo || cur.Kind == KindPublisher {
		var n int
		if err := s.db.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM recipe_versions WHERE repo_connection_id=? OR publisher_connection_id=?`, id, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrInUse
		}
	}
	_, err = s.db.Write.ExecContext(ctx, `DELETE FROM connections WHERE id=? AND org_id=?`, id, orgID)
	return err
}

// loginEnabled diz se a configuração de um login está ligada (sem o campo, vale ligada).
func loginEnabled(cfg json.RawMessage) bool {
	var c struct {
		Enabled *bool `json:"enabled"`
	}
	_ = json.Unmarshal(cfg, &c)
	return c.Enabled == nil || *c.Enabled
}

// requireOtherLogin garante que, sem a conexão id, ainda existe outro provedor de login ligado.
func (s *Service) requireOtherLogin(ctx context.Context, orgID, id string) error {
	list, err := s.List(ctx, orgID, KindIdentity)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.ID != id && loginEnabled(c.Config) {
			return nil
		}
	}
	return ErrLastIdentity
}

const selectCols = `id, org_id, kind, provider, name, config, credentials_enc IS NOT NULL, COALESCE(last_tested_at,''), last_test_ok`

func scan(row interface{ Scan(...any) error }) (*Connection, error) {
	var c Connection
	var cfg string
	var ok sql.NullBool
	if err := row.Scan(&c.ID, &c.OrgID, &c.Kind, &c.Provider, &c.Name, &cfg, &c.HasCredentials, &c.LastTestedAt, &ok); err != nil {
		return nil, err
	}
	c.Config = json.RawMessage(cfg)
	if ok.Valid {
		c.LastTestOK = &ok.Bool
	}
	return &c, nil
}

// Get devolve uma conexão sem credenciais.
func (s *Service) Get(ctx context.Context, orgID, id string) (*Connection, error) {
	c, err := scan(s.db.Read.QueryRowContext(ctx, `SELECT `+selectCols+` FROM connections WHERE id=? AND org_id=?`, id, orgID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

// List devolve as conexões da organização, opcionalmente de um tipo.
func (s *Service) List(ctx context.Context, orgID, kind string) ([]Connection, error) {
	q, args := `SELECT `+selectCols+` FROM connections WHERE org_id=?`, []any{orgID}
	if kind != "" {
		q, args = q+` AND kind=?`, append(args, kind)
	}
	rows, err := s.db.Read.QueryContext(ctx, q+` ORDER BY name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// Credentials devolve as credenciais em claro, só para uso interno dos adaptadores.
func (s *Service) Credentials(ctx context.Context, orgID, id string) (string, error) {
	var enc []byte
	err := s.db.Read.QueryRowContext(ctx, `SELECT credentials_enc FROM connections WHERE id=? AND org_id=?`, id, orgID).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil || len(enc) == 0 {
		return "", err
	}
	plain, err := s.sealer.Open(ctx, enc)
	return string(plain), err
}

// SetCredentials troca só as credenciais (renovação de token), sem apagar o resultado do último teste.
func (s *Service) SetCredentials(ctx context.Context, orgID, id, credentials string) error {
	enc, err := s.sealer.Seal(ctx, []byte(credentials))
	if err != nil {
		return err
	}
	res, err := s.db.Write.ExecContext(ctx, `UPDATE connections SET credentials_enc=? WHERE id=? AND org_id=?`, enc, id, orgID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Test chama o adaptador e registra o resultado.
func (s *Service) Test(ctx context.Context, orgID, id string) (*Connection, error) {
	c, err := s.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if s.tester == nil {
		return nil, errors.New("nenhum adaptador registrado para testar conexões")
	}
	creds, err := s.Credentials(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	testErr := s.tester.Test(ctx, *c, creds)
	if _, err := s.db.Write.ExecContext(ctx, `UPDATE connections SET last_tested_at=?, last_test_ok=? WHERE id=?`, db.Now(), testErr == nil, id); err != nil {
		return nil, err
	}
	if testErr != nil {
		return nil, testErr
	}
	return s.Get(ctx, orgID, id)
}

// KindOf devolve o tipo (repo, publisher, identity) de uma conexão da organização.
func (s *Service) KindOf(ctx context.Context, orgID, id string) (string, error) {
	c, err := s.Get(ctx, orgID, id)
	if err != nil {
		return "", err
	}
	return c.Kind, nil
}

// FirstID devolve o id da conexão mais antiga por nome de um tipo, ou "" se não houver.
func (s *Service) FirstID(ctx context.Context, orgID, kind string) (string, error) {
	var id string
	err := s.db.Read.QueryRowContext(ctx, `SELECT id FROM connections WHERE org_id=? AND kind=? ORDER BY name LIMIT 1`, orgID, kind).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}
