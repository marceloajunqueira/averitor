# Como adicionar um provedor

O Averitor fala com o mundo externo por **adaptadores** atrás de duas interfaces em `internal/providers/types.go`:
`RepoProvider` (origem do repositório: Gitea e GitHub na v1) e `Publisher` (destino da publicação: Coolify na v1).
Adicionar um provedor novo não altera as Receitas existentes: a Receita só aponta para uma **conexão**.

## Regras que todo adaptador segue

1. **Idempotência.** Toda operação `Ensure*` cria se não existir e, se existir, reutiliza e sincroniza. Repetir uma
   etapa depois de uma falha nunca duplica nada (é assim que o "Tentar de novo" funciona).
2. **Erros com código estável.** Use `*providers.Error` com um dos códigos: `provider.unreachable` (rede ou 5xx),
   `provider.credentials_invalid` (401/403), `provider.conflict`, `provider.not_found`. O cliente HTTP comum
   (`providers.NewHTTP`) já traduz falhas de rede e de credencial; trate 404 e 409 conforme a operação.
3. **Nunca registre segredos** (tokens, chaves) em log, em erro ou na saída das etapas.
4. **Nada fixo no código.** Endereços, organização e sufixos vêm da conexão (`providers.Config`).
5. **Capacidades.** Declare em `Capabilities()` o que o provedor faz: `MirrorsAreas` (área vira
   organização/equipe) e `WebhookAuthHeader` (o webhook aceita o cabeçalho `Authorization`, necessário para o gatilho de
   deploy do Coolify). O provisionamento pula o que o provedor não faz.

## Passo a passo

1. Crie o pacote (por exemplo, `internal/providers/repo/gitlab/gitlab.go`) com um construtor
   `func New(cfg providers.Config) (providers.RepoProvider, error)`.
2. Registre em `cmd/averitor/main.go`: `registry.RegisterRepo("gitlab", gitlab.New)` (ou `RegisterPublisher`).
3. Permita o valor em `internal/db/migrations` (acrescente uma migração que amplie o `CHECK` de `connections.provider`)
   e em `internal/connections/service.go` (mapa `providersByKind`, com os provedores válidos por tipo).
4. Acrescente o item ao catálogo em `web/src/pages/integrations-catalog.ts` (categoria, logotipo em
   `web/src/components/logos.ts` e campos da configuração) e as mensagens em `web/src/i18n/pt-BR.json`.
   Campos que o servidor precisa conferir (como o sufixo de domínio) entram em `internal/connections/config.go`.
5. Escreva o **teste de contrato** em `tests/contract/` contra um servidor HTTP falso em memória, com os casos:
   - cria do zero;
   - repete sem duplicar (compare contadores de criação);
   - falha no meio e retoma (injete um erro 5xx uma vez);
   - credencial inválida (`provider.credentials_invalid`);
   - alcance indisponível (`provider.unreachable`).
   Use `tests/contract/gitea_test.go` e `tests/contract/github_test.go` como modelo.

## Contratos

- Ordem das etapas do provisionamento e o que cada uma exige dos adaptadores:
  `specs/001-workspace-governance-platform/contracts/provider-adapters.md`.
- O GitHub não espelha áreas e não envia cabeçalho `Authorization` nos webhooks; por isso, com GitHub, o Averitor só
  registra o webhook de varredura e a publicação automática depende do gatilho do próprio destino (no Coolify, o
  webhook manual de Git).

## Gestão da publicação (spec 002)

Além do provisionamento, o portal gerencia a publicação de cada app. Isso amplia as interfaces; o contrato completo está em
`specs/002-publishing-management/contracts/provider-adapters.md`.

- `RepoProvider.ReadFile(ctx, repo, ref, path)` lê um arquivo do repositório (limite de 1 MB; `CodeNotFound` se não existe). O
  Averitor lê o `compose.yaml` do ramo publicado para descobrir as variáveis de ambiente declaradas.
