// Package aikeys guarda o cadastro de chaves de IA da organização: cada chave junta o endereço do modelo
// (compatível com a API da OpenAI), o modelo e o segredo, que é gravado criptografado e nunca devolvido.
// Os apps apontam para uma chave; alterar o cadastro vale para todos os apps que a usam.
package aikeys

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/averitor/averitor/internal/db"
	"github.com/averitor/averitor/internal/secrets"
)

var (
	ErrNotFound    = errors.New("chave de IA não encontrada")
	ErrInvalid     = errors.New("chave de IA inválida")
	ErrNameUsed    = errors.New("já existe uma chave de IA com esse nome")
	ErrInUse       = errors.New("a chave de IA é usada por apps")
	ErrKeyRejected = errors.New("a chave de IA foi recusada pelo endpoint")
	ErrUnreachable = errors.New("o endpoint de IA não respondeu")
)

// AI descreve o modelo de uma chave (endpoint compatível com a API da OpenAI).
type AI struct {
	BaseURL        string `json:"baseUrl"`
	Model          string `json:"model"`
	ContextWindow  int    `json:"contextWindow"`
	SupportsImages bool   `json:"supportsImages"`
	// Preços em dólares por 1 milhão de tokens; os de cache só valem com SupportsPromptCache.
	InputPrice          float64 `json:"inputPrice"`
	OutputPrice         float64 `json:"outputPrice"`
	CacheReadsPrice     float64 `json:"cacheReadsPrice"`
	CacheWritesPrice    float64 `json:"cacheWritesPrice"`
	SupportsPromptCache bool    `json:"supportsPromptCache"`
}

// Key é o que a API mostra; o segredo nunca aparece.
type Key struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	AI
	Apps      int      `json:"apps"`    // quantos apps usam a chave
	AreaIDs   []string `json:"areaIds"` // áreas que podem usar a chave; sem áreas, só o admin usa
	CreatedAt string   `json:"createdAt"`
}

// Input cria ou altera uma chave; APIKey vazio mantém o segredo atual na alteração.
// AreaIDs nulo mantém as áreas atuais; lista vazia tira a chave de todas as áreas.
type Input struct {
	Name string `json:"name"`
	AI
	APIKey  string   `json:"apiKey"`
	AreaIDs []string `json:"areaIds"`
}

// Validator verifica a chave com uma chamada de teste.
type Validator interface {
	Validate(ctx context.Context, ai AI, key string) error
}

// Service acessa a tabela ai_keys.
type Service struct {
	db     *db.DB
	sealer secrets.Sealer
	val    Validator
}

// New cria o serviço; val nil usa a validação HTTP padrão.
func New(d *db.DB, s secrets.Sealer, val Validator) *Service {
	if val == nil {
		val = HTTPValidator{Client: &http.Client{Timeout: 15 * time.Second}}
	}
	return &Service{db: d, sealer: s, val: val}
}

const defaultContextWindow = 128000

