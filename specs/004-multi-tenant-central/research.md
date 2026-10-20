# Pesquisa e decisões: Multi-Tenant com Central de Administração

**Spec**: [spec.md](spec.md) | **Plano**: [plan.md](plan.md)

Cada decisão segue o formato Decisão / Motivo / Alternativas. Tudo o que está marcado **(validar)** depende de medição ou
de conferir a documentação do terceiro antes de implementar; nenhum item bloqueia o plano. O ambiente onde este plano foi
escrito não tem o toolchain do Go instalado, então nada aqui foi compilado: as referências ao código vêm de leitura dos
arquivos citados.

## Mapa do código que a mudança toca

| Fato verificado | Onde | Consequência |
|---|---|---|
| 36 arquivos recebem `*db.DB`; só 6 métodos são usados (`ExecContext`, `QueryContext`, `QueryRowContext`, `BeginTx`, `Conn`, `Close`) | `internal/*`, `cmd/averitor/main.go` | dá para trocar `Read` e `Write` por uma interface que escolhe o banco do tenant pelo `ctx`, sem reescrever os repositórios |
| Todo repositório já filtra por `org_id` (301 referências) e o `orgctx` já existe | `internal/orgctx`, `internal/db/migrations` | `org_id` vira o identificador do tenant; o filtro continua como defesa em profundidade |
| Um único `secrets.Sealer` (AES-256-GCM, `nonce‖cifrado`, sem versão) usado em 10 arquivos, sem `ctx` | `internal/secrets` | a assinatura precisa ganhar o contexto; o formato precisa continuar abrindo o que já está gravado |
| Sessão assinada com `sha256("averitor/session/"+chave)` e id aleatório no banco | `internal/auth/session.go` | a chave de assinatura passa a ser por tenant |
| Fila em memória, por classe, sem noção de tenant | `internal/jobs/queue.go` | a justiça entre tenants entra na própria fila |
| Agendador registra tarefas `func(ctx) error` que capturam `org.OrgID` | `cmd/averitor/main.go` (~linha 430) | precisa de um adaptador "para cada tenant" |
| Cada ambiente tem a rede `averitor-net-{appId}` e o Averitor se conecta a ela | `internal/runtime/docker/client.go` | já isola ambientes entre si (FR-028a) e dá um caminho de rede do ambiente até o Averitor sem passar pela internet |
| A chave real de IA é gravada em `/run/averitor/ai-key` dentro do ambiente | `internal/workspaces/agentcfg.go`, `agent_start.go`, `service.go:686` | é o que o proxy de IA precisa eliminar (FR-031, FR-032) |
| Snapshot do gateway é um mapa `host → rota` calculado para uma organização | `internal/gateway/snapshot.go`, `internal/appaccess/service.go` | passa a ser a união dos tenants, mais o estado de cada host de portal |
| Métricas de ambiente a cada 30 s; disco a cada 5 min; janelas e TTL a cada 15 s | `main.go` | o limite rígido de 98% precisa de uma amostragem de memória mais curta |
| Memória: 512 MB de teto, medido em `tests/memory/rss_test.go` | constituição I | o conjunto de bancos abertos precisa ser limitado e medido |

## R1. Armazenamento: um arquivo SQLite por tenant, escolhido pelo contexto

**Decisão.** Dois níveis de banco:

- `platform.db`: dados da plataforma (tenants, super admins, planos, limites, convites, sessões de suporte, auditoria da
  central, alertas da central, consumo agregado de IA, estado das tarefas).
- `tenants/<tenantId>/tenant.db`: todos os dados de um tenant, com o mesmo esquema de hoje.

`db.DB.Read` e `db.DB.Write` deixam de ser `*sql.DB` e passam a ser uma interface `db.Conn` (os 6 métodos acima). A
implementação `routedConn` lê o tenant de `orgctx.ID(ctx)`, abre o arquivo sob demanda e devolve o `*sql.DB` dele. Sem
tenant no contexto, a chamada **falha** com `db.ErrNoTenant`: nenhum código consegue, por esquecimento, ler o banco errado
(FR-028). O acesso à plataforma usa um `platformdb.DB` separado, com o mesmo formato (uma escrita, várias leituras).

O conjunto de bancos abertos é um cache LRU: no máximo `TENANT_DB_OPEN` (padrão 16) tenants abertos ao mesmo tempo, fechados
após 5 minutos sem uso. Cada tenant aberto custa 1 conexão de escrita e até 4 de leitura, com cache de página de 4 MB
cada: no pior caso cerca de 20 MB por tenant aberto, então o teto do cache é o que garante o limite de 512 MB. Para os
bancos de tenant, o `cache_size` de leitura cai para 2 MB e as conexões de leitura para 2 (**validar** com
`tests/memory`).

Migrações: o diretório atual `internal/db/migrations` vira o esquema de **tenant**; a plataforma ganha
`internal/platformdb/migrations`. Ao subir, cada tenant ativo é migrado em paralelo limitado (4); a falha de um marca o
tenant como `migration_failed` (indisponível, com alerta à central) e os demais seguem (FR-029).

Migração da instalação atual (FR-009, SC-010), sem ação manual:

