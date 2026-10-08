# Pesquisa (Fase 0): Gestão da publicação pelo portal

Esta pesquisa parte do código existente (`internal/providers/publisher/coolify`, `internal/apps/publication_status.go`,
`internal/api/hooks_handlers.go`, `internal/auth/logins.go`, `internal/audit`, `internal/alerts`) e do material da 001
(`research.md` D8 a D10). Não houve acesso à internet: tudo o que depende da API do Coolify está listado na seção
**Validações pendentes** (V1 a V8) com alternativa, e deve ser conferido contra a versão em uso antes de implementar.

## D1. Onde impor o login dos apps: gateway próprio na frente do Traefik

- **Decisão**: um proxy reverso por host (`craftero gateway`), mesmo binário e processo separado do plano de controle,
  entre o ingresso (túnel ou balanceador) e o Traefik do Coolify. Para cada requisição: resolve o host, confere a
  visibilidade (`protected`, `public`, `unmanaged`), exige o cookie do host e repassa ao Traefik (o Coolify segue
  cuidando de rota e certificado) com o `Host` original.
- **Justificativa**: a proteção não pode depender de rótulos do `compose.yaml` do repositório (a IA e o usuário os editam);
  não depende de recursos da API do Coolify; funciona com o Coolify em outro servidor; e, por ser um processo à parte que
  valida sessões localmente, os apps seguem acessíveis a quem já tem sessão quando o Craftero está parado (FR-032).
- **Alternativas**:
  1. `forwardAuth` do Traefik por rótulos do app: contornável (rótulos no repositório) e dependente de o Coolify aceitar
     rótulos próprios em apps `dockercompose` (V5).
  2. Middleware global no Traefik por arquivo dinâmico: exige acesso ao disco do servidor do Coolify e escopo por app não
     é possível sem rótulos.
  3. Embutir o proxy no processo do Craftero: mais simples, mas viola FR-032 (apps caem com o Craftero) e carrega todo o
     tráfego dos apps para o plano de controle.
  4. Cloudflare Access (como hoje, via túnel): continua possível para apps `unmanaged`; fora do Craftero e cobrado por
     usuário, então não atende "gerenciar tudo pelo portal".
- **Implicação**: emenda E2 da constituição (ver `plan.md`).

## D2. Fluxo de login e sessão por host

- **Decisão**: handshake em três saltos, sem sessão compartilhada entre console e apps:
  1. Sem cookie válido no host `H`, o gateway responde 302 para `{console}/apps-auth/start?host=H&rd=<caminho>` com `state`
     assinado.
  2. O Craftero valida que `H` é rota conhecida e `protected`, inicia o login no **provedor de login dos apps** (D3) e, no
     retorno, confere domínio de e-mail, `email_verified` e autorização (D4). Se autorizado, redireciona a
     `https://H/_craftero/callback?ticket=…&rd=…`; se não, abre a tela de acesso negado.
  3. O gateway valida o ticket (assinatura, host, validade de 60 s, uso único em memória), emite o cookie `__Host-craftero_app`
     (host-only, `HttpOnly`, `Secure`, `SameSite=Lax`, sem `Domain`) com e-mail, nome, `iat`, `exp` e host assinados por
     HMAC e redireciona a `rd`.
- **Justificativa**: cookie por host (sem atributo `Domain`) impede que um app (código escrito por leigos com IA) leia a sessão
  de outro app ou do console, mesmo que compartilhem o domínio-pai; o host do console não pode ser usado por nenhum app
  (o nome reservado é recusado na criação); não há estado no gateway além do cache de uso único do ticket.
- **Alternativas**: cookie no domínio pai (rejeitado: um app malicioso leria a sessão dos demais); sessão em banco
  consultada a cada requisição (rejeitado: o gateway não pode depender do Craftero para servir, FR-032); JWT longo sem
  revalidação de acesso (rejeitado: não revoga, FR-028).
