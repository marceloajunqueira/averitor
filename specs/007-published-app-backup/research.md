# Pesquisa (Fase 0): Backup dos apps publicados

Fontes consultadas: código atual (`internal/backups`, `internal/instancebackup`, `internal/offsite`, `internal/runtime/docker`,
`internal/providers`, `internal/publications`, `deploy/compose.coolify.yaml`, `docs/historico-decisoes.md` de 2026-11-04) e a documentação
oficial do Coolify: <https://coolify.io/docs/core/persistent-storage/storage-mounts/overview> e
<https://coolify.io/docs/api/endpoints/applications/list-storages-by-application-uuid>.

Todas as dúvidas do plano estão resolvidas abaixo; o que depende de servidor real está marcado **[validar]** e vira tarefa de validação.

## R1. Como o Averitor lê os volumes do app publicado (mesmo servidor)

- **Decisão**: achar os contêineres do app **no mesmo daemon Docker** que o Averitor já usa (pelo `docker-socket-proxy`), ler os `Mounts` por
  inspeção de contêiner e rodar um contêiner auxiliar efêmero com cada volume montado `:ro`. O destino é identificado pelos rótulos que o
  Coolify põe nos contêineres (`coolify.managed=true`, `coolify.applicationId`, e o UUID do recurso no nome/projeto do contêiner).
- **Por quê**: o Averitor já faz isto para os workspaces (`runHelperWith` em `internal/runtime/docker`); o proxy já permite
  `CONTAINERS`, `POST` e `DELETE`, e montar um volume **nomeado** (ou um diretório) por `Binds` na criação do auxiliar não usa a API
  `/volumes`, que o proxy nega por segurança. Não pede liberar pasta nenhuma ao admin e não amplia o proxy.
- **Efeito colateral útil**: "o app não aparece neste daemon" é exatamente o teste de "Coolify em outro servidor" (R2).
- **Alternativas**: (a) liberar `/var/lib/docker/volumes` no Averitor — exige acesso manual e rompe o isolamento do proxy; (b) liberar
  `VOLUMES=1` no proxy — expõe criar/apagar volumes de qualquer app do servidor; (c) o **backup agendado nativo do Coolify** — descartado
  pelo usuário (não grava no Drive, não tem restauração pelo painel; `docs/historico-decisoes.md`).
- **[validar]** nomes exatos dos rótulos/contêineres do Coolify na versão em uso, para apps de Dockerfile e de compose.

## R2. Destino em outro servidor

- **Decisão**: sem acesso a volumes nesta versão (spec). Se nenhum contêiner do app é achado no daemon local (`providers.ErrNotLocal`), a
  cobertura é `only_env` com motivo `not_found_here` ("o app não foi encontrado neste servidor"); as variáveis continuam sendo copiadas
  pela API do Coolify (que funciona de qualquer lugar). Não há modo "tentar SSH".
- **Por quê**: decisão já tomada com o usuário; um agente no servidor do Coolify (reaproveitando o modelo da spec 005) fica registrado como
  evolução futura, sem quebrar este desenho porque o acesso está atrás de `providers.VolumeSource` (ver [contracts/volume-source.md](contracts/volume-source.md)).
- **Não dá para distinguir** "servidor remoto" de "app ainda não publicado / removido" sem acesso ao outro servidor; por isso há um só
  motivo, com mensagem que cobre os dois casos. Contêiner **parado** mantém seus `Mounts` (a inspeção funciona), então app parado no servidor local segue `full`.

## R3. Variáveis

- **Decisão**: backup = `Publisher.ListEnv` (já devolve valores e `IsSecret`); restauração = espelho: `SyncEnv(set = todas do backup,
  remove = nomes atuais que não estão no backup)`. Antes, `pre-restore` guarda as atuais.
- **Por quê**: contratos já existem e são idempotentes; multilinha/vazio/caracteres especiais são tratados no JSON do `env.json`.
- **Cuidado**: o Coolify pode devolver variáveis derivadas (as `SERVICE_*` e as de compose `is_preview`); o adaptador já filtra o que o
  Averitor gerencia (`listEnvItems`). O backup guarda exatamente o que `ListEnv` devolve, para o espelho ser simétrico. **[validar]**
  com um app real que a restauração não gere deriva no painel de variáveis.

## R4. Formato do arquivo e cifra

