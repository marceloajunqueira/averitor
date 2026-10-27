---

description: "Lista de tarefas do Averitor: Hosts de Ambientes"
---

# Tasks: Hosts de Ambientes

**Input**: documentos de design em `/specs/005-workspace-hosts/`

**Prerequisites**: plan.md, spec.md, research.md, data-model.md, contracts/, quickstart.md

**Tests**: a spec não pede TDD, mas a constituição exige testes de integração para as etapas e adaptadores, e o plano lista
como propriedades obrigatórias: comportamento idêntico ao de hoje sem hosts remotos, reserva sem corrida, isolamento entre
tenants, nenhuma perda de arquivo, credenciais nunca expostas e memória da central com 10 hosts. Os testes ("Test")
vêm **antes** da implementação da história (devem falhar primeiro).

**Organization**: tarefas por user story, em ordem de prioridade: US1, US2 e US3 (P1, o MVP), US4, US5 e US6 (P2), US7 (P3).
Todas dependem fortemente da Fase 2 (abstração de runtime e agente). Numeração das histórias: US1 Cadastrar host; US2
Colocação; US3 Falha de host; US4 Operação global; US5 Reserva por tenant; US6 Backups; US7 Esvaziar, mover e perder.

**Ambiente**: Go em `/home/averitor/.local/go/bin` (`export PATH=$PATH:/home/averitor/.local/go/bin
GOPATH=/home/averitor/.local/gopath`); sem gcc, portanto sem `-race`. `tests/integration` precisa de
`GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.bareRepository GIT_CONFIG_VALUE_0=all`. Toda tarefa de código termina com
`go build ./...`, `go vet ./...` e os testes da área; as de front-end, com `npm run build`, `npm test` e `npm run i18n-lint`
em `web/` e o Playwright de `tests/e2e/` quando houver cenário. Validação com dois servidores reais é manual (quickstart).

## Format: `[ID] [P?] [Story] Description`

- **[P]**: pode rodar em paralelo (arquivos diferentes, sem dependência de tarefas incompletas)
- **[Story]**: US1 a US7 conforme spec.md
- Caminhos exatos nas descrições; restrições do `data-model.md` citadas literalmente

## Path Conventions

Repositório único (ver plan.md): `cmd/`, `internal/`, `web/`, `deploy/`, `tests/`, `docs/`. Pacotes novos:
`internal/wshosts` (registro, colocação, saúde, mover), `internal/agent` (servidor do agente) e `internal/agentclient`
(cliente do agente).

---

## Phase 1: Setup e portões (Gates)

**Purpose**: validações que podem mudar o desenho, antes de escrever código

- [X] T001 Rodar a linha de base: `go build ./...`, `go vet ./...`, `go test ./...` (com `GIT_CONFIG_*` para `tests/integration`) e `cd web && npm test`; anotar os resultados em `specs/005-workspace-hosts/research.md` (seção "Linha de base") para comparar no fim (SC-006)
- [X] T002 Portão: ler `internal/provisioning/steps.go` (função `environment`) e `internal/workspaces/service.go` (`start`) e registrar em `research.md` ("Pontos em aberto") (a) que hoje a pasta de dados e a conferência da imagem são feitas **na criação do app**, antes de existir host escolhido, e que passam a acontecer no **primeiro start** (FR-006); (b) se o primeiro start de um app com repositório já existente clona sozinho (necessário ao "perdido", FR-014a); se não clonar, registrar a tarefa extra
- [X] T003 [P] Portão: ler `internal/aiproxy` (autenticação da credencial) e registrar em `research.md` como a credencial inválida é respondida hoje, para deixar 401 uniforme e limitar falhas por origem (R7); listar os arquivos a mudar
- [ ] T004 [P] Portão (manual, documentar o resultado em `research.md`): confirmar, num Coolify de teste, que o Traefik repassa WebSocket e *streaming* longo sem *buffering* por um domínio de aplicativo, para o *reverse proxy* do agente e para `export`/`import` (R6, R7)
- [X] T005 [P] Adicionar a configuração opcional `AI_PROXY_PUBLIC_URL` (URL HTTPS do proxy de IA da central, usada no comando de instalação dos hosts, R7) em `internal/config/config.go`, com validação de URL `https`, teste em `internal/config/config_test.go` e documentação em `specs/004-multi-tenant-central/contracts/configuration.md`; e as variáveis opcionais `HOSTS_HEALTH_INTERVAL` (30s), `HOSTS_FAIL_THRESHOLD` (3), `HOSTS_RECONCILE_INTERVAL` (5m), `HOSTS_WORKERS` (8), todas com padrão e nenhuma obrigatória, lidas em `internal/config/config.go` e repassadas ao `wshosts` (testes de padrão e de valores inválidos)
- [X] T006 Criar os pacotes vazios com `doc.go` em `internal/wshosts/`, `internal/agent/` e `internal/agentclient/`, descrevendo o papel de cada um (plan.md)

**Checkpoint**: os portões T002 a T004 estão respondidos; mudanças de desenho decorrentes foram refletidas em plan.md/research.md.

---

## Phase 2: Fundamentos (bloqueiam todas as histórias)

**Purpose**: dados, abstração de runtime por host, agente e cliente. **Regra de ouro**: ao fim da fase, sem nenhum host
remoto, o Averitor se comporta exatamente como hoje (FR-004, FR-025) e a suíte existente passa sem alteração de comportamento.

### Dados e alertas