- **Duração**: padrão do cookie 8 h, configurável (`appSessionHours`). O cookie prova identidade; a **autorização** é sempre
  reavaliada pelo snapshot a cada requisição (D5).
- **Identidade para o app**: o gateway remove `X-Craftero-User-*` e `X-Forwarded-User` vindos do cliente e injeta
  `X-Craftero-User-Email` e `X-Craftero-User-Name` verificados (FR-031). Apps `public` não recebem esses cabeçalhos.
- **Saída**: `/_craftero/logout` limpa o cookie do host.

## D3. Provedor de login dos apps: conexão de identidade escolhida em configuração

- **Decisão**: o provedor é uma conexão `kind=identity` já existente (Google, Microsoft 365 ou outro OIDC), apontada por
  `settings.appLoginConnectionId`. Reaproveita `ConnLogins` e os domínios de e-mail autorizados da própria conexão
  (`allowedEmailDomains`), mas com **outro endereço de retorno** (`{PublicURL}/apps-auth/callback`), registrado pelo admin no
  provedor. O login com GitHub (`provider=github`) não é aceito aqui, por não garantir e-mail verificado do domínio.
- **Justificativa**: o login dos apps é independente do login do Craftero (hoje Gitea, que delega ao Google) e o código de
  descoberta, cache e teste de conexão já existe. A pergunta de "um provedor ou vários" foi respondida: um por organização.
- **Alternativas**: tela própria de cadastro do provedor dos apps (duplica `ConnLogins`); provedor por app (rejeitado na
  clarificação); reutilizar o mesmo cliente OIDC do Craftero (rejeitado: o endereço de retorno e, muitas vezes, o provedor
  são outros).
- **Falha**: sem provedor configurado, apps novos nascem `protected` mas o gateway nega com a mensagem "login dos apps não
  configurado" e gera o alerta `app_login_unavailable`; apps `unmanaged` não mudam.

## D4. Autorização por e-mail verificado

- **Decisão**: permitido se o e-mail verificado (a) pertence a um usuário `admin` do Craftero, (b) pertence a um usuário
  membro da área do app, ou (c) consta em `app_access_grants` do app. Comparação em minúsculas. Quem só usa apps não cria
  conta no Craftero (FR-027).
- **Justificativa**: o e-mail é o elo entre os dois logins (FR-025b). A conta do Craftero (Gitea/Google) e a dos apps
  (Google/Microsoft) compartilham o e-mail corporativo.
- **Risco aceito**: e-mail diferente entre os provedores não é reconhecido como membro; o admin concede por e-mail.

## D5. Snapshot de acesso e revogação

- **Decisão**: o Craftero mantém `appaccess.Snapshot` (host → app, visibilidade, e-mails autorizados) e o serve em
  `GET /internal/gateway/snapshot` com `ETag` e espera longa de até 30 s. O gateway revalida a cada mudança (e a cada 60 s
  no máximo), aplica a autorização **a cada requisição** com o cookie e grava o último snapshot em `/data/gateway/snapshot.json`.
- **Justificativa**: revogação em até 5 min (FR-028) com folga (mudanças chegam em segundos), sem consulta por requisição
  e sem depender do Craftero para servir (FR-032).
- **Compromisso**: com o Craftero parado, revogações não chegam ao gateway até o retorno. Documentado em
  `deploy/README.md` e na quickstart. O prazo de revogação configurável (`revocationMinutes`, padrão 5) é o teto do
  intervalo de revalidação.
- **Alternativas**: replicar o banco para o gateway (excessivo); revalidar o cookie em cada requisição no Craftero
  (viola FR-032).

## D6. Rota e visibilidade por app

- **Decisão**: coluna `apps.visibility` com `protected` (padrão para apps novos), `public` e `unmanaged` (apps anteriores à
  feature, protegidos pelo túnel). Só o admin muda; `public` exige `confirm=true` e fica sem expiração (clarificação).
  Para `unmanaged`, o gateway não é usado: o admin troca a rota do túnel para o gateway e depois escolhe o modo.