1. Se existe `averitor.db` e não existe `platform.db`: criar `platform.db`; copiar o banco com `VACUUM INTO` para
   `tenants/<orgId>/tenant.db` (o `orgId` existente vira o id do tenant); conferir `PRAGMA integrity_check` e a contagem de
   linhas das tabelas principais; só então renomear o original para `averitor.db.pre-004` (nunca apagar).
2. Registrar o tenant `legacy` com `slug` derivado do domínio, estado `active`, `legacy_keys=1` e o modo `standalone`.
3. Qualquer falha antes do passo de renomear deixa o `averitor.db` intacto, e a subida seguinte repete o processo
   (idempotente).

Os diretórios de trabalho dos ambientes continuam em `/data/workspaces/{appId}` e `/data/run/{appId}`: os ids de app são
únicos na instalação, então não há colisão, e as instalações atuais não mudam de layout. O disco de um tenant é a soma dos
apps dele.

**Motivo.** Responde à sua pergunta sobre `tenant.db`: o arquivo por tenant dá backup, exportação, restauração e remoção
por arquivo (US6), isolamento forte (um filtro esquecido não vaza dados) e escrita única por tenant em vez de global. O
custo é a migração em N arquivos e a ausência de consultas entre tenants, resolvidos com a `platform.db` e as agregações
da seção R7. Só funciona com um servidor, que é o escopo esclarecido.

**Alternativas.** (a) Um banco só, com `org_id` e filtros: é o que existe, mas não dá isolamento nem exportação por arquivo,
e uma consulta sem filtro vaza. (b) Reescrever os 36 repositórios para receber um `TenantDB`: mesma segurança, 10 vezes o
trabalho e risco de regressão. (c) Postgres: contraria o princípio I e o modo standalone leve.

## R2. Resolução do tenant e o gateway

**Decisão.** `orgctx.Resolver` ganha `HostResolver`: no modo multi-tenant resolve o tenant pelo cabeçalho `Host` consultando
`tenant_hosts` (cache em memória, invalidado a cada mudança); no standalone continua o `Single`. Os hosts são:

- central: o host de `PUBLIC_URL`;
- tenant: `<slug>.<TENANT_DOMAIN>`, com `TENANT_DOMAIN` igual ao host de `PUBLIC_URL` quando não informado.

O despachante de rotas separa por classe de host: rotas `/api/v1/central/*` e a SPA da central só existem no host da central;
rotas de tenant só em hosts de tenant. Assim nenhuma rota de alteração de limite, plano ou estado fica alcançável pelo
subdomínio do tenant, nem em sessão de suporte (FR-003b).

O gateway continua sendo o ingresso do tráfego dos tenants (FR-011): o curinga `*.dominio` aponta para ele, que (1) usa o
snapshot, agora com a lista de hosts de portal e o estado de cada um, para mostrar a **página neutra** de host
desconhecido sem consultar o plano de controle; (2) encaminha o tráfego do portal ao Averitor mantendo o `Host`; (3) segue
protegendo os apps. O plano de controle **também** resolve pelo `Host`, em profundidade: o gateway filtra, mas não é a
única barreira. Com o gateway parado, o portal dos tenants fica fora do ar neste desenho (o gateway sobe junto e é leve); o
standalone não usa o gateway para o portal.

Cookies: o cookie de sessão é `host-only` (sem atributo `Domain`) e a chave de assinatura é por tenant (R3), então uma
sessão de um subdomínio não vale em outro mesmo que um cookie vaze para ele (FR-012). **Validar** nos testes que nenhum
cookie do Averitor define `Domain`.

**Alternativas.** Cabeçalho `X-Averitor-Tenant` colocado pelo gateway: cria uma confiança extra que não existe hoje e
quebra o acesso direto ao plano de controle em testes. Caminho `/t/<slug>/` em vez de subdomínio: contraria o pedido e
quebra o `base: './'` do front-end e os cookies.

## R3. Segredos: chave por tenant derivada da chave mestra

**Decisão.** A `SECRET_KEY` vira a chave mestra. Cada tenant usa `HKDF-SHA256(master, salt="averitor/tenant/v1",
info=tenantId)` para a cifra de segredos e para a assinatura de sessões; a plataforma usa `info="platform"`
(`golang.org/x/crypto/hkdf`, já nas dependências). `secrets.Sealer` vira uma interface `Seal(ctx, plain)` /
`Open(ctx, sealed)` que escolhe a chave pelo tenant do contexto (os 10 arquivos que a usam já têm `ctx` nas funções).

Compatibilidade: o tenant `legacy` tem `legacy_keys=1`. Para ele, `Open` tenta a chave derivada e, se a autenticação do
GCM falhar, a chave mestra pura (valores antigos); `Seal` já grava com a chave derivada. Uma tarefa `reselar-segredos`
percorre as colunas cifradas do inventário (R12), reescreve com a chave derivada e, ao zerar os valores antigos, limpa
`legacy_keys`. Isso mantém o SC-010 (nenhuma ação manual) e é o mesmo mecanismo que permitirá a rotação da chave mestra
(lista de chaves com identificador, fora desta entrega, mas o formato não fecha essa porta).

