package secrets

// Column é uma coluna do banco do tenant que guarda um segredo cifrado.
type Column struct {
	Table    string
	Column   string
	Keys     []string // colunas que identificam a linha
	Nullable bool
}

// Inventory lista todas as colunas cifradas do esquema do tenant. É a fonte única de verdade para a reselagem dos segredos
// (chave por tenant) e para a exportação, que zera estas colunas; um teste falha se uma migração acrescentar uma coluna
// cifrada que não esteja aqui (internal/tenantexport).
var Inventory = []Column{
	{Table: "connections", Column: "credentials_enc", Keys: []string{"id"}, Nullable: true},
	{Table: "ai_keys", Column: "api_key_enc", Keys: []string{"id"}},
	{Table: "app_keys", Column: "private_enc", Keys: []string{"app_id", "kind"}},
	{Table: "app_env_vars", Column: "value_sealed", Keys: []string{"id"}, Nullable: true},
	{Table: "user_git_tokens", Column: "access_enc", Keys: []string{"user_id"}},
	{Table: "user_git_tokens", Column: "refresh_enc", Keys: []string{"user_id"}, Nullable: true},
}