- **Decisão**: `apps/<appId>/<yyyymmddThhmmssZ>-<kind>.avpub` (extensão própria, para não ser confundida com `.tar.gz` do workspace),
  conteúdo cifrado em blocos AES-GCM (`internal/instancebackup/crypt.go`, extraído para `internal/backupcrypt`, chave **por tenant** derivada da
  chave mestra por HKDF (`secrets.Keyring`, Princípio VII; no standalone, a chave da instalação; **não** a chave da plataforma que cifra o backup do Averitor)). A restauração obtém a chave pelo `orgID` e um tenant não abre o backup de outro. Interior: tar com `manifest.json` (versão, app, data, volumes: caminho de
  montagem, tipo `volume|bind`, tamanho, sha256 do `.tar`, extensão), `env.json` e `volumes/<n>.tar`.
- **Por quê**: variáveis secretas nunca em claro (FR-006); streaming evita carregar GB na memória; o manifesto permite a conferência de
  integridade (FR-018) e a restauração por **caminho de montagem** (não pelo nome do volume, que muda quando o app é recriado: R9).
- **Alternativas**: cifrar só `env.json` (mais simples, mas dados de negócio dos volumes também são sensíveis); usar `age`/GPG (dependência nova).
- **Segurança do tar**: na restauração, extrair com o auxiliar preservando donos (`--numeric-owner`, como nos workspaces), rejeitar
  entradas com `..` ou caminho absoluto no manifesto e nomes de volume fora de `[A-Za-z0-9._-]`.

## R5. Pastas no destino

- **Decisão**: o `offsite.Store` continua sendo "uma pasta por `appID`"; ganha-se um nível por **seções**: `Scoped(store, "apps", "apps")` e
  `Scoped(store, "workspaces", "workspaces")`, aninhados sob o escopo do tenant. O Drive já encadeia escopos (`base` → `root()`), o S3
  só concatena prefixos e o local concatena caminhos; os três "aninham" sem mudar a interface `Store`.
  - Standalone: `<pasta>/apps/<app>/…`, `<pasta>/workspaces/<app>/…`, `<pasta>/averitor-instance/…` (inalterado).
  - Multi-tenant (destinos externos): `<pasta da central>/<slug>/apps|workspaces/<app>/…`.
  - **Pasta local do servidor**: os IDs de app são únicos na instalação e o `docker.Client` não conhece o tenant, então o layout local é
    `<DataDir>/backups/apps/<app>/` e `<DataDir>/backups/workspaces/<app>/`, sem pasta de tenant (FR-026).
- **Slug e renomeação**: no Drive a pasta do tenant é achada pela propriedade com o **id** (estável) e nomeada com o slug — uma renomeação
  renomeia a pasta (uma chamada). No S3 e no local o caminho é literal: a pasta do tenant é gravada em `tenants.backup_folder` (slug no
  primeiro uso) e **não muda** quando o slug muda, para nunca perder o acesso (spec: edge case do slug). A tela mostra o nome real da pasta.
- **Nomes reservados** (não podem ser `appID`): `apps`, `workspaces`, `averitor-instance`.
- **Alternativas**: mudar `Store` para receber `(section, appID)` (altera Drive/S3/local/fan e todos os testes); prefixar o `appID` com
  `apps/` (quebra a busca por propriedade no Drive).

## R6. Migração do layout dos workspaces (FR-027)

- **Decisão**: migração **idempotente e retomável** feita pelo job diário (antes do primeiro backup do dia) e por comando manual na
  tela: para cada destino, mover `<raiz>/<appId>` → `<raiz>/workspaces/<appId>` (e, no multi-tenant, `<raiz>/<tenantId>/` → `<raiz>/<slug>/workspaces/`).
  - Drive: trocar o pai da pasta (`PATCH` com `addParents`/`removeParents`), sem copiar dados.
  - S3/B2/R2: `CopyObject` no servidor + `DeleteObject` por objeto (novo em `s3.go`; o objeto nunca fica ausente: copia, confere o tamanho, apaga).
  - Local: `os.Rename` (mesmo volume).
  - Durante a migração, `List/Open` leem os dois layouts (novo primeiro), então nada some da tela (FR-027); só depois de listar vazio no antigo a
    migração marca **aquele destino** como concluído: `backup_layout` é um mapa por destino (`padrao` ou o id da conexão) com `v1|v2`, em
    `platform_settings`/`settings`; a leitura dos dois layouts vale por destino ainda em `v1`.