O pacote de exportação nunca leva segredos (R12); a restauração de um backup do tenant na mesma instalação funciona porque a
chave mestra é a mesma; em outra instalação os segredos não abrem e o sistema lista o que recadastrar (FR-027a).

**Alternativas.** Chave independente por tenant guardada junto do backup: facilita sair da instalação, mas guarda a chave ao
lado do cofre e perde tudo se o arquivo se perder; foi a opção que você recusou na clarificação. Prefixo de versão no valor
cifrado: ambíguo com valores antigos (o primeiro byte do nonce é aleatório); a tentativa dupla com autenticação não tem
essa ambiguidade.

## R4. Perfis, super admins e a central

**Decisão.** Um novo pacote `internal/platform` guarda: o registro de tenants, os super admins, os planos e a autorização
de plataforma. Super admins:

- **fixos**: lista `SUPER_ADMIN_EMAILS` (separada por vírgulas) lida a cada subida e reaplicada em `super_admins` com
  `source='env'`; `BOOTSTRAP_ADMIN_EMAIL` entra como o primeiro item se a lista não o contiver (FR-002);
- **cadastrados**: `source='registered'`, criados pela central; não é possível remover um `env` (FR-002b) nem o último.
- Multi-tenant com lista vazia e sem `BOOTSTRAP_ADMIN_EMAIL`: a instalação **recusa subir**.

Login da central: provedor OIDC próprio guardado em `platform.db`, cifrado com a chave `platform`, reaproveitando o código
de `internal/auth` (os tipos de `ConnLogins` e `oidc.go`); o e-mail do login precisa estar em `super_admins`. Enquanto não
há provedor, o `BOOTSTRAP_TOKEN` existente abre a sessão para os super admins fixos e deixa de valer ao ativar o provedor.
Sessões da central ficam em `central_sessions` (`platform.db`), com cookie próprio no host da central.

**Autorização.** Um único ponto: `platform.Authorize(ctx, r) (Capability, error)`:

| Modo | Host | Quem tem `platform.*` |
|---|---|---|
| multi-tenant | central | super admin da `central_sessions` |
| multi-tenant | tenant | ninguém (as rotas nem existem) |
| standalone | único | admin do tenant (é o administrador acumulando o perfil) |

As rotas de operação, fila, limites e IA da plataforma ficam sob `/api/v1/platform/*` e são as mesmas nos dois modos; só o
ponto de montagem e a autorização mudam. As de gestão de tenants ficam sob `/api/v1/central/*` e só existem no
multi-tenant (FR-041c).

**Alternativas.** Dois binários (central e tenant): duplica a imagem e o processo residente, contra o princípio I. Papel
`super_admin` como mais um valor em `users.role`: mistura plataforma e tenant num esquema que é por tenant, e obriga a
central a ter um tenant.

## R5. Limites, planos e admissão

**Decisão.** `internal/tenantlimits` expõe um `Guard` com três pontos de entrada: `AdmitCreate(ctx)`, `AdmitStart(ctx, app)`
e `AdmitServer(ctx)`. Os limites efetivos de um tenant são `plano ⊕ ajustes` (ajustes ganham), carregados de `platform.db`
com cache e invalidação, e sempre combinados com o limite da receita pelo mais restritivo (FR-015).

- **Contagem** (premissa do spec): memória e CPU = soma do que as receitas reservam dos ambientes **ligados** (`Resources`
  já existe em `recipes/service.go`); ambientes ligados = estados `starting`/`running`; criados = apps do tenant; disco =
  última medição de cada app do tenant, ligado ou não (`metrics.Latest`).
- **Corrida** (FR-016): cada admissão roda sob um mutex por tenant e registra uma reserva em memória (app, memória, CPU) até
  o ambiente aparecer como `running` ou falhar; a reserva expira em 5 minutos e é reconciliada com o estado real a cada
  minuto. Dois pedidos simultâneos nunca ultrapassam o limite.
- **Proteção do servidor** (FR-020c): `AdmitServer` consulta a última amostra de memória e disco do servidor (cada 30 s, a
  mesma do coletor) e recusa ligações e criações acima de `SERVER_PROTECT_PERCENT` (padrão 90) para qualquer tenant,
  gerando o alerta da central; nada na fila fica esperando, e nenhum ambiente ligado é desligado.
- **Redução de limite** (FR-018): só afeta as próximas admissões e marca `over_limit` no painel.
- **Alertas** (FR-019a): a tarefa `limites-tenant` compara consumo e limites a cada minuto e emite alertas de 80% e 100%
  uma vez por faixa.
- **Soma dos limites contra a capacidade** (FR-020): calculada ao salvar um limite e a cada hora; aviso na central.

