# Guia de validação: Multi-Tenant com Central de Administração

Roteiro para provar, de ponta a ponta, que a entrega funciona (Cenários 1 a 10). Cada cenário aponta a história do spec, os requisitos e os
critérios que ele valida. Os contratos e o modelo estão em [contracts/](contracts/) e [data-model.md](data-model.md); aqui
só estão os passos e os resultados esperados.

## Pré-requisitos

- Go (versão do `go.mod`), Docker, Node 20 para `web/` e `tests/e2e/`. **O ambiente onde este plano foi escrito não tem o
  toolchain do Go**: rode a validação em uma máquina de desenvolvimento ou no CI.
- Nomes de host sem configurar DNS: `*.localtest.me` resolve para `127.0.0.1`. O portal compara o `Host` sem a porta.
- Provedor de IA falso em memória: já fornecido pelos testes de contrato (`tests/contract`); nenhum serviço externo é
  chamado.

```bash
export SECRET_KEY=$(openssl rand -base64 32)
export DATA_DIR=$(mktemp -d)
export PUBLIC_URL=http://central.localtest.me:8080
export TENANT_DOMAIN=central.localtest.me
export BOOTSTRAP_TOKEN=token-de-teste-1234567890
```

## Testes automatizados (a suíte inteira)

```bash
go test ./...                              # unidade: db roteado, pool, sealer, fila, guard, proxy, snapshot
go test ./tests/contract/...               # contratos: aiproxy, coolify stop/start, gateway v2, tenantexport
go test ./tests/integration/...            # integração: fluxos de tenant e de migração
go test ./tests/memory/... -run Multi      # orçamento de memória com 50 tenants cadastrados, 16 abertos
( cd web && npm test )                     # vitest: páginas, i18n
( cd tests/e2e && npx playwright test )    # cenários reais no navegador (inclui acessibilidade e i18n_lint)
```

## Cenário 1: atualização de uma instalação atual (US8, FR-009, SC-010)

1. Prepare um `DATA_DIR` com um `averitor.db` do release anterior (fixture em `tests/integration/testdata/legacy/`), com
   pessoas, áreas, receitas, apps, uma chave de IA e uma conexão de Git.
2. Suba com a versão nova **sem** `AVERITOR_MODE`.
3. Esperado: sobe em modo `standalone`; `platform.db` e `tenants/<orgId>/tenant.db` existem; `averitor.db.pre-004` guarda o
   original; o login, a lista de pessoas, os apps e as chaves aparecem como antes; as sessões antigas continuam valendo; o
   admin vê servidor e fila no portal; nenhum texto menciona "tenant".
4. Derrube o processo no meio da migração (teste com injeção de falha) e suba de novo: termina sem duplicar e sem perder dados.
5. Confira que as chaves de IA abrem (segredos antigos com a chave mestra) e que a tarefa `reselar-segredos` as reescreve.

## Cenário 2: criar e administrar tenants (US1, FR-002 a FR-009, SC-001)

1. Suba em `AVERITOR_MODE=multi-tenant` com `SUPER_ADMIN_EMAILS=ana@x.com,bia@x.com` (e depois sem a lista: deve recusar).
2. Entre na central (`http://central.localtest.me:8080`) como `ana@x.com` (token de primeiro acesso, depois o login da central).
3. Crie o tenant `acme` com plano e o admin `carlos@acme.com`. Esperado: tenant ativo, convite com validade de 72 h, host
   `acme.central.localtest.me`.
4. Abra o link do convite no host do tenant, cadastre o login do tenant e confirme que o convite deixa de valer.
5. Cadastre um super admin pela central, tente removê-lo (ok) e tente remover `bia@x.com` (recusado: fixo) e o último (recusado).
6. Tente criar `www`, o slug da central e um slug já usado: recusados com explicação.

## Cenário 3: isolamento (US2, US6, FR-003, FR-011, FR-012, FR-028, FR-028a, SC-002, SC-017)

1. Crie `acme` e `beta`, cada um com dados e uma pessoa com o mesmo e-mail nos dois.
2. Esperado: cada subdomínio mostra só os próprios dados e a própria marca; a sessão de `acme` não vale em `beta` nem na
   central (teste com o cookie copiado e com o cookie forjado); um admin de tenant não abre a central (`403` sem listar
   tenants); `acme.central.localtest.me/api/v1/central/tenants` responde `404`.