- **Agentes de servidores (spec 005)**: o cliente Docker é o mesmo; a mudança de `LocalBackupDir` (e os scripts `/b/<app>` →
  `/b/workspaces/<app>`) vale também para o agente. O agente atualizado migra a própria pasta local na subida. **Compatibilidade (FR-019)**: o protocolo central↔agente **não muda** (a central só fala com o agente por API e não conhece a pasta local dele); o agente atualizado migra a própria pasta local na subida e um agente antigo segue funcionando com a central nova — sem subir a versão do protocolo, então nenhum agente é recusado (testado em `tests/integration/pubbackup_modes_test.go`). **[validar]** com agente real.
- **Alternativa rejeitada**: só novos backups no layout novo (dois layouts para sempre).

## R7. Limite de volumes e bloqueio de ligar

- **Medição**: auxiliar `du -sk -x` por montagem (prazo de 30 s; falha de medição **não bloqueia**, é registrada: "falha abre"), no ciclo
  de backup e antes de cada ação de ligar. Resultado guardado em `published_backup_state.volumes_bytes/measured_at`; ações repetidas em
  menos de 60 s reaproveitam a última medição.
- **Pontos de bloqueio** (todos já centralizados): `publications/actions.go` (`Deploy`, `Restart`, voltar versão, soltar commit),
  `appenv/service.go` (reinício ao mudar variáveis), `api/hooks_handlers.go` (deploy pelo gancho **do Averitor**) e `tenantlife` (`Start`
  ao retomar um tenant). Interface mínima `pubbackup.Gate.Check(ctx, appID) error` (erro `volume_limit_exceeded` com tamanho, limite e a
  quem pedir). Parar (`Stop`) nunca é bloqueado.
- **Limitação aceita**: o **gancho de deploy nativo do Coolify** (o provedor de Git chama o Coolify direto) não passa pelo Averitor
  (Princípio IV) e continua publicando. O bloqueio, portanto, cobre o que a pessoa faz **pelo Averitor**; o aviso de "acima do limite" também aparece como
  alerta. **[validar]** se vale desligar o deploy automático do app no Coolify enquanto estiver acima do limite (capacidade opcional do
  adaptador); não é pré-requisito desta versão e fica como pergunta ao produto antes de `/speckit-tasks`.
- **Valores**: padrão global `volume_limit_default_bytes` (5 GB; standalone em `settings`, multi em `platform_settings`), exceção por
  tenant `tenants.volume_limit_bytes` (`platform.db`), por app `published_backup_settings.limit_bytes` (banco do tenant). Precedência:
  app > tenant > padrão. Só o super admin da central (ou o admin no standalone) escreve (FR-023). O texto de **contato** da recusa ("peça aumento a …")
  é a configuração `volumeLimitContact` (até 200 caracteres) no mesmo lugar do padrão, editada pelo mesmo perfil.
- **Relação com a 006**: independente de `tenantlimits` (disco do ambiente de edição); aparece junto na Operação da central mas não se soma.

## R8. Agenda, retenção, alertas e concorrência

- **Decisão**: o job `RunDaily` de `backups` chama `pubbackup.RunDaily` logo depois dos workspaces, com a mesma hora e a mesma retenção
  (`BackupRetentionDays`), apps em série por tenant e `PUBLISHED_BACKUP_CONCURRENCY` (padrão 1) entre tenants. Um mapa `busy` por app (como
  `backups.Service.begin/end`) impede dois backups/restaurações do mesmo app. Falha → `alerts` (mesmo tipo de alerta dos backups) e
  `audit`. A retenção apaga só backups `auto` mais velhos que o prazo e **nunca o último bom**; os `pre-restore` locais ficam limitados aos 3 mais recentes por app; o app excluído mantém o externo (como hoje).
  Antes de iniciar, o backup exige espaço livre ≥ 2,2× o tamanho medido dos volumes em `<DataDir>/backups` (tar temporário + arquivo cifrado);
  sem espaço, recusa com `published_backup.no_space` e alerta. O histórico de execuções (`published_backup_runs`, 90 dias) é podado junto.
- **Backup manual**: `POST` na API; roda em segundo plano com o contexto do processo (padrão do `Service.Ctx`).

## R9. Restauração (e destino recriado)

- **Decisão**: sequência com ponto de retorno: (1) recusar se o volume do backup > limite; (2) `pre-restore` (local) do estado atual;
  (3) `Publisher.Stop`; (4) por **caminho de montagem** achar o volume atual do app e extrair o tar para uma pasta temporária **dentro**
  do volume, trocar o conteúdo e remover o temporário (nada é apagado antes de a extração terminar bem); (5) espelhar variáveis;
  (6) `Publisher.Start` (ou `Restart`). App recriado: a pessoa publica de novo (volumes são criados pelo Coolify), e a restauração
  encontra as montagens pelos mesmos caminhos; caminhos sem montagem correspondente são listados antes de confirmar (spec: edge case).