**Limite rígido de 98% do ambiente** (FR-020a/b). O limite de memória do contêiner já é rígido no Docker (o kernel encerra no
100%, sem aviso e sem salvar). O `Guard` ganha o `Watchdog`: uma amostragem de memória de ambientes ligados a cada 10 s
(estatística de contêiner, uma leitura por ambiente; **validar** o custo no porte de 20 ambientes) que, ao ver 98% da
memória por 2 amostras seguidas, ou 98% do disco na medição de disco, pede à fila o desligamento **ordenado** (`ClassStop`,
com a rotina de salvar que o desligamento por TTL já faz), grava `stopped_reason` no ambiente e abre o alerta ao admin do
tenant. O ambiente não religa sozinho (FR-020b): a coluna `stop_reason` impede a retomada automática e a próxima ligação
manual mostra o aviso.

**Alternativas.** Contar só ambientes ligados sem reservas: falha na corrida do último espaço. Cota de disco por
quota de sistema de arquivos (XFS project quota): robusta, mas exige o sistema de arquivos certo; a medição existente já
funciona.

## R6. Fila global justa

**Decisão.** `jobs.Queue` continua em memória (uma instalação, um processo) e ganha o tenant como atributo do trabalho:

- `SubmitFor(tenantID, class, key, fn)`; `Submit` antigo vira `SubmitFor("", ...)` (compatibilidade e testes).
- Em cada classe, a lista de espera deixa de ser uma fila única e vira **uma fila por tenant atendida em rodízio**: ao
  liberar uma vaga, serve-se o próximo tenant da roda que tenha trabalho. Um tenant com 20 pedidos e outro com 1 recebem
  vagas alternadas (SC-004: o segundo espera no máximo uma vaga a mais do que esperaria sozinho).
- Os limites de execução por classe continuam globais (`PROVISION_CONCURRENCY` etc.).
- `CancelTenant(id)` remove os pendentes (suspensão, FR-007) e `Cancel(class,key)` serve à central (FR-021a).
- `Snapshot()` passa a devolver cada trabalho com tenant, classe, estado e posição; a posição que o usuário vê na própria
  ação continua sendo a do seu pedido dentro da fila do seu tenant na roda.

**Alternativas.** Fila persistida em banco: não é necessária, o estado é reconstruído pelo reconciliador de provisionamento
que já existe. Prioridade por plano: fora do escopo; o rodízio simples resolve a justiça pedida.

## R7. Operação global, servidor e consumo agregado

**Decisão.** A central monta a tela de operação juntando, tenant por tenant, a lista de ambientes e a última amostra de
cada um (chamada ao mesmo `ops.List` de hoje, executada no contexto de cada tenant), em paralelo (4) e com cache de 5 s
(SC-005: 3 s para 500 apps e 20 ambientes ligados). Para evitar abrir todos os bancos a cada tela, a `platform.db` guarda um
**resumo por ambiente ligado** (`running_envs`: tenant, app, estado, memória, CPU, disco, última amostra), atualizado pelo
coletor de métricas, e a tela lê só dele. A situação do servidor e o histórico (7 dias, `server_samples`) saem do
`internal/metrics` movido para a plataforma; o `Card` do servidor sai da operação do tenant (US4) e a fila sai do tenant e
vai para a central (US5).

O consumo de IA agregado (R8) e o estado das tarefas (R10) seguem o mesmo padrão: o tenant grava no seu banco e atualiza um
resumo na plataforma.

## R8. Proxy de IA

**Decisão.** Um pacote `internal/aiproxy`, **dentro do processo do Averitor** (sem novo contêiner), com um listener
dedicado em `AI_PROXY_ADDR` (padrão `:8090`), separado da porta do portal. O listener só é alcançável pelas redes dos
ambientes e pela rede do projeto; **não** é exposto ao ingresso. Para o ambiente alcançá-lo, a conexão do Averitor à rede
`averitor-net-{appId}` (hoje sem apelido) passa a declarar o apelido `averitor-ai`; o agente usa
`http://averitor-ai:8090/v1`. Apps de tenants diferentes continuam sem se ver (redes distintas, FR-028a).

Fluxo de uma chamada:

1. O ambiente envia `Authorization: Bearer avt_<tenant>_<segredo>`. O proxy extrai o tenant do prefixo, abre o banco dele e
   procura o `token_hash` em `ai_credentials` (app, chave de IA, ambiente, validade, revogação), com cache de 30 s.
2. Resolve a chave de IA do app: própria (segredo do tenant) ou da plataforma (segredo da plataforma). A chave real só
   existe dentro do processo.
3. Atribui a chamada ao app e à pessoa que detém o ambiente no momento (`workspaces.Lock.Current`, cache de 10 s; sem
   detentor, a pessoa fica vazia e o app continua atribuído).
4. Verifica cota e tetos (R9) **antes** de encaminhar; se estourou, responde 429 com corpo no formato de erro da OpenAI e
   mensagem clara em português (FR-036, FR-037).
5. Encaminha ao endereço da chave (`ai.BaseURL`, já validado no cadastro), trocando o cabeçalho de autorização (Bearer ou
   `api-key` no Azure, como o `aikeys` já distingue) e removendo os cabeçalhos do ambiente.
6. Mede: lê `usage` da resposta; em streaming (SSE) injeta `stream_options.include_usage=true` no corpo da requisição de
   `chat/completions` e lê o bloco final com `usage`; na API Responses lê o evento `response.completed`. Se o provedor não
   devolver o uso, estima por caracteres (≈ 4 por token) e marca `estimated=1`. O SC-007 mede a diferença contra a fatura.