- [X] T007 Test: em `internal/platformdb/` (teste de migração no padrão de `legacy_test.go`/`platformdb.go`), verificar que a migração `0005_workspace_hosts.sql` aplica sobre um `platform.db` existente sem perder dados e que uma imagem anterior a ignora (R10)
- [X] T008 Criar `internal/platformdb/migrations/0005_workspace_hosts.sql` com as tabelas de `data-model.md`: `workspace_hosts` (PK `id`; `kind` `local|remote`; `name` único; `address`; `secret_enc`; `state` `available|disabled|draining|lost`; `mem_limit_pct`, `disk_limit_pct` com CHECK de **50 a 99**; `lost_reason`, `lost_at`; `unreachable_since` NULL; `last_error`; versões; capacidades; imagem; datas), `host_placements` (PK composta `tenant_id, app_id`; `host_id` FK; `mem_bytes`; `disk_bytes`; `running`; `pending_since`; `state` `placed|moving|lost`; índice em `host_id`), `host_tenant_rules` (`mode` `allow|exclusive`) e `host_moves` (`state` `copying|verifying|awaiting_cleanup|done|failed|canceled`; `copied_bytes`; índice único parcial: um movimento ativo por ambiente em `copying|verifying`); e **recriar `platform_alerts`** para o CHECK de `kind` aceitar também `host_unavailable`, `host_capacity`, `host_no_capacity`, `host_image`, `host_incompatible` (cópia da tabela, SQLite)
- [X] T009 [P] Criar `internal/platform/alerts.go`: `PlatformAlerts` com `Create` (deduplicando por `kind` + `params` não lidos nas últimas 24 h) e `List`/`MarkRead`, sobre `platform_alerts` (hoje a tabela existe sem código que a use) com teste em `internal/platform/alerts_test.go`; este alerta é o "alerta aos super admins" de FR-013, FR-018 e FR-008
- [X] T010 [P] Criar `internal/wshosts/store.go`: acesso ao `platform.db` (CRUD de hosts, colocações, regras e movimentos), o host `local` criado sob demanda (`kind='local'`, sem credenciais, `mem_limit_pct`/`disk_limit_pct` com o padrão de `SERVER_PROTECT_PERCENT` (**90**, já existente em `config.ServerProtectPercent`; a checagem de 2 GiB livres do servidor local, `minHostFreeBytes`, continua valendo à parte)) e a derivação do estado exibido (`lost` > `unreachable_since` ≠ NULL → indisponível > `draining` > `disabled` > disponível), com testes em `internal/wshosts/store_test.go` cobrindo as transições manuais de `data-model.md` (perdido é irreversível; remoção só sem colocações)

### Runtime local sem mudar comportamento

- [X] T011 Test: em `internal/runtime/docker/` e `internal/workspaces/`, testes que fixam o comportamento atual a preservar: permissões 0700/0644 de `run/{app}`, limpeza ao parar, caminho das montagens e cache npm por área (`mounts_test` novo e `client_test.go`)
- [X] T012 Em `internal/runtime/docker/client.go`, acrescentar `File{Name string, Data []byte, Mode os.FileMode, ContainerPath string}` e `StartSpec.Files`; `Start` grava os arquivos em `run/{app}` e cria as montagens somente leitura (o que `workspaces.PrepareMounts` faz hoje); `Stop` apaga `run/{app}`; trocar `StartSpec.Caches` por referências `{Kind, Key}` resolvidas dentro do `Start` com `EnsureCacheDir` (cada host tem o seu cache)
- [X] T013 Em `internal/workspaces/mounts.go`, `PrepareMounts` passa a devolver `[]docker.File` (sem gravar nada) e `CleanupRunDir`/`RunDirs`/`LocalRunDir`/`HostRunDir` deixam de ser usados fora do pacote `docker`; ajustar `internal/workspaces/service.go` (trecho de `EnsureCacheDir` ~linha 764) e os testes afetados (só as assinaturas mudam; as expectativas de comportamento não)
- [X] T014 [P] Em `internal/runtime/docker/backup.go`, acrescentar `ListBackups`, `StatBackup`, `RemoveBackup` e `RemoveAllBackups` (a lógica de `os.ReadDir`/`os.Stat`/`os.Remove` que hoje está em `internal/backups/backups.go` linhas 187–366), mantendo `LocalBackupDir` apenas interno; teste em `internal/runtime/docker/`
- [X] T015 [P] Em `internal/runtime/docker/`, criar `status.go` com `Status(ctx)`: versão do Docker, arquitetura, memória total e disponível, tamanho e espaço livre do sistema de arquivos de `DataDir`, o **ID do Docker Engine** (`docker info`), imagem do ambiente presente (ref e digest) e uso de memória por ambiente (reusa `Stats`); teste com cliente falso
- [X] T016 Criar `internal/wshosts/runtime.go` com a interface `HostRuntime` (métodos de R3: `Start`, `Stop`, `ExecOutput`, `PrepareWorkdir`, `EnsureDataDir`, `OpenTTY`, `Stats`, `DiskUsage`, `Reconcile`, `Attach`, `RefreshImage`, `CheckImage`, `Ping`, `Status`, `RemoveDataDir`, backups, `Transport`) e o `Resolver` (`For(ctx, tenantID, appID)`, `ForHost(id)`, `Local()`, `HasRemote(ctx)` = existe host remoto cadastrado); `docker.Client` a implementa para o local; sem linha de colocação o `Resolver` devolve o local (R10); erro `HostUnavailableError` (com `DockerUnavailable()`) em `internal/wshosts/errors.go`
- [X] T017 Em `internal/workspaces/service.go` (e `checkout.go`, `localenv.go`, `previewport.go`, `actions.go`, `agentaudit.go`, `ready.go`), trocar o uso direto de `s.Runtime` por `s.runtimeFor(ctx, app)` via `Resolver`; manter a interface `Runtime` atual; sem host remoto o resultado é idêntico (testes existentes de `internal/workspaces` passam sem edição de expectativas)
- [X] T018 [P] Em `internal/proxy/proxy.go` e `internal/proxy/preview.go`, trocar `Addr func(appID) string` por `Transport func(ctx, appID) (http.RoundTripper, host string)` (e o mesmo para WebSocket); em `internal/workspaces/actions.go` (`previewAddr`, `portOpen`) usar o mesmo transporte; no local, o `net.Dialer` de hoje; ajustar os testes de `internal/proxy`
- [X] T019 [P] Em `internal/scheduler/disk_job.go` (`Measure`), `internal/metrics/collector.go` (`Stats`), `internal/imageupdate/imageupdate.go` (`Runtime`), `internal/provisioning/steps.go` (`Runtime`) e `cmd/averitor/main.go` (`OpenTTY`, linhas ~259, ~313, ~338), receber o runtime resolvido por app em vez do cliente único; erro `HostUnavailableError` é pulado e contado, sem falhar o job inteiro (R5)
- [X] T020 Em `internal/provisioning/steps.go` (`environment`): **com somente o servidor local ativo** (`Resolver.HasRemote` falso e local aceitando ambientes) manter `CheckImage` e `EnsureDataDir` na criação do app, exatamente como hoje (mesmas mensagens e motivos `docker_unavailable`/`image_unavailable`); **quando há host remoto cadastrado ou o local está desativado**, adiar as duas para o primeiro `start` em `internal/workspaces/service.go` (idempotente, mesmos motivos), porque o host só é escolhido nele (FR-006); o retorno `{image, memoryMB, cpus, diskMB}` não muda; testes novos para os dois ramos em `internal/provisioning/`, sem alterar os existentes
- [X] T021 Checkpoint de regressão: `go build ./...`, `go vet ./...` e a suíte completa (`go test ./...` com `GIT_CONFIG_*`) passam sem host remoto e sem mudança de expectativa (inclusive o provisionamento, que mantém o comportamento atual sem host remoto); comparar com a linha de base de T001