- **Falha no meio**: o estado anterior continua no `pre-restore`; o app fica parado com mensagem e botão "tentar de novo" (ligar de novo é
  bloqueado só pelo limite, não por esta falha).

## R10. Permissões, auditoria e i18n

- **Decisão**: rotas com `g.Admin` (nunca `AppManager`, porque a exceção da spec 002 libera `AppManager` a membros da área e aqui há segredos);
  limites em rotas de `g.SuperAdmin` (central) / `g.Admin` no standalone. Ações `published_backup.{run,restore,delete,toggle}` e
  `volume_limit.set` em `audit`. Textos em `web/src/i18n` (pt-BR e en-US) e `internal/i18n`, validados por `scripts/i18n-lint.mjs`.

## R12. Monitoramento de consumo dos apps publicados (FR-028 a FR-031)

- **É possível**: a infraestrutura já existe para os ambientes de edição (`metrics.Collector` a cada 30 s, no máximo 1 amostra/min em
  `metrics_samples`, `metrics.Latest`, `GET /api/v1/operations` e `/operations/history`, retenção de 7 dias). Para o app publicado basta
  reaproveitar a mesma descoberta de contêineres do R1 e a estatística de contêiner do Docker (`GET /containers/{id}/stats?stream=false`,
  coberta por `CONTAINERS=1` no proxy — é a mesma chamada do `docker.Client.Stats` dos workspaces).
- **Decisão**: capacidade opcional `providers.UsageSource` (irmã de `VolumeSource`; o adaptador Coolify a implementa com os mesmos contêineres):
  `Usage(ctx, app) (State, memBytes, cpuNanos, err)`, somando os contêineres do app (compose pode ter vários). O `Collector` ganha um segundo
  laço "apps publicados" que usa o mesmo cálculo de milésimos de núcleo (`millicores`) e grava `scope='published'` com `workspace_id = appID`.
  Armazenamento **não** é recoletado por tick: usa a medição `du` do R7 (a cada ciclo de backup e antes de ligar), com `measured_at` visível. **Latência**: amostra de no máximo 1/min e CPU em milésimos pede dois
  ticks; por isso o SC-010 é de **2 minutos** (alternativa descartada: `stats` na hora da requisição, que custaria uma chamada por app a cada abertura da tela).
- **Banco**: `metrics_samples.scope` tem `CHECK (scope IN ('server','workspace'))`; a migração `0029` reconstrói a tabela (padrão SQLite:
  cria nova, copia, troca) acrescentando `'published'` — sem perda de amostras. Retenção e poda atuais valem sem mudança.
- **Resposta da Operação**: `GET /api/v1/operations` ganha `publishedApps: []` (aditivo; ausente/vazio sem apps publicados, nada muda para
  quem não tem Coolify). No multi-tenant, é do tenant e sai junto da cota (o tenant continua sem ver o servidor).
- **Sem leitura possível** (`ErrNotLocal`, destino sem a capacidade): `monitoring=unavailable` + motivo; nunca valor antigo exibido como atual
  (o app parado mostra 0 de memória/CPU, como nos workspaces).
- **Faixas e alerta**: 80%/100% do armazenamento contra o limite efetivo (mesmas faixas `band` da cota 006); alerta `published_backup.over_limit` ao cruzar 100%.
- **Custo**: 1 chamada de stats por contêiner e por tick (já medido nos workspaces); sem processo residente. Medir a memória do plano de controle com 50 apps publicados.
- **Fora do escopo**: saúde do servidor Coolify, uptime, limites configurados no Coolify, servidores remotos (mesma decisão do R2).
- **Alternativas**: Sentinel do Coolify (métricas do servidor, não por app, e não exposto de forma estável pela API); cAdvisor/Prometheus (serviço novo, viola o Princípio I).

## R11. Documentação a atualizar na implementação

`docs/requisitos.md`, `docs/manual-de-uso.md`, `docs/integracoes.md`, `deploy/README.md` (variável `PUBLISHED_BACKUP_CONCURRENCY`, layout de
pastas, limitação do proxy), `README.md` e `MEMORY.md`; reescrever a nota "ideia futura" de `docs/historico-decisoes.md` (2026-11-04).