- **Verificação de proteção**: o gateway envia `POST /internal/gateway/heartbeat` com os hosts atendidos nos últimos minutos; o
  portal mostra "Protegido e recebendo tráfego" ou "Sem tráfego pelo gateway: confira o DNS ou o túnel". Isso cobre a pergunta
  de FR-031 (outro caminho de acesso) com um aviso, já que o Craftero não alcança a rede do cliente.
- **Topologia exigida (documentada)**: o ingresso aponta os hosts dos apps ao gateway; o Traefik do Coolify só é alcançável
  pelo gateway (rede interna ou regra de firewall). O gateway também adiciona `X-Craftero-Gateway` com segredo, útil para
  o admin exigir o cabeçalho no firewall ou no Traefik se quiser.

## D7. Autenticação gateway ↔ Craftero

- **Decisão**: dois segredos de instalação: `CRAFTERO_GATEWAY_TOKEN` (bearer do gateway nas rotas `/internal/gateway/*`) e
  `CRAFTERO_GATEWAY_KEY` (HMAC de ticket e cookie, derivado em HKDF em dois usos). As rotas internas ficam fora do
  roteamento público do ingresso (documentado) e exigem o bearer.
- **Justificativa**: simples, sem PKI e sem banco. Rotação: trocar o segredo e reiniciar os dois processos (as sessões dos apps
  caem e as pessoas refazem o login).

## D8. Variáveis de ambiente e segredos

- **Decisão**: tabela `app_env_vars` com valor **selado** (`secrets.Sealer`, AES-GCM com a chave mestra), indicador de
  segredo, origem (`declared` ou `manual`) e estado (`declared`, `set`, `unused`). As **declaradas** vêm do `compose.yaml`
  do ramo publicado (novo `RepoProvider.ReadFile`), por `gopkg.in/yaml.v3`: referências `${NOME}`, `${NOME:-padrão}`,
  `${NOME:?mensagem}` (obrigatória) e itens de `environment` sem valor. A detecção roda no push (webhook) e ao abrir a seção.
  Segredo é inferido por nome (`KEY`, `SECRET`, `TOKEN`, `PASSWORD`, `PASS`, `PRIVATE`) e o admin pode trocar.
- **Aplicar**: envia ao Coolify por lote (V1) as variáveis alteradas e pede **reinício** (V2); se o Coolify não reiniciar com
  as novas variáveis, usa nova publicação do mesmo commit. O estado "pendente" é a diferença entre o hash do valor atual e o
  `applied_hash`.
- **Máscara**: segredo nunca volta pela API (`set: true|false`); valores não secretos aparecem ao admin e a quem tem a
  liberação (nunca a quem não tem a liberação). Auditoria registra nome e ação.
- **Alternativas**: variáveis só no Coolify (rejeitado: spec exige o Craftero como fonte de verdade); declarar variáveis em
  arquivo próprio do repositório (`.craftero.yaml`; mais um formato para a IA aprender, e a 001 já aponta o `compose.yaml`).

## D9. Publicações, progresso e logs

- **Decisão**: tabela `publications` (uma linha por tentativa: origem `push`, `manual`, `env_apply`, `rollback` ou `retry`),
  atualizada pelo `Tracker` (evolução do `PublicationTracker`): consulta o destino a cada 5 s enquanto há publicação ativa,
  mapeia o estado para etapas legíveis (`queued`, `fetching`, `building`, `starting`, `verifying`, `live`, `failed`) e grava
  horários. O adaptador do Coolify deriva as etapas por marcadores do log (clonar, construir, subir) com *fallback* para
  `building`; etapas finas são best effort (V6).