3. Host desconhecido (`zzz.central.localtest.me`): página neutra, sem dados.
4. Com ambientes ligados nos dois tenants, de dentro de um ambiente não há rota até o outro (redes distintas), e a pasta de
   dados do outro não aparece.
5. Pelo identificador de um app de `beta` na API de `acme`: `404` e registro da tentativa.

## Cenário 4: limites, planos e proteção (US3, FR-014 a FR-020c, SC-003)

1. No tenant `acme`, defina máximo de 2 ambientes ligados e de 3 criados, memória e CPU totais.
2. Ligue 2 e peça o 3º: recusado com `tenant.limit_exceeded` (`limit=running`). Desligue um e ligue de novo: aceito.
3. Dispare 5 pedidos de ligar ao mesmo tempo contra um limite de 2: exatamente 2 são aceitos.
4. Reduza o limite abaixo do uso atual: nada é desligado; novos pedidos recusados; o tenant aparece como "acima do limite".
5. Some limites além da capacidade do servidor: aviso de sobrealocação na central, sem bloquear.
6. Simule memória do servidor em 91% (amostra falsa): ligações de qualquer tenant são recusadas com `server.capacity`,
   sem fila e sem desligar nada; o super admin recebe o alerta.
7. Faça um ambiente de teste consumir 98% da memória do limite (processo de carga): é encerrado de forma ordenada, o editor
   mostra o aviso, o admin do tenant recebe o alerta e o ambiente não religa sozinho (FR-020a e FR-020b).

## Cenário 5: operação global e fila (US4, US5, FR-021 a FR-026, SC-004, SC-005, SC-011)

1. Com ambientes ligados em dois tenants, abra `#/central/operations`: lista com tenant, app, estado, memória, CPU e disco,
   com filtro e ordenação; resumo do servidor com histórico.
2. Abra a operação de um tenant: só os ambientes dele; **sem** o card do servidor e **sem** o de filas.
3. Enfileire 20 pedidos em `acme` e 1 em `beta`: o de `beta` é atendido na vaga seguinte (rodízio), e a central mostra a
   fila com o tenant de cada pedido.
4. Desligue um ambiente pela tela com motivo: registrado nas duas auditorias e o admin do tenant recebe o alerta. Cancele um
   pedido na fila com motivo.
5. Carga: 500 apps e 20 ambientes ligados; a tela global abre em até 3 s.

## Cenário 6: IA, proxy e relatórios (US7, FR-031 a FR-040, SC-007 a SC-009)

1. Cadastre um modelo da plataforma e libere para `acme`; cadastre uma chave própria em `beta`.
2. Ligue um ambiente em cada tenant. Esperado: em nenhum arquivo, variável de ambiente ou configuração do agente aparece a
   chave real (varredura do sistema de arquivos do ambiente e de `docker inspect`); o agente aponta para `averitor-ai:8090`.
3. Gere uso (provedor falso, com e sem `usage`, com e sem streaming). Esperado: o relatório do tenant e o da central mostram
   o consumo por app e pessoa; a soma dos eventos coincide com os totais do provedor falso (SC-007).
4. Cota baixa no plano de `acme`: alerta aos 80%; ao chegar a 100%, a chamada seguinte recebe `429` com mensagem clara e
   **nenhuma** chamada chega ao provedor falso. Ampliar a cota libera.
5. Teto de custo em `beta` (chave própria): alerta e bloqueio no teto; sem cota do plano.
6. Revogue o modelo de `acme`: as chamadas passam a falhar e o admin é avisado. Derrube o proxy: erro de conexão no
   ambiente, alerta `ai_proxy_down`, trabalho do usuário intacto.
7. Atualize uma instalação com chaves já cadastradas: o alerta lista os ambientes "com chave antiga" até reiniciarem.

## Cenário 7: ciclo de vida (US1, US2, FR-007, FR-008, FR-010a, SC-006)

1. Suspenda `acme`: ambientes desligados, pedidos cancelados, apps publicados parados (ou bloqueados no gateway quando o
   destino não tem `Stop`), "aplicativo indisponível" até para apps públicos, "Ambiente suspenso" para o admin. Reative: tudo volta.