### Agente e cliente

- [X] T022 Test: em `tests/contract/agent_runtime_test.go`, suíte de contrato que roda as **mesmas** verificações de `HostRuntime` no `docker.Client` local (com Docker falso) e no `agentclient.Client` falando com um agente real em `httptest` (TLS de teste), cobrindo status, containers, start/stop, exec, prepare, stats, disk, backups, export/import e a recusa de ids/nomes inválidos
- [X] T023 Criar `internal/agent/server.go`: servidor HTTP do agente com as rotas de `contracts/agent-api.md`, usando um `docker.Client` local; autenticação por `Authorization: Bearer` com comparação em tempo constante, limite de tentativas falhas por origem (429), corpo máximo de **1 MiB** (exceto `import`), prazo por rota, validação de ids por `idPattern` (`^[a-z0-9]{8,64}$`) e de nomes de backup por `backupNameRe`; **nenhuma** rota de passagem ao Docker; erros JSON `{code, message}` sem segredos
- [X] T024 [P] Criar `internal/agent/webproxy.go`: *reverse proxy* `ANY /v1/apps/{id}/web/{porta}/...` (HTTP e WebSocket, *hijack*) até `averitor-ws-{id}:{porta}`, só para a porta do editor (`docker.EditorPort`) e as de prévia declaradas no `start`; qualquer outra porta ou nome devolve 403; e `GET /v1/apps/{id}/tty` com *upgrade* e `POST .../tty/resize` sobre `docker.Client.OpenTTY`; teste em `internal/agent/webproxy_test.go` com contêiner falso (porta recusada, WebSocket fim a fim)
- [X] T025 [P] Criar `internal/agent/files.go`: `GET /v1/apps/{id}/export` (tar em *streaming* com manifesto final: arquivos, bytes, sha256), `PUT /v1/apps/{id}/import?files=&bytes=&sha256=` (extrai numa pasta de preparo, confere contagem e tamanho, só então renomeia; recusa se o destino existe e não está vazio; sem armazenar na memória), `DELETE /v1/apps/{id}/data` e as rotas de backup (`GET/POST /backups`, `POST /backups/{name}/restore`, `DELETE /backups/{name}`, `DELETE /backups`); testes em `internal/agent/files_test.go` incluindo interrupção no meio (nada fica no destino)
- [X] T026 [P] Criar `internal/agent/aiforward.go`: o agente se conecta (`Attach`/`connectSelf`) à rede de cada ambiente com o apelido `averitor-ai` e atende `:8090` como *forwarder* HTTP para `AI_UPSTREAM` (URL HTTPS do proxy de IA da central), repassando só `Authorization` e o corpo, sem registrar a credencial; `POST /v1/apps/{id}/attach` após reiniciar o agente; teste com upstream falso
- [X] T027 Criar `cmd/averitor/agent.go` e o despacho do subcomando `averitor agent` em `cmd/averitor/main.go`: lê `AGENT_LISTEN` (porta interna), `AGENT_TOKEN`, `AI_UPSTREAM`, `DOCKER_HOST`, `DATA_DIR`, `WORKSPACE_IMAGE` (e `AGENT_IMAGE_PREFIX` opcional restringindo imagens); falha ao subir sem `AGENT_TOKEN`; **não** abre bancos nem carrega o restante do Averitor (agente com menos de **50 MB** residentes)
- [X] T028 Criar `internal/agentclient/client.go`: `Client` HTTPS com token que implementa `HostRuntime` (todas as rotas do contrato), `Transport(appID)` para o editor/prévia (HTTP e WebSocket pelo `/web/{porta}`), `OpenTTY` por WebSocket, `Transport` com no máximo 2 conexões ociosas, prazos por chamada, erro `HostUnavailableError` em falha de rede/5xx, mensagens de erro sem token e sem URL com credencial; testes em `internal/agentclient/client_test.go` e a suíte de T022 passando
- [X] T029 [P] Criar `deploy/compose.agent.yaml` (agente + `docker-socket-proxy` com as permissões mínimas que o Averitor já usa, volume `/data`, `expose:` sem `ports:`, `AGENT_TOKEN`, `AI_UPSTREAM`, `WORKSPACE_IMAGE`, sem `${VAR}` em labels) e confirmar que o `Dockerfile` existente já serve ao subcomando `agent` (mesma imagem)