- **Log**: `GET .../log?offset=` busca o log da publicação no destino sob demanda, com máscara de valores de segredos
  conhecidos (exata, mínimo 4 caracteres) e das regras do gitleaks já usadas na varredura; ao terminar, guarda até 256 KB do
  final (padrão `publicationLogMaxKB`) para continuar acessível se o Coolify apagar o histórico.
- **Tempo quase real**: o navegador consulta a cada 3 s enquanto a publicação está ativa; sem SSE ou WebSocket novos.
- **Alertas e auditoria**: falha gera `publication_failed` (já existe) com etapa; sucesso e falha geram `publication.finished`.
- **Retenção**: padrão 30 dias e 50 publicações por app (`publicationLogRetentionDays`), pelo `RetentionJob` existente.
- **Alternativas**: guardar o log completo sempre (SQLite incha); apenas redirecionar ao Coolify (viola FR-001).

## D10. Reiniciar e voltar versão

- **Reiniciar**: endpoint de reinício do destino (V2). **Voltar versão**: o destino não oferece rollback de aplicativos
  `dockercompose` (V4), então o Craftero **fixa o commit** da publicação escolhida no app do Coolify (`git_commit_sha`) e
  publica. Enquanto fixado (`apps.pinned_commit`), o portal mostra "Versão fixada" e novos envios **não** são publicados
  (o Craftero ignora o disparo; o Coolify também respeita o commit fixo). "Voltar a seguir o código mais recente" remove a
  fixação e publica o último commit.
- **Justificativa**: entrega o resultado pedido (versão antiga no ar sem nova construção de imagem arquivada) sem registro de
  imagens; os dados do volume não mudam. Em apps com migração de banco, voltar código pode ser incompatível: o aviso aparece
  na tela de confirmação.
- **Alternativas**: reconstruir imagens antigas armazenadas (exige registro); `git revert` automático (altera o histórico do
  repositório da empresa, rejeitado).

## D11. Auditoria dos envios e origem do envio

- **Decisão**: o webhook de push (GitHub e Gitea) passa a registrar uma linha em `repo_pushes` e uma entrada `repo.push`
  na auditoria: conta que fez o push (`pusher`), ramo, quantidade de commits, SHA curto e mensagem do último commit, autor do
  commit (nome e e-mail, só informativo) e se o ramo é o publicado. Entregas duplicadas são descartadas pelo identificador
  de entrega (`X-GitHub-Delivery`, `X-Gitea-Delivery`). Envios a outros ramos ficam registrados sem disparar publicação
  (FR-021).
- **Nome exibido**: se o e-mail da conta bate com um usuário do Craftero, mostra o nome dele; senão, o login do repositório
  marcado como "fora do Craftero" (clarificação).
- **Origem editor × externa**: os envios do ambiente de edição usam a chave de implantação de escrita do workspace (001, D10),
  então o provedor os atribui à identidade técnica do Craftero. Quando o `pusher` é essa identidade (descoberta no `Test` da
  conexão do repositório, V7), a origem é `editor` e a autoria é do **detentor do bloqueio no instante do envio**
  (`workspace_locks`), conferido com o e-mail do commit; qualquer outro `pusher` é `external`. Isso refina a regra "quem fez
  o envio conforme o provedor" para o caso do editor, em que o provedor só enxerga o robô.
- **Alternativas**: nunca distinguir origem (perde o ponto do critério de aceitação); usar horário e heurística de ambiente
  ligado (frágil).

## D12. Liberação por app

- **Decisão**: `apps.publication_mgmt_enabled` (como `terminal_enabled`), ligado por `PATCH /apps/{id}` pelo admin. Guard
  `RequirePublicationManager`: admin, ou membro da área do app com a liberação. Rotas de acesso e visibilidade exigem
  `Admin`. A API de "meus apps" devolve `canManagePublication`, e a SPA só mostra a seção quando é `true`. A negativa vale
  para chamadas diretas (FR-034).
- **Capacidades liberadas**: variáveis e segredos (sem leitura de segredo), republicar, reiniciar, voltar versão, progresso e
  logs. **Não liberadas**: acesso, visibilidade, exclusão do app, outros apps.