7. Grava `ai_usage_events` no banco do tenant (fila interna em memória, gravação em lote a cada 2 s) e soma no contador do
   mês da plataforma (`ai_usage_monthly`), que alimenta a cota e os tetos sem consulta ao disco a cada chamada.

Como o ambiente nunca tem a chave real, o arquivo `/run/averitor/ai-key` passa a conter a credencial `avt_…` e o
`agentcfg` aponta `baseURL` ao proxy. Os dois pontos que hoje entregam a chave real (`agent_start.go`, `service.go:686`) e
a verificação de compatibilidade (`recipes_check_handlers.go`, do lado do admin, que continua chamando o provedor
direto) são os únicos que mudam. As credenciais têm validade igual à do ambiente ligado e são revogadas ao desligar,
revogar a chave ou revogar o modelo da plataforma do tenant (FR-038).

Disponibilidade (FR-039): o proxy usa o mesmo processo do portal; quando ele cai, o agente recebe erro de conexão. A
mensagem clara vem do próprio agente (erro de rede) e do aviso do Averitor que o ambiente exibe ao detectar a queda do
proxy pela sonda de saúde; a central alerta.

SSRF: o endereço de destino vem só do cadastro da chave (nunca da requisição), e o cadastro já recusa endereços internos
(**validar** a regra existente em `aikeys` e acrescentar a recusa de endereços de loopback e de redes privadas quando a
chave for da plataforma).

**Migração das chaves existentes (FR-040).** As chaves não mudam; as credenciais nascem no próximo início de cada ambiente.
Ambientes já ligados na atualização continuam com a chave real até reiniciarem; um alerta ao admin lista os ambientes
"com chave antiga" e some quando não houver mais nenhum, e o SC-008 é medido depois disso. Reiniciar à força contrariaria o
princípio VI.

**Alternativas.** LiteLLM: tem chaves virtuais e medição prontas, mas exige Postgres e um processo Python residente, contra
os princípios I e VII; o proxy próprio é uma passagem direta, com poucos endpoints. Proxy em contêiner separado: mais isolamento,
mais um processo e mais uma rede a gerenciar sem ganho para o escopo. Medir no ambiente: não é confiável (a pessoa controla
o ambiente).

## R9. Cota de IA do plano, tetos e relatórios

**Decisão.** Dois mecanismos independentes, avaliados pelo proxy antes de cada chamada:

- **Cota da plataforma** (só chaves `origin='platform'`): limite mensal do plano do tenant em tokens e em custo estimado
  (custo = tokens × preço da chave, em micro-unidades de dólar, como os preços já são guardados). 80% gera alerta ao tenant
  e à central; 100% bloqueia até o próximo mês de calendário no fuso da instalação ou até o super admin ampliar a cota
  (ajuste por tenant). Mudar de plano vale na hora e não zera o consumo.
- **Teto do tenant** (`ai_caps` no banco do tenant): por chave, por app ou total, com ação `alert` ou `block`, para chaves
  próprias e da plataforma (FR-037).

Relatórios (FR-034): consultas agrupadas sobre `ai_usage_events` (por app, pessoa, chave, modelo e dia), com exportação em
CSV; a central agrega usando `ai_usage_monthly` e, para detalhe, abre o banco do tenant em modo leitura. Retenção: 12 meses
configuráveis (como a auditoria).

## R10. Tarefas periódicas por tenant

**Decisão.** `scheduler.Register` ganha `RegisterPerTenant(name, interval, fn)`: a cada tick, a tarefa roda para cada
tenant `active` (ou todos, quando a tarefa também serve a tenants suspensos, como o descarte de sessões), com
`orgctx.With(ctx, tenantID)`, timeout, recuperação de pânico e um pool de 2 tenants simultâneos. O resultado vai para
`job_runs` (plataforma). A falha ou lentidão em um tenant não atrasa os outros (FR-044, SC-019): o tenant lento é
interrompido no timeout e a roda segue. No standalone o mesmo adaptador roda para o único tenant.

Tarefas que passam a ser por tenant: sincronização de acesso, saúde do acesso, janelas e TTL, disco, chave de IA, varredura,
retenção de auditoria, backup diário, sincronização de áreas, sessões expiradas. Tarefas que ficam globais (plataforma):
métricas do servidor, imagens dos ambientes, limites e alertas de capacidade, reconciliação de reservas, retenção da
auditoria da central, suspensão de apps pendente e remoção de tenants vencidos.

## R11. Suspensão, reativação, renomeação e remoção

**Suspensão (FR-007, FR-007a).** Em ordem, e idempotente (estados em `platform.db`, como os passos de provisionamento): (1)
estado `suspended` e invalidação do cache de hosts, o que passa o portal a exibir "Ambiente suspenso" e bloqueia a API do
tenant; (2) `CancelTenant` na fila; (3) desligamento dos ambientes ligados pela fila (`ClassStop`); (4) o snapshot do gateway
marca todos os apps do tenant como `suspended`, e o gateway mostra "aplicativo indisponível", **inclusive para apps
públicos**; (5) parada dos apps nos destinos de publicação, em segundo plano e repetida até confirmar. O passo (4) já cumpre o
FR-007a mesmo se o destino estiver fora do ar.