**Checkpoint**: sem hosts, tudo como antes; o agente e o cliente passam na suíte de contrato; nada ainda usa host remoto.

---

## Phase 3: User Story 1 - Cadastrar um host e vê-lo pronto para receber ambientes (P1) 🎯 MVP

**Goal**: o super admin cadastra um servidor, testa a conexão e o vê "disponível" com memória e disco, sem reiniciar o Averitor.

**Independent Test**: com um agente de teste, cadastrar, rodar o teste de conexão e ver "disponível" com memória e disco; derrubar o agente e ver o motivo.

- [X] T030 [US1] Test: em `internal/wshosts/service_test.go`, cadastro e teste de conexão: nome único; endereço duplicado e servidor local cadastrado como remoto são **recusados** (inclusive o mesmo servidor cadastrado por outro endereço: mesmo ID do Docker Engine no `status`); host nasce `disabled`; só ativa depois de teste com sucesso; falha no teste mantém inativo; arquitetura diferente é acusada; **a API e os erros nunca contêm o token** (FR-003)
- [X] T031 [P] [US1] Test: em `tests/integration/hosts_api_test.go`, as rotas `GET/POST /api/v1/platform/hosts`, `GET/PATCH /hosts/{id}`, `POST /hosts/{id}/test`, `PUT /hosts/{id}/state`, `DELETE /hosts/{id}` e `POST /hosts/{id}/credentials` (contracts/platform-api.md): 403 para admin de tenant (FR-010), auditoria `host.*` sem credenciais, remoção recusada com ambientes (`host.has_environments`), `mem_limit_pct`/`disk_limit_pct` fora de **50–99** recusados
- [X] T032 [US1] Criar `internal/wshosts/service.go`: `Create` (gera token de 32 bytes, cifra com o `secrets.Keyring` da plataforma em `secret_enc`, normaliza e valida a URL HTTPS, devolve o comando de instalação **uma única vez** com `AI_UPSTREAM` = `AI_PROXY_PUBLIC_URL`), `Update`, `Test` (compara o ID do Docker Engine com o do servidor local e dos hosts cadastrados e recusa duplicado; chama `status` no agente: Docker, arquitetura, memória total, disco livre, imagem presente, `apiVersion`, permissões; "acesso só com as permissões necessárias" verificado pelo agente que informa a lista de rotas disponíveis), `SetState`, `Delete`, `RotateCredentials`; o host `local` aceita só limites e ativação (FR-004); cliente do agente por host em cache com troca ao mudar credencial
- [X] T033 [US1] Criar `internal/api/hosts_handlers.go` com as rotas de `contracts/platform-api.md` (hosts, teste, estado, credenciais, imagem), protegidas por `g.Platform`, auditadas como `host.*` na auditoria da central (`internal/platform/audit.go`), com os códigos de erro `host.*` e mensagens i18n em `internal/i18n/` (pt-BR e en-US); montar em `cmd/averitor/main.go` e `cmd/averitor/central.go` junto de `PlatformOpsAPI`, nos modos standalone (admin da instalação) e multi-tenant (super admin)
- [ ] T034 [US1] Em `internal/wshosts/service.go`, FR-025: a tela e as rotas só aparecem para quem tem host remoto cadastrado **ou** abre "Servidores" (rota dedicada); instalação atual sem host remoto não vê nada novo; teste em `tests/integration/legacy_upgrade_test.go` (extensão) provando que atualizar não pede host e não muda ambientes
- [X] T035 [US1] Alertas da central: `GET /api/v1/platform/alerts` e `POST /api/v1/platform/alerts/{id}/read` em `internal/api/hosts_handlers.go` sobre `PlatformAlerts` (T009), e a lista mínima de alertas na tela de Servidores (`web/src/central/CentralHostsPage.ts`, `web/src/pages/HostsPage.ts`), para os alertas de FR-008, FR-013 e FR-018 já serem vistos no MVP; teste em `tests/integration/hosts_api_test.go`; i18n
- [X] T036 [P] [US1] Front-end: `web/src/central/CentralHostsPage.ts` (central) e `web/src/pages/HostsPage.ts` (standalone, dentro da operação do admin), com lista, "Adicionar servidor" (nome, URL HTTPS do agente, limites), exibição única do comando/token, "Testar conexão" com o resultado item a item, "Ativar", editar e remover; registrar rota e navegação (`web/src/central/CentralApp.ts`, `web/src/router.ts`, `web/src/pages/lazy.ts`) visíveis só para quem opera a plataforma (`canOperatePlatform(me)`); textos em `web/src/i18n/` (pt-BR e en-US) e `npm run i18n-lint`
- [X] T037 [US1] Test e2e: em `tests/e2e/hosts.spec.ts`, cadastro, teste de conexão com sucesso e com falha (host sem imagem, arquitetura errada) e ativação, com a API simulada; o token aparece uma vez e some ao recarregar

**Checkpoint**: um host remoto pode ser cadastrado, testado e ativado; ainda não recebe ambientes.

---

## Phase 4: User Story 2 - Os ambientes nascem no host com folga, sem as pessoas notarem (P1) 🎯 MVP

**Goal**: o primeiro start escolhe o host pela folga de reserva; o editor, o terminal, a prévia, a IA e o Git funcionam igual em qualquer host.

**Independent Test**: com dois hosts, abrir ambientes até um encher e ver os seguintes no outro; rodar editor → terminal → prévia → IA → publicar em um ambiente de cada host.