## D13. Deriva (diferente do configurado)

- **Decisão**: ao abrir a seção (ou por pedido), compara variáveis do Craftero com as do Coolify (nomes e hash dos valores) e
  o commit fixado. Diferença mostra "diferente do configurado" e o botão "Reaplicar" (o Craftero é a fonte de verdade).
  Sem verificação periódica, para manter a leveza.

## D14. Apps existentes

- **Decisão**: a migração `0011` marca todos os apps existentes como `unmanaged` e lê as variáveis atuais do Coolify na
  primeira abertura (valores secretos são importados selados). O app não é interrompido; o admin escolhe o modo quando o
  túnel passar a apontar para o gateway.

## D15. Interface

- **Decisão**: um componente `PublicationPanel` usado na lista de apps do admin e na lista do user com liberação.
  Abas: Resumo (estado, endereço, versão fixada, progresso), Variáveis, Histórico (com log), Logs do app. Para o admin, o
  `AccessPanel` (visibilidade e concessões). Textos novos em `pt-BR.json`; erros por código estável
  (`publication.in_progress`, `env.invalid_name`, `env.declared_in_use`, `access.public_requires_confirm`,
  `app.login_not_configured`, `publication.pinned`).

## D16. Desempenho e leveza

- **Plano de controle**: sem trabalho em segundo plano permanente além do `Tracker` (só com publicação ativa) e do snapshot
  (reconstruído sob mudança; construção linear em apps × membros, com 500 apps e 200 usuários abaixo de 5 ms).
- **Gateway**: `httputil.ReverseProxy` com `Transport` compartilhado, mapa em memória; meta de 64 MB com 500 hosts, medida em
  teste novo de memória ao lado de `tests/memory/rss_test.go`. Sem TLS no gateway: o ingresso termina o TLS.

## Validações contra o Coolify em uso (T003, 2026-10-08)

Feitas contra o Coolify 4.0.0-beta.463 (`admin.marcelojunqueira.com.br`) com um app `dockercompose` de teste no projeto Apps,
ambiente production, a partir de um repositório privado (chave de implantação), por `tests/contract/coolify_live_test.go`
(só roda com `COOLIFY_LIVE_URL`, `COOLIFY_LIVE_TOKEN` e `COOLIFY_LIVE_APP`).

| # | Resultado | Alternativa adotada |
|---|---|---|
| V1 | **Confirmada.** `PATCH /applications/{uuid}/envs/bulk` aceita lote (`201`) e `GET /envs` devolve os valores, inclusive de segredos. O campo é `is_buildtime` (e não `is_build_time`); o adapter foi corrigido e segredos ficam só em tempo de execução. O Coolify cria uma cópia `is_preview` de cada variável e **não** a apaga junto com a normal: o adapter agora remove as duas. | Chamadas individuais ficam como fallback se o lote responder 404/405 |
| V2 | **Confirmada.** `GET /applications/{uuid}/restart` responde `200` e abre uma publicação com `restart_only: true` que recria o `.env` com as variáveis de execução; ela aparece em `/deployments/applications/{uuid}`, então o acompanhamento enxerga o reinício. | Nova publicação do mesmo commit, se o endpoint sumir |
| V3 | **Confirmada.** `GET /applications/{uuid}/logs?lines=` devolve `{logs}`. Enquanto o contêiner novo sobe, responde `400`; a tela mostra o erro e uma nova consulta funciona. | Mensagem de "log indisponível" |
| V4 | **Confirmada para commit fixo.** `PATCH` com `git_commit_sha` é aceito e `HEAD` volta ao ramo; uma publicação com um SHA inexistente falha na etapa `fetching`. Não há rollback pela API de apps `dockercompose`. | Fixar o commit (D10), como escolhido |
| V5 | **Não testada.** Irrelevante: o gateway não depende de rótulos. | — |
| V6 | **Parcial.** Os marcadores vistos no log (`Importing`, `Pulling & building`, `Starting new application`) produzem `fetching`, `building`, `starting` e `live`; a falha de clone vira `failedStage = fetching`. Achado importante: o Coolify marca como `hidden` quase todo o log útil (saída do build, erros e traços), e só ~4% do texto fica visível. O adapter agora inclui as linhas ocultas (só o campo `output`, nunca o `command`) e os segredos são mascarados pelo Craftero. | Etapas grossas se um marcador mudar |
| V7 | **Não testada**: exige um push real com chave de implantação nos provedores. Vale a alternativa: bot configurado em `botLogin` (conta técnica) e detentor do bloqueio. | Detentor do bloqueio e e-mail do commit |
| V8 | **Confirmada.** Com `domainScheme=http`, o Traefik atende `GET /` na porta 80 pelo IP com o cabeçalho `Host` do app, sem redirecionar para HTTPS (`200`). O gateway pode chamar o Traefik por HTTP. | HTTPS com SNI, se o destino exigir |

