# Contrato: Adaptadores (alterações da 002)

Estende `specs/001-workspace-governance-platform/contracts/provider-adapters.md`. As regras da 001 continuam valendo: toda
operação é idempotente, devolve erros com `code` estável (`provider.unreachable`, `provider.credentials_invalid`,
`provider.conflict`, `provider.not_found`) e nunca registra segredos. Nada do que o usuário vê cita o Coolify (FR-002).

## Publisher (ampliado)

```go
type PublisherCapabilities struct {
    Envs          bool // gerencia variáveis de ambiente
    Restart       bool // reinicia o app aplicando as variáveis novas
    AppLogs       bool // logs de execução
    PinnedCommit  bool // publica um commit fixo (voltar versão)
    DeploymentLog bool // log completo de cada publicação
}

type EnvVar struct {
    Name     string
    Value    string // enviado ao destino; nunca devolvido ao usuário se secreto
    IsSecret bool
}

type Deployment struct {
    Ref        string    // identificador no destino
    State      string    // queued, running, success, failed, cancelled
    Stage      string    // queued, fetching, building, starting, verifying, live, failed (ou "" se desconhecida)
    Commit     string    // SHA publicado, quando o destino informa
    StartedAt  time.Time
    FinishedAt time.Time
}

type Publisher interface {
    // já existentes
    Test(ctx) error
    EnsureProject(ctx, area AreaRef) (RemoteProject, error)
    EnsureApp(ctx, spec PublishSpec) (RemoteApp, error)
    SetDomain(ctx, app RemoteApp, host string) error
    DeployHookURL(ctx, app RemoteApp) (string, HeaderAuth, error)
    Deploy(ctx, app RemoteApp) error
    LatestDeployment(ctx, app RemoteApp) (DeployStatus, error)
    DeleteApp(ctx, app RemoteApp) error

    // novos
    Capabilities() PublisherCapabilities
    ListEnv(ctx, app RemoteApp) ([]EnvVar, error)                       // valores atuais, para a deriva
    SyncEnv(ctx, app RemoteApp, set []EnvVar, remove []string) error    // idempotente: cria, atualiza e remove
    Restart(ctx, app RemoteApp) error
    ListDeployments(ctx, app RemoteApp, limit int) ([]Deployment, error)
    DeploymentLog(ctx, app RemoteApp, ref string, offset int) (text string, next int, done bool, err error)
    AppLog(ctx, app RemoteApp, lines int) (string, error)
    PinCommit(ctx, app RemoteApp, sha string) error                     // sha vazio = voltar ao ramo
}
```

- **Capacidades**: o portal esconde o que o destino não faz, como já ocorre com `RepoCapabilities`. Um destino sem `PinnedCommit`
  não mostra "Voltar versão"; sem `AppLogs`, a aba "Logs do app" mostra "indisponível neste destino".
- **`SyncEnv`**: aplica só o delta pedido; envia como variável de execução e de construção (as duas, para o app não precisar
  distinguir). Reexecutar com o mesmo conteúdo não muda nada.
- **`DeploymentLog`**: `offset` e `next` são em bytes do texto já normalizado (o adaptador junta as linhas `output` não ocultas
  do log JSON do Coolify); `done` é verdadeiro quando a publicação terminou e não há mais saída.
- **Mapa de estado do Coolify** (já usado no adaptador): `finished|success → success`; `failed|error|cancelled-by-user → failed`
  (`cancelled` quando substituída por outra); `in_progress|running → running`; demais → `queued`. Etapas por marcadores do log, com
  *fallback* `building` (V6 da pesquisa).
- **`PinCommit`**: no Coolify, grava `git_commit_sha` do app; vazio restaura `HEAD`. Depois o Craftero pede `Deploy`.
- **Testes de contrato** (`tests/contract/coolify_test.go`): para cada método novo, servidor HTTP falso com cria/atualiza,
  repete sem duplicar, erro 5xx uma vez e retoma, credencial inválida e destino fora do ar.

## RepoProvider (um método novo)

```go
// ReadFile lê um arquivo do ramo ou commit (ref); ErrNotFound-like (`provider.not_found`) se não existir.
ReadFile(ctx, repo RemoteRepo, ref, path string) ([]byte, error)
```

- **GitHub**: API de conteúdos com a credencial da organização (GitHub App ou token); **Gitea**: API de conteúdos com a conta
  técnica. Limite de 1 MB; usado para `compose.yaml`.
- Usado para detectar variáveis declaradas (D8) no push e ao abrir a seção.

## Ordem das etapas do provisionamento (alteração)

A etapa `publicacao` passa a gravar o app como `visibility=protected` e, ao fim de `primeira_publicacao`, lê o
`compose.yaml` para criar as linhas `declared` de `app_env_vars` (e gerar o alerta `env_missing` se houver obrigatórias sem
valor). O app é criado no Coolify com domínio igual ao existente; o gateway não muda a etapa.

## Webhook de push (alteração em `hooks_handlers.go`)

1. Valida a assinatura (já existe) e o evento `push`.
2. Descarta entrega duplicada (`X-GitHub-Delivery` ou `X-Gitea-Delivery` já visto).
3. Lê o payload: `ref`, `pusher`, `commits[]` (autor, mensagem, SHA), `head_commit`/`after`, `forced`.
4. Grava `repo_pushes`, resolve `pusher_user_id` pelo e-mail e a origem (D11) e escreve `repo.push` na auditoria.
5. Se o ramo é o publicado e o app **não** está com commit fixado: dispara a publicação (GitHub: o Craftero chama `Deploy`;
   Gitea: o gatilho do Coolify já dispara) e cria a linha em `publications`; o `Tracker` assume o acompanhamento.
6. Em qualquer caso mantém a fila da varredura de segredos (`OnPush`).