- [X] T038 [US2] Test: em `internal/wshosts/placement_test.go`, a escolha (R4): reserva de memória = base + Σ reservas ligadas + nova ≤ limite% × memória física, **nunca** acima da memória física; disco por limites dos ambientes colocados; desconto do que não é ambiente no host local; maior folga com desempate estável; uso real acima do limite também recusa; host desativado/indisponível/em esvaziamento/sem versão compatível não entra; ambiente já colocado volta sempre ao mesmo host e, se ele está indisponível, **recusa** sem trocar de host; ambientes existentes sem linha de colocação entram na soma após o *backfill*; **concorrência**: 50 `Place` simultâneos num host com folga para 10 colocam exatamente 10 (transação)
- [X] T039 [US2] Criar `internal/wshosts/placement.go`: `Place(ctx, tenantID, appID, memBytes, diskBytes, image)` numa transação `BEGIN IMMEDIATE` que soma reservas, aplica as regras de R4/FR-007/FR-007a e grava a reserva pendente (`pending_since`); `Confirm` ao fim do start (`running=1`), `Release` em falha, `Stopped` ao desligar; ausência de linha = servidor local, preenchida de forma preguiçosa no primeiro start; `Backfill(ctx)` que cria a linha de colocação dos ambientes já existentes (host `local`, limites efetivos atuais, `running` pelo estado) na subida e na reconciliação, para a reserva do local incluir o que já roda (FR-004); reservas pendentes órfãs (sem contêiner por mais de 2 ciclos) são limpas pelo reconciliador (T051)
- [X] T040 [US2] Em `internal/workspaces/service.go` (`start`), chamar `Place` com os limites **efetivos** do ambiente (receita com o override por app de `apps.memory_mb`/`apps.disk_mb`), resolver o runtime do host escolhido, garantir `EnsureDataDir`/imagem (T020) e `Confirm`/`Release`; ao parar, expirar por TTL ou apagar o app, atualizar/remover a colocação; a checagem `HostMemory` atual passa a valer só para o host local dentro de `Place`
- [X] T041 [US2] Imagem ausente (FR-007b, R9): no `start`, se o host escolhido não tem a imagem, chamar `RefreshImage` nele antes de criar o contêiner e expor o estado "preparando o servidor" (mesmo caminho da mensagem de início lento atual, chave i18n nova, sem nome de servidor); falha de download libera a reserva, tenta o próximo candidato e cria o alerta `host_image` (T009)
- [X] T042 [US2] Sem capacidade (FR-008): quando nenhum host serve, o start devolve `ErrCapacityFull` com o texto atual (sem nomes de host, FR-010), cria o alerta `host_no_capacity` e **não altera nada**; test em `internal/workspaces/` e `tests/integration/hosts_placement_test.go`
- [X] T043 [P] [US2] Em `internal/proxy/proxy.go` e `internal/workspaces/actions.go`, usar o transporte do host do app em todos os caminhos de editor, janelas, bloqueio de quem edita, terminal e prévia (FR-011); teste em `tests/integration/hosts_remote_flow_test.go`: com um agente real em `httptest` (Docker falso), abrir o editor, o terminal e a prévia de um ambiente remoto e ver o mesmo resultado do local
- [X] T044 [P] [US2] IA e Git no remoto (FR-011): em `internal/workspaces/service.go` e `internal/aiproxy/delivery.go`, a URL e a credencial entregues ao ambiente remoto são as mesmas do local (`http://averitor-ai:8090/v1`); o agente encaminha ao `AI_UPSTREAM`; teste em `tests/integration/hosts_ai_test.go` com proxy de IA falso: a chave real **nunca** chega ao agente nem ao ambiente; as credenciais de Git e o desligamento por inatividade funcionam no remoto
- [ ] T045 [US2] SC-003: parametrizar as suítes de aceitação existentes do fluxo editor → terminal → prévia → IA → publicação (`tests/integration/` e `tests/e2e/`) para rodar também com um ambiente num agente remoto em `httptest`, com a mesma verificação nos dois hosts e a checagem de que nenhuma resposta de pessoa menciona servidores
- [X] T046 [US2] Proxy de IA com endpoint público (R7, T003): em `internal/aiproxy/`, resposta 401 uniforme para credencial inválida e limitação de falhas de autenticação por origem; teste em `internal/aiproxy/` e documentar o domínio no `deploy/README.md`
- [ ] T047 [US2] Isolamento (FR-012): teste em `tests/integration/hosts_isolation_test.go` com dois tenants no mesmo agente: um ambiente não alcança a rede, o `averitor-ai` de outro, nem o agente; uma rede por app, o agente só conecta a si próprio; e a recusa de portas e ids fora da lista em `/web/`
- [X] T048 [US2] Servidor local desativável (FR-004, story 2): `PUT /hosts/local/state` com `disabled` impede novas colocações no local, os ambientes já nele seguem até desligarem e ele não pode ser removido; teste em `tests/integration/hosts_placement_test.go`
- [ ] T049 [US2] Test e2e: em `tests/e2e/`, a pessoa abre um app e o editor abre sem mencionar servidores (nenhum nome de host em nenhuma resposta de `/api/v1/` de pessoa ou admin de tenant, FR-010)

**Checkpoint**: ambientes nascem no host certo; um ambiente remoto se comporta como o local.

---

## Phase 5: User Story 3 - Um host fora do ar não derruba os outros (P1) 🎯 MVP

**Goal**: queda de host contida: estado indisponível em até 2 minutos, ambientes dele "indisponíveis", dados intactos, volta sozinho.

**Independent Test**: com dois hosts, parar o agente de um; o outro segue; os ambientes do caído aparecem "indisponível"; religar e ver tudo de volta.