## Fora do escopo (confirmado)

Domínios próprios, convidados externos, caminhos públicos para webhooks de terceiros, vários provedores de login dos apps,
publicação interna do Craftero (substituição do Coolify), migração de apps do Coolify, SSO SAML. O contrato `Publisher` fica
pronto para a publicação interna futura (D15 e `contracts/provider-adapters.md`).

## Revisão de segurança (T103, 2026-10-08)

| Risco | Situação |
|---|---|
| Redirecionamento aberto em `rd` | `gateway.SafeRD` aceita só caminho relativo (sem `//`, `\\` ou controle); o destino do ticket vem de `PublicURL` do app no banco, nunca da requisição. Testes em `tests/contract/gateway_test.go`. |
| CSRF no handshake | `state` e `nonce` aleatórios no cookie assinado do console (10 min, `HttpOnly`, `SameSite=Lax`, `Path=/apps-auth`); o `callback` confere `state` em tempo constante. A API usa cookie de sessão `SameSite=Lax` e todas as mudanças são `POST/PUT/PATCH/DELETE`. |
| Ticket e cookie | JWS HS256 de 60 s com `jti` de uso único, `aud` = host; cookie `__Host-`, `HttpOnly`, `Secure`, sem `Domain`, só prova identidade (a autorização é reavaliada no snapshot). O cookie do gateway não segue ao app. |
| Cabeçalhos de identidade | `X-Craftero-*`, `X-Forwarded-User/Email` e `X-Auth-Request-*` do cliente são descartados; nome e e-mail injetados passam por `headerSafe`. |
| XSS | Logs e variáveis são exibidos por interpolação do Lit (escapada); a página de acesso negado do gateway usa `html.EscapeString`; o log guardado tem os segredos mascarados. |
| SSRF em `gatewayUpstream` | Só `http(s)` com host, definido pelo admin na conexão; o gateway escolhe o destino pelo host do snapshot, nunca pelo cabeçalho `Host` livre. Quem é admin pode apontar para um serviço interno: é confiança de admin, documentada em `deploy/README.md`. |
| Rotas internas | Bearer comparado em tempo constante; desligadas sem `CRAFTERO_GATEWAY_TOKEN`; fora do ingresso (README); `Cache-Control: no-store`. |
| Validação | E-mail (formato, 254 caracteres, domínio do login dos apps), nome de variável (`NamePattern`), tamanho de valor, `confirm` para público e para voltar versão. SQL só com parâmetros. |
| Tamanho de corpos | `/api/`, `/auth/`, `/hooks/` e `/internal/` passam por `MaxBytesReader`; o heartbeat limita a 1 MB; o snapshot lido pelo gateway, a 32 MB. |
| Segredos | Valores cifrados em repouso, nunca devolvidos nem gravados na auditoria; testado em `internal/api` e `tests/integration`. |
