# Contrato: interfaces internas e do gateway

Mudanças nas fronteiras entre pacotes. Quem implementa um adaptador (Publisher, Resolver, Sealer) ou usa o banco precisa
conhecer isto. As decisões estão em [research.md](../research.md).

## 1. Banco roteado por tenant (`internal/db`)

```go
// Conn é o que os repositórios usam hoje de *sql.DB; sem tenant no ctx, falha com ErrNoTenant.
type Conn interface {
    ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
    QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
    QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
    BeginTx(ctx context.Context, o *sql.TxOptions) (*sql.Tx, error)
    Conn(ctx context.Context) (*sql.Conn, error)
}

type DB struct { Read, Write Conn } // antes: *sql.DB
```

- `db.Open(ctx, path)` continua abrindo **um** arquivo (usado por `platformdb`, pelos testes e pela migração).
- `db.NewPool(root string, opts PoolOptions) *Pool` abre `tenants/<id>/tenant.db` sob demanda (LRU, `TENANT_DB_OPEN`,
  fechamento ocioso) e devolve um `*DB` cujos `Read`/`Write` são `routedConn`.
- `Pool.With(ctx, tenantID, fn)` roda `fn` com um banco fixo (tarefas e a central, que abrem um tenant por vez).
- `Pool.MigrateAll(ctx, parallel int) []TenantResult` migra todos os tenants e devolve a falha de cada um.
- Código que passava `l.DB.Write` como `*sql.DB` (por exemplo `workspaces/lock.go`) recebe a interface `db.Conn`.
- `db.Open` e `dbtest.New(t)` continuam devolvendo um `*DB` de arquivo único, cujas conexões são `*sql.DB` comuns (que já
  satisfazem `Conn`); por isso os testes existentes não mudam e não precisam de tenant no contexto.

Invariantes testadas em `internal/db/pool_test.go`: duas goroutines com tenants diferentes nunca compartilham conexão;
uma consulta sem tenant falha; o fechamento do LRU não interrompe transações em andamento; o teto de abertos é respeitado.

## 2. Segredos (`internal/secrets`)

```go
type Sealer interface {
    Seal(ctx context.Context, plain []byte) ([]byte, error)
    Open(ctx context.Context, sealed []byte) ([]byte, error)
}
// secrets.New(master []byte) continua existindo e devolve o Keyring.
type Keyring struct{ /* chave mestra */ }
func (k *Keyring) ForTenant(id string, legacy bool) *secrets.Box   // HKDF; legacy tenta também a chave mestra pura
func (k *Keyring) Platform() *secrets.Box
func (k *Keyring) Sealer() Sealer // escolhe pelo tenant do ctx; sem tenant, usa a plataforma só se o ctx marcar escopo de plataforma
```

`Open` de um valor que não autentica em nenhuma chave devolve `secrets.ErrForeignKey` (valor de outra instalação), que a
importação e a restauração traduzem em "recadastrar".

## 3. Resolução do tenant (`internal/orgctx`, `internal/platform`)

```go
type Resolver interface { Resolve(r *http.Request) (string, error) } // já existe
// platform.HostResolver: host → tenant; erros tipados:
var ErrUnknownHost, ErrTenantSuspended, ErrTenantRemoved error
type HostClass int // ClassCentral, ClassTenant, ClassUnknown
func (h *HostIndex) Classify(host string) (HostClass, Tenant)
```

O despachante (`api/router.go`) monta rotas por classe de host; `ErrTenantSuspended` não é erro de rota: o portal carrega a
SPA de "Ambiente suspenso" e a API do tenant responde `403 tenant.suspended`, exceto `GET /api/v1/me`.

## 4. Fila (`internal/jobs`)

```go
func (q *Queue) SubmitFor(tenantID, class, key string, fn func(context.Context) error) bool
func (q *Queue) Submit(class, key string, fn ...) bool            // mantém: tenantID ""
func (q *Queue) CancelQueued(tenantID, class, key string) bool    // só pedidos esperando
func (q *Queue) CancelTenant(tenantID string) int                  // suspensão
func (q *Queue) Snapshot() Snapshot                                 // classes + trabalhos com tenant e posição
```

Rodízio: por classe, uma lista por tenant e um ponteiro de rodada; ao liberar vaga, serve o próximo tenant da roda com
trabalho. Os testes de `queue_test.go` existentes continuam passando (com `tenantID ""` há uma lista só).

## 5. Admissão (`internal/tenantlimits`)

```go
type Guard struct{ /* planos, ajustes, reservas, última amostra do servidor */ }
func (g *Guard) AdmitCreate(ctx context.Context) error             // *LimitError{Limit:"created", Current, Max}
func (g *Guard) AdmitStart(ctx context.Context, app *apps.App, res recipes.Resources) (release func(), err error)
func (g *Guard) AdmitServer(ctx context.Context) error             // *CapacityError{Resource, Percent}
func (g *Guard) Effective(ctx context.Context, tenantID string) Limits
func (g *Guard) Usage(ctx context.Context, tenantID string) Usage  // para /api/v1/usage e os alertas de 80%
```