- [X] T050 [US3] Test: em `internal/wshosts/health_test.go` (relógio injetável), 3 falhas seguidas (a cada 30 s) → `unreachable_since` e alerta `host_unavailable` em **menos de 2 minutos**; primeira resposta boa → disponível e reconciliação; recuo exponencial até 2 min **somente depois** de marcado indisponível (as 3 primeiras tentativas seguem a cada 30 s, para cumprir os 2 min); pool de até 8 hosts com prazo de 5 s por host; `apiVersion` fora da faixa → sem colocações novas e alerta `host_incompatible`, ambientes ligados seguem e `status`/`containers`/`stop` ainda são tentados
- [X] T051 [US3] Criar `internal/wshosts/health.go` e `internal/wshosts/reconcile.go`: job único de plataforma `hosts.health` (30 s, `hosts.workers` 8, `hosts.fail_threshold` 3) chamando `GET /v1/status`, atualizando capacidades e versões, e reconciliação a cada **5 min** e na recuperação, comparando `GET /v1/containers` (rótulos `averitor.app`/`averitor.org`) com `host_placements` e o estado do ambiente por tenant (`orgctx`); corrige o estado ligado/parado **no registro**, alerta contêiner desconhecido e **nunca remove nem recria** nada; não roda para host indisponível ou perdido; executa o *backfill* de T039; limpa reservas órfãs (T039)
- [X] T052 [US3] Registrar o job em `cmd/averitor/main.go` e `cmd/averitor/central.go` (padrão de `internal/scheduler/gateway_job.go`, fora de `per()` porque é da plataforma) e a reconciliação inicial por host na subida, em paralelo e com prazo, sem atrasar o boot da central (FR-015, FR-016); o servidor local continua reconciliando como hoje
- [X] T053 [US3] Estado do ambiente em host indisponível (FR-014): na leitura do app/ambiente (`internal/workspaces/service.go`, DTO em `internal/api/`), mostrar **indisponível** (não parado nem removido) com mensagem i18n sem nome de host; `Open`/`start` de ambiente em host indisponível recusa com `host.unavailable` e **nunca** coloca em outro host; ligar de novo ao voltar; e nas telas da pessoa (`web/src/pages/MyAppsPage.ts`, `AppsPage.ts`, `EditorFramePage.ts`) com o estado e a mensagem, sem nome de host; testes vitest e e2e em `tests/e2e/`; i18n pt-BR/en-US
- [X] T054 [P] [US3] Rede cai com ambiente **ligado** (edge case): o desligamento por inatividade e o TTL só são decididos quando a central volta a enxergar o host (em `internal/workspaces/service.go` `Sweep`); teste que o ambiente não é desligado nem marcado parado durante a indisponibilidade
- [X] T055 [P] [US3] Contenção (FR-016): testes em `tests/integration/hosts_failure_test.go` — com o agente A parado, o painel, o login, o proxy de IA, o gateway e os ambientes do host B respondem em tempo normal; os jobs de disco, métricas, imagem e backup pulam A e concluem os de B sem falhar a rodada; religar A reconcilia sem desligar o que está certo
- [ ] T056 [US3] Reinício do host e da central (SC-005): teste em `tests/integration/hosts_restart_test.go` — host reinicia: ambientes aparecem parados e religam no mesmo host com arquivos intactos; a central reinicia no meio de uma colocação: a reserva pendente é refeita ou liberada sem deixar ambiente "sem dono"; pasta do ambiente ilegível: erro e alerta, nada recriado em outro host
- [X] T057 [US3] Alertas de limite (FR-018): `host_capacity` quando um host chega ao limite de segurança por **reserva ou uso real** (memória ou disco), sem nunca desligar ambiente ligado; teste em `internal/wshosts/`

**Checkpoint (MVP)**: US1 a US3 entregam hosts remotos com colocação segura e falha contida. Validar com o quickstart (passos 1–6, 11–12 parciais).

---

## Phase 6: User Story 4 - Ver e operar os servidores na operação global (P2)

**Goal**: uma tela com cada host, capacidade, reserva, uso, ambientes e estado; desligar um ambiente de qualquer host.

**Independent Test**: com dois hosts, conferir que os números batem e desligar um ambiente remoto com motivo (aviso ao admin do tenant e auditoria).

- [ ] T058 [US4] Test: em `tests/integration/platform_ops_hosts_test.go`, `GET /platform/hosts` mostra memória e disco **totais, reservados e usados**, limite %, estado/motivo/desde, versões, imagem e a lista de ambientes (tenant, app, ligado) com os mesmos filtros e ordenações de `/platform/environments`; `GET /platform/environments` ganha `hostId`/`hostName` só nessa rota; `POST .../stop` de ambiente remoto com motivo avisa o admin do tenant e audita
- [ ] T059 [US4] Em `internal/api/platform_ops_handlers.go`, `server()` passa a descrever o servidor local como um host da lista, `collect()` acrescenta o host de cada ambiente a partir de `host_placements`, e `stop` usa o runtime do host do ambiente; manter o formato atual para quem não tem host remoto
- [ ] T060 [US4] Em `internal/wshosts/`, agregação de uso por host a partir do último `status` e de `host_placements` (reservado = Σ `mem_bytes` com `running=1` ou pendente; reservado de disco = Σ `disk_bytes` de `placed|moving`) com cache de 15 s, sem chamar os hosts a cada requisição
- [ ] T061 [P] [US4] Front-end: estender `web/src/central/CentralHostsPage.ts` e `web/src/pages/HostsPage.ts` com colunas de memória/disco (total, reservado, usado, limite), estado com motivo e desde quando, imagem/versão, lista de ambientes e "Desligar" com motivo; a ação "Atualizar imagem" por host (`POST /hosts/{id}/image/update`) e o resumo de alertas de host (a rota e a lista de alertas vêm da tarefa de alertas da US1); `npm run i18n-lint`
- [ ] T062 [US4] Test e2e: em `tests/e2e/hosts.spec.ts`, a lista com dois hosts, filtro por tenant e o desligamento com motivo

---

## Phase 7: User Story 5 - Reservar servidores para um tenant (P2)

**Goal**: restringir um tenant a hosts e marcar hosts exclusivos.

**Independent Test**: restringir um tenant a um host e ligar vários ambientes: todos vão para ele, mesmo havendo outro mais vazio; sem folga nele, "sem capacidade".

