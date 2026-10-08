# Contrato: Adaptadores de Provedores

Interfaces Go internas (`internal/providers`). Toda operação é **idempotente** (`Ensure*` = criar se não existir, senão
reutilizar e sincronizar), recebe `context.Context`, devolve erros com `code` estável (`provider.unreachable`,
`provider.credentials_invalid`, `provider.conflict`, `provider.not_found`) e nunca registra segredos em log.
Valores de ambiente (URLs, organização, sufixos) vêm da Conexão; nada é fixo no código (Princípio III).

## RepoProvider (Gitea e GitHub na v1)

```go
type RepoProvider interface {
    Capabilities() RepoCapabilities            // MirrorsAreas bool (Gitea true, GitHub false)
    Test(ctx) error                            // valida credenciais e alcance

    // Área -> organização/equipe (só quando MirrorsAreas)
    EnsureArea(ctx, area AreaRef) (RemoteArea, error)
    SyncMembers(ctx, area RemoteArea, members []Member) error   // adiciona e remove; revoga em até 5 min

    // Repositório
    EnsureRepo(ctx, spec RepoSpec) (RemoteRepo, error)           // privado, ramo main, nome do app
    SeedFiles(ctx, repo RemoteRepo, files []File) error           // só se o repositório estiver vazio
    EnsureDeployKey(ctx, repo RemoteRepo, key DeployKey) error    // key.ReadOnly define somente leitura ou escrita
    EnsureWebhook(ctx, repo RemoteRepo, hook Webhook) error       // destino, eventos (push), autorização
    FetchSnapshot(ctx, repo RemoteRepo, ref, dstDir string) error // baixa o conteúdo (clone raso ou arquivo) em diretório temporário sob /data, para a varredura de segredos; usa a chave somente leitura (Gitea) ou a credencial da organização (GitHub)
    DeleteRepo(ctx, repo RemoteRepo) error                        // só com confirmação do admin
}
```

- **Gitea**: `AreaRef` -> organização + equipe com escrita (`includes_all_repositories`), sincronizada por membro.
- **GitHub**: `MirrorsAreas=false`; o acesso ao repositório é por credencial da organização; sem equipes espelhadas.
- **Testes de contrato** (`tests/contract`): para cada adaptador, servidor HTTP falso; casos: cria do zero, repete (sem
  duplicar), falha no meio e retoma, credencial inválida, alcance indisponível.

## Publisher (Coolify na v1)

```go
type Publisher interface {
    Test(ctx) error
    EnsureProject(ctx, area AreaRef) (RemoteProject, error)                 // um projeto por área
    EnsureApp(ctx, spec PublishSpec) (RemoteApp, error)                     // nome {area}-{app}, fonte = repositório
    SetDomain(ctx, app RemoteApp, host string) error                        // {app}.{sufixo}
    DeployHookURL(ctx, app RemoteApp) (url string, auth HeaderAuth, err error) // usado no webhook do repositório
    LatestDeployment(ctx, app RemoteApp) (DeployStatus, error)              // resultado da última publicação
    DeleteApp(ctx, app RemoteApp) error
}
```

- `PublishSpec` inclui a chave de implantação **somente leitura** e a origem (URL SSH) do repositório; o Craftero não fica
  no caminho de acesso ao app (FR-034b).
- O primeiro deploy acontece ao criar o app (instant deploy), como no sistema anterior.
- Alcance: o endereço do Coolify é configurável e pode estar em outro servidor (FR-034c).

## IdentityProvider (OIDC)

```go
type IdentityProvider interface {
    AuthCodeURL(state, nonce string) string
    Exchange(ctx, code string) (Identity, error)   // Identity{Subject, Email, Name}
}
```

Domínios de e-mail autorizados e criação de usuário ficam no serviço `auth`, não no adaptador (FR-014a, FR-014b).

## Ordem das etapas do provisionamento e o que cada uma exige dos adaptadores

| Etapa | Chamadas |
|---|---|
| `validar` | nome único, área e Receita, capacidade de escrita nos provedores (`Test`) |
| `repositorio` | `EnsureArea` (se espelha), `EnsureRepo`, `SeedFiles` |
| `acesso` | `SyncMembers` |
| `chave_implantacao` | `EnsureDeployKey` (leitura para o Coolify; escrita para o ambiente) |
| `ambiente` | `runtime` cria o diretório do app e valida imagem e limites da Receita; o contêiner e a rede só nascem ao iniciar |
| `publicacao` | `EnsureProject`, `EnsureApp`, `SetDomain` |
| `webhooks` | `EnsureWebhook` (deploy e varredura) |
| `primeira_publicacao` | lê as variáveis declaradas (`RepoProvider.ReadFile` do `compose.yaml`, melhor esforço) e acompanha a publicação até um estado final (`LatestDeployment`; na 002, `ListDeployments` com etapas) |

Cada etapa grava sua saída (IDs remotos) no passo, sem segredos, e a nova tentativa a reaproveita.

> **Spec 002 (gestão da publicação).** O app nasce com `visibility = 'protected'` (nada fica público por padrão); apps criados antes
> da 002 ficam `unmanaged` até o admin protegê-los. As interfaces `RepoProvider` (`ReadFile`, `IdentityReporter`) e `Publisher`
> (`Capabilities`, variáveis, reinício, logs, `PinCommit`) foram ampliadas em
> `specs/002-publishing-management/contracts/provider-adapters.md`; nenhuma etapa acima mudou de ordem.