- `RepoProvider` pode implementar `IdentityReporter` (`Identity(ctx) (login, err)`): o login da conta técnica usada nos pushes
  do ambiente de edição, para separar esses envios dos feitos de fora. No modo GitHub App ele devolve vazio e vale o campo
  `botLogin` da conexão.
- `Publisher` ganhou `Capabilities()`, `ListEnv`, `SyncEnv` (idempotente), `Restart`, `ListDeployments`, `DeploymentLog`,
  `AppLog` e `PinCommit` (sha vazio volta a seguir o ramo). Um destino que não faz algo devolve a capacidade como `false` em
  `PublisherCapabilities` (`Envs`, `Restart`, `AppLogs`, `PinnedCommit`, `DeploymentLog`) e o portal esconde o recurso, sem erro.
- `Publisher` ganhou `Stop` e `Start` (idempotentes, capacidade `Stop`), usados para suspender e reativar os apps de um tenant
  (spec 004). Sem a capacidade, a suspensão usa só o bloqueio do gateway.
- `Deployment.FailedStage` e as etapas (`queued`, `fetching`, `building`, `starting`, `verifying`, `live`, `failed`) alimentam o
  progresso; se o destino não separa as etapas, devolva `Stage` vazio e o portal mostra "construindo".
- Testes de contrato: `tests/contract/coolify_mgmt_test.go` e `tests/contract/readfile_test.go` são o modelo (servidor falso
  com variáveis, reinício, logs, publicações e fixação de commit).
- O acesso aos apps (login, lista de pessoas e gateway) **não** passa pelo `Publisher`: o destino só precisa ser alcançável
  pelo gateway, e o endereço fica em `config.gatewayUpstream` da conexão de publicação.

## GitHub: GitHub App em vez de token pessoal

A conexão do GitHub aceita dois modos (`config.authMode`). Sem `authMode`, a credencial é um token de acesso pessoal.
Com `"app"`, a credencial é a **chave privada do GitHub App** e a configuração traz `appId` e, opcionalmente,
`installationId` (o adaptador procura a instalação pela organização quando falta). O adaptador assina um JWT RS256
(`internal/providers/repo/github/app.go`), troca por um token de instalação de 1 hora e o renova sozinho; nada
depende do token de uma pessoa. O App precisa das permissões de repositório *Administration*, *Contents* e
*Webhooks* com escrita e *Metadata* só leitura, e só cria repositórios em **organizações** (contas pessoais não valem).

### Registro do App por manifesto

Em **Integrações → GitHub → Registrar um App no GitHub**, o admin só informa a organização. O servidor abre uma página
(`/api/v1/github-app/register`) que envia o manifesto ao GitHub; depois que o admin confirma lá, o GitHub volta para
`/api/v1/github-app/callback`, onde o Averitor troca o código pelas credenciais do App e cria sozinho:

- a integração de origem do GitHub (modo `app`, com a chave privada gravada criptografada);
- o provedor de login com GitHub (OAuth do mesmo App), **desligado** até o admin definir os domínios de e-mail, porque
  qualquer pessoa tem conta no GitHub. O login usa o e-mail principal verificado.

O App ainda precisa ser instalado na organização: o callback leva o admin direto à página de instalação.

### Conta pessoal (sem organização)

A organização é opcional, como no Coolify. Sem ela, o App é registrado na conta pessoal e os repositórios dos apps ficam
nessa conta. O GitHub não deixa o token de **instalação** de um App criar repositórios em conta pessoal; só o token de
**usuário** do App faz isso. Por isso, nesse modo o manifesto pede a autorização do dono ao instalar
(`request_oauth_on_install`) e o GitHub volta para `/api/v1/github-app/authorized`. A credencial da conexão passa a ser um
JSON (`AppSecret`: chave privada, segredo do cliente e o par de tokens de usuário), e o adaptador renova o token a cada
8 horas e regrava o par novo (o token de renovação vale uma vez só e expira se ficar 6 meses sem uso). Todo o resto
(arquivos, chaves de implantação, webhooks) continua usando o token de instalação.