- [X] T063 [US5] Test: em `internal/wshosts/rules_test.go` e `tests/integration/hosts_rules_test.go`, `allow` (tenant só usa os hosts `allow`) e `exclusive` (host só aceita os tenants indicados); a regra vale só para colocações **novas**; ambientes já fora da regra continuam onde estão e aparecem marcados; sem folga no host permitido → `host.no_capacity`
- [X] T064 [US5] Criar `internal/wshosts/rules.go` (consulta e gravação de `host_tenant_rules`, lista de ambientes fora da regra) e integrar em `placement.go` (filtro de candidatos antes da folga)
- [X] T065 [US5] Rotas `GET/PUT /api/v1/platform/tenants/{tenantId}/hosts` em `internal/api/hosts_handlers.go` (contrato), auditoria `host.rules`; exibição em `web/src/central/CentralTenantPage.ts` (seleção de hosts, marca de exclusivo no host em `CentralHostsPage.ts`, lista de ambientes fora da regra) com i18n e e2e em `tests/e2e/hosts.spec.ts`

---

## Phase 8: User Story 6 - Backups em todos os hosts (P2)

**Goal**: backup manual, diário e restauração no host de cada ambiente; a falha de um host não impede os outros; suspensão e remoção de tenant valem em todos os hosts.

**Independent Test**: com ambientes em dois hosts, rodar o backup diário derrubando um host na rodada: o outro conclui e o do caído é retomado na rodada seguinte, com alerta.

- [X] T066 [US6] Test: em `internal/backups/backups_test.go` e `tests/integration/hosts_backups_test.go`, listar, criar, restaurar e apagar backup num ambiente remoto com a mesma lista, retenção e telas; restauração exige ambiente desligado; um host indisponível devolve erro claro sem travar a lista dos outros
- [X] T067 [US6] Em `internal/backups/backups.go`, trocar `Runtime` único por um resolvedor por app e as chamadas `os.*` por `ListBackups`/`StatBackup`/`RemoveBackup`/`RemoveAllBackups` do runtime do host (T014); em `cmd/averitor/main.go` ajustar a montagem
- [X] T068 [US6] Backup diário e retenção: iterar tenants e ambientes como hoje, **pulando** o host indisponível com **um** alerta por host e por rodada e retomando na rodada seguinte; a falha de um host não impede os demais (FR-022); teste de rodada com um agente caído
- [X] T069 [US6] Em `internal/tenantlife/tenantlife.go` (`removeData`, suspensão, reativação), valer para os ambientes de **todos os hosts**: suspender desliga em cada host; a remoção definitiva apaga pastas e backups (`RemoveDataDir`, `RemoveAllBackups`) no host de cada ambiente; host indisponível adia a remoção do que ficou lá com estado visível; host perdido é ignorado (FR-023); teste em `internal/tenantlife/tenantlife_test.go`
- [X] T070 [P] [US6] FR-024 (limites por tenant somam todos os hosts): confirmar em `internal/workspaces/service.go` que a contagem de ambientes ligados por tenant que já existe usa `host_placements`/estado em **todos** os hosts; teste com ambientes em dois hosts; os limites de plano (spec 004, T092–T104) quando existirem usarão a mesma contagem (anotar em `research.md`)

---

## Phase 9: User Story 7 - Esvaziar um host, mover ambientes e declarar perdido (P3)

**Goal**: esvaziar para manutenção, mover ambientes desligados com cópia conferida e declarar um host perdido.

**Independent Test**: mover um ambiente parado entre hosts comparando contagem e tamanho; interromper no meio e ver o original intacto; declarar um host perdido e recriar um app vazio em outro host a partir do Git.

- [ ] T071 [US7] Test: em `internal/wshosts/move_test.go` e `tests/integration/hosts_move_test.go`, o movimento: cópia conferida (contagem de arquivos e bytes) antes da troca; a origem só é apagada após **confirmação explícita**; falha, cancelamento ou reinício da central no meio apaga o preparo no destino e deixa o ambiente **intacto** no original (`failed`, recomeça do zero); recusa para ambiente ligado, destino sem espaço, destino sem imagem e ambiente com backup ou restauração em andamento (`host.move_refused`); um movimento ativo por ambiente; progresso em bytes *(spec 006: os backups também são copiados e conferidos)*
- [X] T072 [US7] Criar `internal/wshosts/move.go`: máquina de estados de `host_moves` com `export` na origem → `import` no destino em *streaming* pela central (sem armazenar), progresso (`copied_bytes`), cancelamento, troca da colocação numa transação, `awaiting_cleanup`, confirmação que chama `DELETE /v1/apps/{id}/data` na origem; os backups ficam no host de origem enquanto existirem e o diário passa a ser criado no novo host (R6); recuperação na subida da central (movimentos `copying`/`verifying` viram `failed` e limpam o preparo) *(spec 006: a cópia agora inclui os backups, `kind=backups`; no multi-tenant a unidade passa a ser o tenant)*
- [X] T073 [US7] Esvaziamento (FR-001, FR-005): estado `draining` (não recebe ambientes novos; a tela lista o que falta desligar ou mover; nada é movido sozinho) e desativação de host com ambientes ligados sem derrubar nada; rotas `POST /environments/{tenantId}/{appId}/move`, `.../move/confirm-cleanup`, `.../move/cancel` em `internal/api/hosts_handlers.go` com auditoria `host.move.*`
- [X] T074 [US7] Host perdido (FR-014a, R6): `POST /hosts/{id}/lost` com `confirm` igual ao nome do host e **motivo** obrigatório; ambientes passam a `lost` (registro e auditoria mantidos, nada recriado sozinho); a pedido do admin do tenant (`POST /api/v1/apps/{id}/recreate`, contrato em `platform-api.md`, sem nomes de host, rota em `internal/api/apps_handlers.go`) ou do super admin, o ambiente é recriado **vazio** em outro host clonando de novo o repositório da empresa, com o aviso do que se perde (o que não foi enviado ao Git e o estado do editor); remoção do host só após não restar ambiente; testes em `tests/integration/hosts_lost_test.go` (inclui o resultado do portão T002)
- [X] T075 [P] [US7] Front-end: ação "Esvaziar" e a lista do que falta, botão "Mover" no ambiente com destino, progresso, cancelar e confirmar a limpeza (`web/src/central/CentralHostsPage.ts`, `web/src/pages/HostsPage.ts`), diálogo "Declarar perdido" (nome + motivo) e a ação de recriar no app do tenant com o aviso; i18n e e2e em `tests/e2e/hosts.spec.ts`