2. Renomeie `acme`: o host antigo redireciona `GET` com `308`, aceita webhook por 30 dias com aviso, as sessões caem e o
   admin é avisado do login e dos webhooks.
3. Remova `beta`: resumo dos recursos externos, confirmação digitando o slug, estado `removing` por 30 dias, cancelamento e
   remoção definitiva (dados do Averitor apagados; repositório e app publicado intocados).
4. Falha de migração forçada em um tenant: só ele fica `migration_failed`; os outros seguem; a central alerta.
5. Falha forçada de uma tarefa periódica em um tenant: as dos outros não atrasam mais de um ciclo (SC-019).

## Cenário 8: suporte, backup, exportação e conversão (US6, US8, FR-003a, FR-003b, FR-041f, FR-041h, SC-012, SC-015, SC-016)

1. Abra uma sessão de suporte em `acme`: o super admin tem os poderes de admin; cada ação aparece na auditoria do tenant
   como "Suporte da plataforma (nome)" e na da central; tentativa de alterar limite ou apagar auditoria falha (`404`/sem rota).
2. Faça o backup de `acme` e apague `beta`: `acme` íntegro; restaure em outra pasta: só os dados de `acme`.
3. Exporte `acme` e importe numa instalação standalone nova e vazia: tudo preservado; **0 segredos** no pacote (varredura);
   a lista de segredos a recadastrar aparece. Importar numa instalação com dados: recusado.
4. Em uma instalação standalone com dados, converta para multi-tenant: só quem executou a conversão e a lista fixa são
   super admins; os demais admins seguem como admins do tenant sem a operação global; os dados batem por comparação antes e
   depois; interrompa a conversão no meio: volta ao standalone sem perda.

## Cenário 9: memória e desempenho (constituição I, SC-005)

1. `tests/memory/rss_test.go` com 50 tenants cadastrados e `TENANT_DB_OPEN=16`, sem ambientes ligados e com a carga máxima:
   pico de memória abaixo de **512 MB** e o resultado registrado em `docs/release-checklist.md`.
2. Medir o custo do `Watchdog` com 20 ambientes ligados (alvo: menos de 1% de CPU a cada 10 s).
3. Medir a tela de operação global e o snapshot do gateway com 500 hosts e vários tenants.

## Cenário 10: juntar instalações standalone num multi-tenant (US8, FR-041i, SC-020)

1. Prepare duas instalações standalone de teste (com apps, pessoas, chaves de IA, conexões e pastas de trabalho com
   arquivos ainda sem commit), cada uma com a própria `SECRET_KEY`, e pare os ambientes delas.
2. Suba uma instalação multi-tenant nova e vazia e monte as pastas de dados das origens somente para leitura.
3. Rode `averitor tenant import-installation --dry-run` em cada uma: relata contagens e pré-condições, sem gravar.
4. Importe a primeira **com** a chave da origem e a segunda **sem**. Esperado: a primeira abre todos os segredos (0
   recadastros) e a segunda lista todos para recadastrar; ambas têm pessoas, áreas, receitas, apps, histórico e consumo de IA
   iguais aos da origem; as pastas de trabalho têm a mesma contagem de arquivos e tamanho por app; os webhooks pendentes
   aparecem na lista; o aviso do login com o novo subdomínio aparece.
5. Confira que as origens estão **byte a byte iguais** (hash do banco e das pastas antes e depois) e que religá-las funciona.
6. Casos recusados sem alterar nada: slug em uso, id de app que já existe no destino, ambiente da origem ainda ligado,
   banco de origem com esquema mais novo, pasta ilegível. Interrompa no meio e repita: o tenant não duplica.
7. Abra o editor de um app importado: os arquivos sem commit estão lá, e o agente de IA usa o proxy (sem chave real).

## Critérios de pronto da validação

- Todos os cenários acima passam e a suíte completa passa.
- SC-001 a SC-020 têm ao menos um teste automatizado ou uma medição registrada; os que dependem de ambiente real (SC-007 contra
  a fatura do provedor, SC-005 no porte de referência) ficam registrados no `docs/release-checklist.md` com data e resultado.
- Nenhum texto de interface fora do catálogo de idiomas (`i18n_lint`) e nenhuma credencial em log ou código.