`workspaces.Service.Start` e `apps.Service.Create` chamam o `Guard` antes de enfileirar; `release` é chamado quando o
ambiente chega a `running` ou falha. `Watchdog.Run(ctx)` (tarefa global, 10 s) aplica o limite rígido de 98%.

## 6. Publicação (`internal/providers`)

```go
type PublisherCapabilities struct { …existentes…; Stop bool } // nova capacidade
type Publisher interface { …existentes…
    Stop(ctx context.Context, app RemoteApp) error   // idempotente; capacidade Stop
    Start(ctx context.Context, app RemoteApp) error  // idempotente; capacidade Stop
}
```

Destino sem `Stop`: o adaptador devolve `Capabilities().Stop == false` e a suspensão usa só o bloqueio do gateway. O
Coolify implementa `Stop`/`Start`; teste de contrato em `tests/contract/coolify_mgmt_test.go` (servidor falso com parar e
iniciar; repetição sem efeito; indisponibilidade → `provider.unreachable`).

## 6a. Chaves de IA (`internal/aikeys`)

`aikeys.Service.Resolve(ctx, orgID, id)` continua devolvendo a chave real **somente** para o proxy e para a verificação do
admin; `workspaces` passa a chamar `aikeys.Service.IssueCredential(ctx, orgID, app, workspaceID)`, que devolve
`(baseURL, credential)` e **nunca** o segredo. `Resolve` com `origin='platform'` busca o segredo em `ai_platform_keys`.

## 7. Snapshot do gateway (`internal/gateway`)

O `Snapshot` ganha a lista de hosts de portal e o estado de cada tenant, e as rotas de app passam a carregar o tenant:

```go
type Snapshot struct {
    Version, GeneratedAt, SessionHours, RevocationMinutes …existentes…
    Routes  map[string]Route        // host de app → rota (agora com TenantID e Suspended)
    Portals map[string]PortalRoute  // host de portal (central e tenants) → { Kind, TenantID, State, Upstream }
}
type Route struct { …existentes…; TenantID string; Suspended bool }
```

- `Suspended` mostra "aplicativo indisponível" até para rotas `public` (FR-007a).
- Host fora de `Portals` e de `Routes`: o gateway responde a página neutra sem tocar o plano de controle (FR-011).
- A versão do snapshot sobe a cada mudança de qualquer tenant; o endpoint `GET /internal/gateway/snapshot` agrega os
  tenants (`appaccess.Service.SnapshotAll`) e mantém o `ETag`.
- Compatibilidade: um gateway antigo ignora `Portals` e `Suspended`; um snapshot sem `Portals` (standalone) é aceito.

## 8. Exportação e importação (`internal/tenantexport`)

```go
func Export(ctx context.Context, pool *db.Pool, tenantID string, w io.Writer) (Manifest, error)
func Import(ctx context.Context, r io.Reader, dst *db.Pool, plat *platformdb.DB) (Report, error) // só instalação vazia
type Report struct { Tenant string; ResecretNeeded []SecretRef; Warnings []string }
```

`Manifest{Format, SchemaVersion, Tenant, Secrets []SecretRef, SHA256}`. `secrets.go` guarda o inventário de colunas
cifradas; `TestInventoryCoversEncryptedColumns` lê `sqlite_master` do esquema migrado e falha se houver coluna `*_enc` fora
dele.

```go
// Importa uma instalação standalone existente como novo tenant (R16); a origem é aberta só para leitura.
type InstallationOptions struct {
    SourceDir          string // pasta de dados da origem (volume montado :ro)
    SourceMasterKey    []byte // opcional; sem ela, os segredos vão para a lista de recadastro
    Slug               string
    CopyWorkspaces     bool   // padrão verdadeiro
    DryRun             bool   // valida tudo e relata, sem gravar
}
func ImportInstallation(ctx context.Context, opt InstallationOptions, dst *db.Pool, plat *platformdb.DB, kr *secrets.Keyring) (InstallReport, error)
type InstallReport struct {
    TenantID      string
    Counts        map[string][2]int // tabela → {origem, destino}
    ResecretNeeded []SecretRef      // vazio quando a chave da origem abriu tudo
    WorkspacesCopied []AppCopy      // app, arquivos, bytes, conferido
    WebhooksPending  []AppRef       // apps cujo webhook/gancho não foi recriado
    Warnings      []string          // inclui o login a atualizar
}
```

Pré-condições (todas conferidas antes de gravar; falha = nada alterado): `averitor.db` ou `platform.db`+`tenants/<id>/` na
pasta; esquema da origem ≤ esquema do destino; slug livre e fora das reservas; nenhum id de app da origem no destino;
nenhum ambiente da origem ligado; origem aberta com `mode=ro`. O `DryRun` roda só as pré-condições e as contagens.

## 9. Agendador (`internal/scheduler`)

```go
func (s *Scheduler) RegisterPerTenant(name string, every, timeout time.Duration, tenants TenantLister, fn func(ctx context.Context) error)
```

Executa `fn` por tenant `active` com `orgctx.With`, pool de 2, timeout, recuperação de pânico e registro em `job_runs`. As
tarefas globais continuam com `Register`.