---

## Phase 10: Polish e itens transversais

- [X] T076 [P] Desempenho (FR-027, SC-007 do spec): em `tests/memory/`, teste que cadastra **10** agentes falsos com a central sem ambientes ligados e a carga máxima já medida da versão, e mede a memória do Averitor (**menos de 512 MB**) e o custo por rodada de verificação; confirmar que o 11º host é aceito (sem limite imposto) e que o custo cresce de forma proporcional ao número de hosts; medir o agente (**menos de 50 MB**) e **registrar os números no `MEMORY.md`** (a constituição exige o orçamento medido e registrado antes de cada entrega)
- [X] T077 [P] Segurança do agente: testes em `internal/agent/` de injeção de ids e nomes (`../`, maiúsculas, tamanhos), token ausente/errado (401 uniforme e 429 após falhas), corpo grande, rota inexistente, e que logs e auditoria não contêm token, credenciais do ambiente nem `Authorization`; revisar por `grep` que nenhum `slog`/erro imprime `secret_enc` ou o token
- [X] T078 [P] Acessibilidade e tema escuro (constituição: WCAG 2.1 AA, Material Design escuro): incluir as telas novas (Servidores na central e na operação, mover, esvaziar, declarar perdido, regras por tenant, recriar ambiente) em `tests/e2e/accessibility.spec.ts`, corrigir as lacunas encontradas (foco, rótulos, contraste, teclado) e conferir o tema escuro
- [X] T079 [P] Documentação: `deploy/README.md` (preparo de um host: Docker, `deploy/compose.agent.yaml`, domínio HTTPS do agente no Coolify, domínio do proxy de IA da central em Domains → porta 8090, recomendação de restringir o domínio do agente ao IP da central no Traefik, atualização do agente, limites conhecidos, recuperação de host perdido e cópia externa de backups a cargo do operador — FR-026); `docs/requisitos.md`, `docs/manual-de-uso.md` (tela Servidores) e `docs/integracoes.md` (agente e proxy de IA por HTTPS); `README.md`; `docs/roteiro-multi-tenant.md`
- [X] T080 [P] Atualizar `MEMORY.md` (decisões da spec 005, variáveis `AGENT_*`, `AI_PROXY_PUBLIC_URL`, pendências) e condensar o histórico antigo em `docs/historico-decisoes.md` se passar de ~6 KB
- [X] T081 Revisão do código novo e dos pontos de contato com `workspaces`, `backups`, `proxy`, `tenantlife` e `scheduler` (agente de revisão), corrigindo achados
- [X] T082 Rodar a suíte completa: `go build ./...`, `go vet ./...`, `go test ./...` (com `GIT_CONFIG_*`), `cd web && npm test && npm run build && npm run i18n-lint` e `cd tests/e2e && npx playwright test`; comparar com a linha de base de T001 (SC-006: nenhuma mudança de comportamento sem host remoto)
- [ ] T083 Validação manual com duas VPS seguindo `quickstart.md` (passos 1–12) anotando os tempos de SC-001 (cadastro, meta menos de 10 min) e SC-012 (recriar após host perdido, meta menos de 5 min) e a capacidade de SC-008 (pelo menos 90% mais ambientes ligados com um host igual ao local); registrar o que **não** foi possível testar em `MEMORY.md`; confirmar com o usuário antes de pedir a publicação

---

## Dependencies & Execution Order

- **Fase 1** → **Fase 2** (bloqueia tudo) → **US1** → **US2** → **US3** (MVP, em ordem: US2 precisa do cadastro de US1; US3 precisa dos hosts em uso).
- **US4** depende de US1 e US3 (estado e uso); **US5** depende de US2 (colocação); **US6** depende de Fase 2 (T014, T016) e US3 (host indisponível); **US7** depende de US2, US3 e US6 (backups).
- Dentro da Fase 2: T007–T010 (dados) ∥ T011–T015 (runtime local); T016 depende de T014/T015; T017–T020 dependem de T016; T021 fecha o bloco; T022–T029 (agente/cliente) dependem de T012–T016 e podem andar em paralelo a T017–T020.
- Dentro de cada história: teste → serviço/domínio → API → front-end → e2e.

### Paralelismo (exemplos)

- Fase 1: T003, T004 e T005 em paralelo após T001.
- Fase 2: T009, T010, T014 e T015 em paralelo; T024, T025, T026 e T029 em paralelo depois de T023.
- US2: T043, T044 e T047 em paralelo depois de T040.
- Polish: T076 a T080 em paralelo.

## Implementation Strategy

1. **MVP = Fases 1 e 2 + US1, US2 e US3**: com isso já é possível usar o servidor da central e acrescentar hosts conforme a demanda, com falha contida. Parar e validar (quickstart passos 1–6 e 12) antes de seguir.
2. Depois, na ordem: **US4** (visibilidade, para decidir quando acrescentar servidor), **US6** (backups em todos os hosts, antes de colocar trabalho real em hosts remotos), **US5** (reserva por tenant) e **US7** (mover/perder).
3. Recomendação de publicação: não colocar ambientes reais em host remoto antes de US6 e do teste de queda (T055/T056) passarem.
4. Cada fase termina com a suíte da área verde e commit local; a publicação é feita por você em "Publicar alterações".