Parar apps no destino: `providers.Publisher` ganha `Stop` e `Start` e a capacidade `Stop bool` em `PublisherCapabilities`; o
Coolify implementa (a API do Coolify tem as ações de iniciar e parar do aplicativo; **validar** os caminhos na documentação
da versão usada e cobrir com o contrato falso de `tests/contract/coolify_mgmt_test.go`). O destino sem a capacidade fica só
com o bloqueio do gateway, como o spec previu.

**Reativação.** Estado `active`, retirada do bloqueio no snapshot e `Start` dos apps no destino; os ambientes de edição não
religam sozinhos (nascem desligados, princípio I).

**Renomeação (FR-010a).** Atualiza o host primário e cria um host `alias` com `expires_at` (30 dias). Requisições `GET`/`HEAD`
ao alias recebem redirecionamento `308` ao host novo; requisições com corpo (webhooks) **não** são redirecionadas, porque
muitos remetentes não seguem redirecionamentos: durante o prazo elas são aceitas no alias, atribuídas ao mesmo tenant e
registradas com aviso. As sessões são encerradas (chave de sessão inalterada, mas as linhas de `sessions` do tenant são
removidas), e o admin é avisado para atualizar os endereços de retorno do login e os webhooks.

**Remoção (FR-008, FR-008a).** O tenant passa a `removing`, que é uma suspensão com contagem regressiva (padrão 30 dias) e
ação "cancelar remoção". Antes de confirmar, a central lista os recursos externos do tenant (repositórios, apps publicados,
conexões) por consulta ao banco dele. Vencido o prazo, a tarefa global apaga `tenants/<id>/`, os diretórios de ambientes
dos apps dele, o resumo na plataforma e libera o slug após o prazo de reserva (30 dias). Recursos externos nunca são tocados.

## R12. Exportação, importação, backup e conversão

**Backup e exportação por tenant (US6).** `backups` passa a gerar, para o tenant, uma cópia consistente do `tenant.db`
(`VACUUM INTO`, sem parar o tenant) além do que já salva dos apps. O pacote de exportação (FR-041h) é um `.tar.gz`:

```text
manifest.json     versão do formato, versão do esquema, tenant (nome, dados da empresa), inventário de segredos, hash
tenant.db         cópia do banco com as colunas cifradas zeradas
```

O **inventário de segredos** é uma tabela no código (`internal/tenantexport/secrets.go`) com as colunas cifradas de cada
tabela (chaves de IA, credenciais de conexões, tokens de Git, chaves de implantação, valores de ambiente secretos); um teste
falha se uma migração acrescentar uma coluna cifrada fora do inventário. A importação só aceita instalação standalone nova
e vazia (sem apps, pessoas nem receitas além das de fábrica), valida versão e hash, cria o tenant, roda as migrações
pendentes e devolve a lista de segredos a recadastrar. Os arquivos de trabalho dos ambientes não vão no pacote: o código
mora nos repositórios Git do cliente (premissa do spec).

**Conversão standalone → multi-tenant (FR-041f).** Fluxo guiado no portal do administrador (e comando de linha equivalente
`averitor convert-to-multi-tenant`), em uma operação atômica sobre a `platform.db`: validar o novo layout (domínio dos
tenants, `slug` livre, login da central funcional por teste de conexão); cópia de segurança do `tenant.db`; gravar o modo
`multi-tenant` em `install_meta`, o host do tenant `<slug>.<TENANT_DOMAIN>` e o super admin (quem executou mais a lista
fixa); invalidar sessões. O modo fica **persistido** em `install_meta`; `AVERITOR_MODE` só vale na primeira subida e, se
conflitar com o gravado, a instalação recusa subir com mensagem clara (impede a volta acidental).

## R13. Sessão de suporte e convite

**Suporte (FR-003a/b).** A central cria `support_sessions` e emite um ticket de uso único (120 s) que o navegador leva ao
host do tenant; o tenant troca o ticket por uma sessão cuja identidade é um usuário virtual `kind='support'` com papel
`admin`, oculto das listas de pessoas. Toda gravação de auditoria nessa sessão leva `via_support=1` e o e-mail do super
admin, e o texto mostrado ao tenant é "Suporte da plataforma (nome)". Expira por inatividade (30 min) e por tempo máximo
(4 h), configuráveis. Em tenant suspenso, a sessão entra, mas `AdmitStart` e as ações de ligar seguem bloqueadas. As
rotas de limite, plano e estado não existem no host do tenant, e a gravação de auditoria nunca expõe operação de apagar.

**Convite (FR-006a).** `tenant_invites` guarda o hash do token, a validade (72 h) e o e-mail. Abrir o link no host do tenant
cria uma sessão restrita (`scope=bootstrap`) que só alcança o cadastro do provedor de login; ao ativar o login, ao usar, ao
expirar ou ao reenviar, o convite deixa de valer. É a mesma ideia do `BOOTSTRAP_TOKEN`, por tenant.