func normalize(in *Input) error {
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.Model = strings.TrimSpace(in.Model)
	if in.Name == "" {
		return fmt.Errorf("%w: nome vazio", ErrInvalid)
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: endereço da IA", ErrInvalid)
	}
	if in.ContextWindow < 0 {
		return fmt.Errorf("%w: janela de contexto", ErrInvalid)
	}
	if in.ContextWindow == 0 {
		in.ContextWindow = defaultContextWindow
	}
	for _, p := range []float64{in.InputPrice, in.OutputPrice, in.CacheReadsPrice, in.CacheWritesPrice} {
		if p < 0 || math.IsNaN(p) || math.IsInf(p, 0) {
			return fmt.Errorf("%w: preço", ErrInvalid)
		}
	}
	return nil
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

const selectCols = `k.id, k.name, k.base_url, k.model, k.context_window, k.supports_images, k.created_at,
	k.input_price, k.output_price, k.cache_reads_price, k.cache_writes_price, k.supports_prompt_cache,
	(SELECT COUNT(1) FROM apps a WHERE a.ai_key_id = k.id)`

func scan(row interface{ Scan(...any) error }) (*Key, error) {
	var k Key
	var images, cache int
	if err := row.Scan(&k.ID, &k.Name, &k.BaseURL, &k.Model, &k.ContextWindow, &images, &k.CreatedAt,
		&k.InputPrice, &k.OutputPrice, &k.CacheReadsPrice, &k.CacheWritesPrice, &cache, &k.Apps); err != nil {
		return nil, err
	}
	k.SupportsImages = images != 0
	k.SupportsPromptCache = cache != 0
	return &k, nil
}

// List devolve as chaves da organização por nome.
func (s *Service) List(ctx context.Context, orgID string) ([]Key, error) {
	rows, err := s.db.Read.QueryContext(ctx, `SELECT `+selectCols+` FROM ai_keys k WHERE k.org_id = ? ORDER BY k.name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Key{}
	for rows.Next() {
		k, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.attachAreas(ctx, orgID, out)
}

// attachAreas preenche AreaIDs de cada chave (sempre uma lista, nunca nula).
func (s *Service) attachAreas(ctx context.Context, orgID string, keys []Key) error {
	rows, err := s.db.Read.QueryContext(ctx, `SELECT ka.ai_key_id, ka.area_id FROM ai_key_areas ka
		JOIN ai_keys k ON k.id = ka.ai_key_id WHERE k.org_id = ? ORDER BY ka.area_id`, orgID)
	if err != nil {
		return err
	}
	defer rows.Close()
	by := map[string][]string{}
	for rows.Next() {
		var keyID, areaID string
		if err := rows.Scan(&keyID, &areaID); err != nil {
			return err
		}
		by[keyID] = append(by[keyID], areaID)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range keys {
		if keys[i].AreaIDs = by[keys[i].ID]; keys[i].AreaIDs == nil {
			keys[i].AreaIDs = []string{}
		}
	}
	return nil
}

// ListForAreas devolve só as chaves ligadas a pelo menos uma das áreas indicadas; AreaIDs mostra só as áreas em comum.
func (s *Service) ListForAreas(ctx context.Context, orgID string, areaIDs []string) ([]Key, error) {
	all, err := s.List(ctx, orgID)
	if err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(areaIDs))
	for _, id := range areaIDs {
		allowed[id] = true
	}
	out := []Key{}
	for _, k := range all {
		common := []string{}
		for _, id := range k.AreaIDs {
			if allowed[id] {
				common = append(common, id)
			}
		}
		if len(common) > 0 {
			k.AreaIDs = common
			out = append(out, k)
		}
	}
	return out, nil
}

// UsableInArea diz se a chave está ligada à área (usada ao criar ou trocar a chave de um app por um admin de área).
func (s *Service) UsableInArea(ctx context.Context, keyID, areaID string) (bool, error) {
	var n int
	err := s.db.Read.QueryRowContext(ctx, `SELECT COUNT(1) FROM ai_key_areas WHERE ai_key_id = ? AND area_id = ?`, keyID, areaID).Scan(&n)
	return n > 0, err
}

// SetAreas troca as áreas da chave; todas precisam ser da organização.
func (s *Service) SetAreas(ctx context.Context, orgID, keyID string, areaIDs []string) error {
	tx, err := s.db.Write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM ai_key_areas WHERE ai_key_id = ?`, keyID); err != nil {
		return err
	}
	for _, areaID := range areaIDs {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM areas WHERE org_id = ? AND id = ?`, orgID, areaID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: área", ErrInvalid)
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO ai_key_areas (ai_key_id, area_id) VALUES (?, ?)`, keyID, areaID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Get devolve uma chave sem o segredo.
func (s *Service) Get(ctx context.Context, orgID, id string) (*Key, error) {
	k, err := scan(s.db.Read.QueryRowContext(ctx, `SELECT `+selectCols+` FROM ai_keys k WHERE k.org_id = ? AND k.id = ?`, orgID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	list := []Key{*k}
	if err := s.attachAreas(ctx, orgID, list); err != nil {
		return nil, err
	}
	return &list[0], nil
}

func (s *Service) secret(ctx context.Context, orgID, id string) (string, error) {
	var enc []byte
	err := s.db.Read.QueryRowContext(ctx, `SELECT api_key_enc FROM ai_keys WHERE org_id = ? AND id = ?`, orgID, id).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	plain, err := s.sealer.Open(ctx, enc)
	return string(plain), err
}

// Resolve devolve o modelo e o segredo em claro, só para uso interno (montagem do ambiente e verificação).
func (s *Service) Resolve(ctx context.Context, orgID, id string) (AI, string, error) {
	k, err := s.Get(ctx, orgID, id)
	if err != nil {
		return AI{}, "", err
	}
	secret, err := s.secret(ctx, orgID, id)
	return k.AI, secret, err
}

// Create valida a chave com o endpoint e a grava.
func (s *Service) Create(ctx context.Context, orgID string, in Input) (*Key, error) {
	if err := normalize(&in); err != nil {
		return nil, err
	}
	if in.APIKey == "" {
		return nil, fmt.Errorf("%w: chave de acesso vazia", ErrInvalid)
	}
	if err := s.val.Validate(ctx, in.AI, in.APIKey); err != nil {
		return nil, err
	}
	enc, err := s.sealer.Seal(ctx, []byte(in.APIKey))
	if err != nil {
		return nil, err
	}
	id := db.NewID()
	_, err = s.db.Write.ExecContext(ctx,
		`INSERT INTO ai_keys (id, org_id, name, base_url, model, context_window, supports_images, api_key_enc, created_at,
		   input_price, output_price, cache_reads_price, cache_writes_price, supports_prompt_cache)
		 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, orgID, in.Name, in.BaseURL, in.Model, in.ContextWindow, boolInt(in.SupportsImages), enc, db.Now(),
		in.InputPrice, in.OutputPrice, in.CacheReadsPrice, in.CacheWritesPrice, boolInt(in.SupportsPromptCache))
	if isUnique(err) {
		return nil, ErrNameUsed
	}
	if err != nil {
		return nil, err
	}
	if in.AreaIDs != nil {
		if err := s.SetAreas(ctx, orgID, id, in.AreaIDs); err != nil {
			_, _ = s.db.Write.ExecContext(ctx, `DELETE FROM ai_keys WHERE org_id=? AND id=?`, orgID, id)
			return nil, err
		}
	}
	return s.Get(ctx, orgID, id)
}

// Update altera a chave; ao trocar o endereço, o modelo ou o segredo, valida de novo com o endpoint.
func (s *Service) Update(ctx context.Context, orgID, id string, in Input) (*Key, error) {
	cur, err := s.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if err := normalize(&in); err != nil {
		return nil, err
	}
	secret := in.APIKey
	changed := secret != "" || in.BaseURL != cur.BaseURL || in.Model != cur.Model
	if secret == "" {
		if secret, err = s.secret(ctx, orgID, id); err != nil {
			return nil, err
		}
	}
	if changed {
		if err := s.val.Validate(ctx, in.AI, secret); err != nil {
			return nil, err
		}
	}
	_, err = s.db.Write.ExecContext(ctx,
		`UPDATE ai_keys SET name=?, base_url=?, model=?, context_window=?, supports_images=?,
		   input_price=?, output_price=?, cache_reads_price=?, cache_writes_price=?, supports_prompt_cache=? WHERE org_id=? AND id=?`,
		in.Name, in.BaseURL, in.Model, in.ContextWindow, boolInt(in.SupportsImages),
		in.InputPrice, in.OutputPrice, in.CacheReadsPrice, in.CacheWritesPrice, boolInt(in.SupportsPromptCache), orgID, id)
	if isUnique(err) {
		return nil, ErrNameUsed
	}
	if err != nil {
		return nil, err
	}
	if in.APIKey != "" {
		enc, err := s.sealer.Seal(ctx, []byte(in.APIKey))
		if err != nil {
			return nil, err
		}
		if _, err := s.db.Write.ExecContext(ctx, `UPDATE ai_keys SET api_key_enc=? WHERE org_id=? AND id=?`, enc, orgID, id); err != nil {
			return nil, err
		}
	}
	if in.AreaIDs != nil {
		if err := s.SetAreas(ctx, orgID, id, in.AreaIDs); err != nil {
			return nil, err
		}
	}
	return s.Get(ctx, orgID, id)
}

// Delete remove a chave se nenhum app a usa.
func (s *Service) Delete(ctx context.Context, orgID, id string) error {
	k, err := s.Get(ctx, orgID, id)
	if err != nil {
		return err
	}
	if k.Apps > 0 {
		return ErrInUse
	}
	_, err = s.db.Write.ExecContext(ctx, `DELETE FROM ai_keys WHERE org_id=? AND id=?`, orgID, id)
	return err
}

// Probe é uma chave com o segredo em claro, para a verificação periódica.
type Probe struct {
	OrgID  string
	Key    Key
	Secret string
}

// InUse devolve as chaves usadas por ao menos um app, de todas as organizações, com o segredo em claro.
func (s *Service) InUse(ctx context.Context) ([]Probe, error) {
	rows, err := s.db.Read.QueryContext(ctx, `SELECT k.org_id, `+selectCols+`, k.api_key_enc FROM ai_keys k
		WHERE EXISTS (SELECT 1 FROM apps a WHERE a.ai_key_id = k.id)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Probe
	for rows.Next() {
		var p Probe
		var images, cache int
		var enc []byte
		k := &p.Key
		if err := rows.Scan(&p.OrgID, &k.ID, &k.Name, &k.BaseURL, &k.Model, &k.ContextWindow, &images, &k.CreatedAt,
			&k.InputPrice, &k.OutputPrice, &k.CacheReadsPrice, &k.CacheWritesPrice, &cache, &k.Apps, &enc); err != nil {
			return nil, err
		}
		k.SupportsImages = images != 0
		k.SupportsPromptCache = cache != 0
		plain, err := s.sealer.Open(ctx, enc)
		if err != nil {
			return nil, err
		}
		p.Secret = string(plain)
		out = append(out, p)
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// HTTPValidator testa a chave em um endpoint compatível com a API da OpenAI: primeiro GET /models
// e, se o endpoint não o oferecer, uma conclusão mínima.
type HTTPValidator struct {
	Client *http.Client
	// AssumeAzure trata qualquer endereço como Azure (usado nos testes, que rodam em 127.0.0.1).
	AssumeAzure bool
}

var azureSuffixes = []string{".openai.azure.com", ".cognitiveservices.azure.com", ".services.ai.azure.com"}

// Tipos de endereço de chave de IA, usados para saber se um agente de código aceita a chave de um app.
const (
	KindOpenAI  = "openai"  // endpoint compatível com a API da OpenAI
	KindAzure   = "azure"   // recurso Azure OpenAI
	KindFoundry = "foundry" // Azure AI Foundry
)

const foundrySuffix = ".services.ai.azure.com"

// Kind classifica o endereço: foundry para o sufixo .services.ai.azure.com, azure para .openai.azure.com e
// .cognitiveservices.azure.com, e openai nos demais.
func Kind(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil {
		return KindOpenAI
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasSuffix(host, foundrySuffix) {
		return KindFoundry
	}
	for _, s := range azureSuffixes {
		if strings.HasSuffix(host, s) {
			return KindAzure
		}
	}
	return KindOpenAI
}

// IsOpenAI diz se o endereço é o da própria OpenAI (api.openai.com).
func IsOpenAI(baseURL string) bool {
	u, err := url.Parse(baseURL)
	return err == nil && strings.EqualFold(u.Hostname(), "api.openai.com")
}

// IsAzure diz se o endereço é de um recurso Azure OpenAI ou Azure AI Foundry.
func IsAzure(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, s := range azureSuffixes {
		if strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}

// AzureV1URL devolve o endereço da API v1 do Azure a partir do endereço do recurso. O cadastro guarda só o endereço do
// recurso (o Zoo Code acrescenta o caminho sozinho); quem já informou com /openai ou /openai/v1 também funciona.
func AzureV1URL(baseURL string) string {
	b := strings.TrimRight(baseURL, "/")
	b = strings.TrimSuffix(b, "/openai/v1")
	b = strings.TrimSuffix(b, "/openai")
	return b + "/openai/v1"
}

func (v HTTPValidator) Validate(ctx context.Context, ai AI, key string) error {
	base, azure := ai.BaseURL, IsAzure(ai.BaseURL) || v.AssumeAzure
	if azure {
		base = AzureV1URL(ai.BaseURL)
	}
	status, err := v.do(ctx, http.MethodGet, base+"/models", key, "", azure)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if status == http.StatusNotFound || status == http.StatusMethodNotAllowed {
		limit := "max_tokens"
		if azure {
			limit = "max_completion_tokens" // os modelos novos do Azure recusam max_tokens
		}
		body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"ping"}],%q:16}`, ai.Model, limit)
		if status, err = v.do(ctx, http.MethodPost, base+"/chat/completions", key, body, azure); err != nil {
			return fmt.Errorf("%w: %v", ErrUnreachable, err)
		}
	}
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return ErrKeyRejected
	case status >= 200 && status < 300:
		return nil
	default:
		return fmt.Errorf("%w: status %d", ErrUnreachable, status)
	}
}

func (v HTTPValidator) do(ctx context.Context, method, target, key, body string, azure bool) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	if azure {
		req.Header.Set("api-key", key) // o Azure autentica a chave por este cabeçalho
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	c := v.Client
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	return resp.StatusCode, nil
}