## R14. Interface

A central é a mesma SPA (Lit e Material Web), com um conjunto de rotas `#/central/*` carregadas só no host da central
(Tenants, detalhe do tenant, Planos, Super admins, Operação, IA da plataforma, Auditoria, Alertas, Tarefas, Configurações da
plataforma). No standalone, as páginas Operação, Fila, Limites e IA da plataforma entram no menu do admin; o rótulo "tenant"
não aparece (SC-014). Todo texto passa pelos catálogos `pt-BR` e `en-US`; o teste `i18n_lint` já existente cobre as telas novas;
as telas entram no teste de acessibilidade existente (`accessibility.spec.ts`), conforme o princípio II.

## R15. Emenda da constituição

A spec exige uma emenda antes das tarefas (gate): versão 1.3.0 (MINOR). O texto proposto está em
[plan.md](plan.md#emenda-da-constituição-v130).

## R16. Importar uma instalação standalone existente como tenant (FR-041i)

**Decisão.** Um comando `averitor tenant import-installation --source-data <pasta> [--source-secret-key-file <arquivo>]
--slug <slug>`, executado no contêiner da instalação multi-tenant de destino com a pasta de dados da origem montada
**somente para leitura** (por exemplo, o volume `averitor_data` da origem montado em `/import/<nome>:ro`). A origem nunca é
alterada. Fluxo, todo idempotente e retomável (o tenant parcial fica em `provisioning` e é refeito):

1. **Validar sem gravar**: a pasta tem `averitor.db` (ou `platform.db` + `tenants/<id>/tenant.db`, se a origem já foi
   atualizada); a versão do esquema da origem não é mais nova que a do destino; o `slug` está livre e fora das reservas;
   nenhum id de app da origem existe no destino (ids são ULIDs, então só colide em reimportação); nenhum ambiente da origem
   está ligado (estado `running`/`starting` no banco **e** sem contêiner `averitor-*` ativo, para a cópia das pastas ser
   consistente). Qualquer falha encerra sem alterar o destino.
2. **Copiar o banco**: `VACUUM INTO` a partir de uma conexão **somente leitura** da origem para
   `tenants/<novoId>/tenant.db` do destino (consistente mesmo com o WAL); migrar para o esquema atual.
3. **Reselar os segredos**: se a chave mestra da origem foi informada, abrir cada valor do inventário de segredos
   (`internal/secrets/inventory.go`) com ela e regravar com a chave do novo tenant, **em memória**, sem arquivo
   intermediário; se a chave não abre algum valor, o valor é zerado e entra na lista de recadastro. Sem a chave, todos
   entram na lista.
4. **Copiar as pastas de trabalho**: `workspaces/<appId>` (e `run/<appId>`, quando existir) da origem para o destino,
   preservando permissões e dono (o importador roda como o mesmo usuário do Averitor; **validar** no ambiente real que o
   dono dos arquivos permanece o `WORKSPACE_UID`), e conferir cada app por contagem de arquivos e soma de tamanhos. O
   diretório do destino de cada app é o mesmo caminho relativo; o campo `workspaces.data_path` é conferido e corrigido se a
   origem guardava um caminho absoluto diferente.
5. **Resincronizar com os provedores**: os webhooks de Git e os ganchos de publicação dos apps apontam para o endereço da
   instalação antiga; o importador reexecuta os passos idempotentes de provisionamento que (re)criam esses webhooks com o
   host do novo tenant e lista os que falharam (credencial inválida, provedor fora do ar). Os apps **continuam publicados**
   nos destinos, sem alteração.
6. **Relatório**: segredos a recadastrar, webhooks pendentes, endereços de retorno do login a atualizar (novo subdomínio) e
   o resumo de contagens (pessoas, áreas, receitas, apps, linhas por tabela) comparado com a origem.

A origem permanece intacta e parada: voltar atrás é religá-la e apontar o tráfego de volta (o teste compara o hash do banco
e das pastas antes e depois, SC-020). O comando aceita ser repetido para o mesmo `slug` depois de uma falha.

**Por que lê a pasta de dados e não o pacote.** O pacote de exportação (R12) **nunca** leva segredos, por desenho. Para
evitar o recadastro de dezenas de segredos por tenant, o importador lê o banco direto da origem, onde os segredos estão
cifrados com a chave dela, e os regrava sem que existam em nenhum arquivo intermediário. Como as instalações a juntar estão
no mesmo servidor, a pasta e a chave estão ao alcance do administrador.

**Ordem operacional recomendada para juntar N instalações** (vai para `deploy/README.md`):

1. Atualizar cada instalação para a versão nova, ainda standalone, e validar (a migração da instalação atual é a de R1).
2. Subir uma instalação multi-tenant **nova e vazia** (DNS e certificado curinga prontos), com os volumes das origens
   montados somente para leitura.
3. Por origem: parar os ambientes, rodar `import-installation`, conferir o relatório, atualizar o login e os webhooks
   pendentes, validar com o admin do cliente.
4. Cortar o tráfego para o subdomínio novo e manter a origem **parada** por alguns dias; só depois removê-la.

**Alternativas.** Converter uma das instalações no lugar (R12) e importar as outras nela: concentra o risco numa origem em
produção e muda o host dela de imediato; a instalação nova e vazia deixa todas as origens intactas até o corte. Reutilizar o
pacote de exportação com os segredos cifrados pela chave de origem: grava segredos em arquivo e contraria o SC-016.

## Resultados dos portões da Fase 1 (2026-10-20)

**T002, Coolify (R11).** A especificação OpenAPI atual do Coolify (`openapi.json`, ramo `v4.x`) define
`POST /api/v1/applications/{uuid}/stop` (parâmetro opcional `docker_cleanup`, padrão `true`) e
`POST /api/v1/applications/{uuid}/start` (parâmetros opcionais `force` e `instant_deploy`, padrão `false`); ambos
respondem `200` com `{"message": "… queued."}` (a ação é **assíncrona**), e `401`, `400`, `404` nos erros. O adaptador
atual usa `GET` para `deploy` e `restart` (a versão em uso aceita o estilo antigo). Decisão para `Stop`/`Start`: tentar
`POST` e, em `404` ou `405`, tentar `GET` no mesmo caminho; sem nenhum dos dois, devolver `CodeNotFound` e o adaptador
fica sem a capacidade na prática (o bloqueio do gateway cobre a suspensão). `Stop` envia `docker_cleanup=false`, para a
suspensão não disparar a limpeza de disco do servidor. Como a parada é assíncrona, a confirmação vem do estado do app
(`status` da listagem), e a tarefa `suspensao-apps` repete até ver o app parado. **Não foi possível testar contra o
Coolify real**: a validação final é no servidor de teste (instância isolada).

**T003, rotas de IA do agente (R8).** `renderOpenCode` (`internal/workspaces/agentcfg.go`) escolhe o pacote
`@ai-sdk/openai-compatible` (chamadas `POST {baseURL}/chat/completions`, com streaming) ou, para a OpenAI,
`@ai-sdk/openai` (chamadas `POST {baseURL}/responses`); o Azure usa o `baseURL` com `/openai/v1`. Os modelos vêm fixos na
configuração do agente, então a listagem `GET /models` não é necessária ao agente (o proxy a responde mesmo assim, sem
consultar o provedor). **Pendente de confirmação com o agente real** (registro de requisições em `T106`): chamadas a
`embeddings` e a rotas auxiliares de versão do pacote; qualquer rota fora da lista responde `404` no formato da OpenAI.

**T005, regra de `BaseURL` (R8).** `aikeys.normalize` aceita qualquer URL `http` ou `https` com host: **não recusa
loopback, redes privadas nem endereços de metadados**. Em uma instalação standalone o admin é de confiança (e pode
legitimamente apontar para um modelo interno, como o Ollama na rede local), mas no multi-tenant o admin de um tenant não é
de confiança da plataforma: o proxy de IA e a verificação de chave, que chamam o endereço a partir do plano de controle,
poderiam alcançar serviços internos, inclusive o `docker-proxy`. **Decisão**: no multi-tenant, o proxy e o validador usam
um discador que resolve o nome e **recusa** loopback, redes privadas, link-local, os blocos das redes do Docker e o
endereço de metadados, a menos que o host esteja na lista permitida da plataforma (`platform_settings.ai_allowed_hosts`,
definida só pelo super admin); no standalone o comportamento atual continua. A validação acontece na conexão (e não só
no cadastro), para cobrir nomes que passam a apontar para um endereço interno depois (rebinding de DNS).

**T004, memória (constituição I).** Linha de base antes da mudança, com `tests/memory/rss_test.go` (200 usuários, 500 apps,
varredura em paralelo; Go 1.27.2, aarch64): servidor 36 MB, varredura 40 MB, **total 76 MB** de 512 MB. Registrada em
`docs/release-checklist.md`.

## Pontos em aberto para a implementação (não bloqueiam)

| Item | Como será resolvido |
|---|---|
| Custo e granularidade do watchdog de memória (10 s) no porte de 20 ambientes | medir na fase 3; se passar de 1% de CPU, subir para 20 s |
| Memória com 50 tenants cadastrados e 16 abertos | `tests/memory` ganha o cenário multi-tenant; o teto de `TENANT_DB_OPEN` é o ajuste |
| Caminhos de iniciar e parar apps na API do Coolify da versão em uso | conferir na documentação e no contrato falso |
| Usuário que usa o ambiente no instante da chamada de IA (atribuição por pessoa) | cobrir por teste com a janela aberta e sem detentor |
| Endpoints de IA além de `chat/completions` e `responses` usados pelos agentes | listar pelo log do agente OpenCode e cobrir; o resto devolve 404 do proxy |
| Rotação da chave mestra | fora desta entrega; o formato com tentativa de chaves já a permite |
| Dono e permissões dos arquivos copiados na importação de instalação, e `workspaces.data_path` absoluto | validar no servidor real com uma origem de teste antes de importar as de produção |
| Quais passos de provisionamento recriam webhooks e ganchos de publicação de forma idempotente | levantar em `internal/provisioning` e `internal/pushes` antes de T143 |
