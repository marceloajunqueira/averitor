# Quickstart: validar servidor por tenant, cotas e operação na central

Pré-requisitos: uma central multi-tenant (`AVERITOR_MODE=multi-tenant`) com pelo menos dois tenants (`growth`, `benati`), o servidor local e **um servidor
remoto** ativo (cadastrado como na 005, com `AGENT_TOKEN`), e um super admin logado. Contratos: [central-api.md](contracts/central-api.md),
[agent-api.md](contracts/agent-api.md); dados: [data-model.md](data-model.md).

## Automático (a cada mudança)

```bash
export PATH=$PATH:/home/averitor/.local/go/bin GOPATH=/home/averitor/.local/gopath
export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.bareRepository GIT_CONFIG_VALUE_0=all
go build ./... && go vet ./... && go test ./internal/... ./cmd/... ./tests/contract ./tests/integration
cd web && npm test && npm run build && npm run i18n-lint
cd ../tests/e2e && npx playwright test          # menu lateral, Operação, lista, mover tenant, acessibilidade
cd ../.. && go test ./tests/memory -run "Hosts|Quota|TenantMove" -v     # orçamento de memória (SC-010)
```

## Manual, com servidores reais

1. **Compatibilidade** (FR-080, SC-008). Atualizar uma central existente. Esperado: nenhuma ação obrigatória; os tenants continuam funcionando; o servidor
   de cada um é o local; o menu da central agora é lateral; nenhuma cota aplicada; instalação standalone idêntica à anterior.
2. **Menu lateral** (US6). Abrir a central em tela larga e estreita; percorrer Tenants, Operação, Servidores, Super admins, Auditoria e Login só com o teclado;
   conferir tema claro e escuro e o mesmo padrão do menu dos tenants.
3. **Servidor do tenant na criação** (US1). Criar o tenant `teste` escolhendo o servidor remoto; criar dois apps e ligá-los. Esperado: ambos rodam **no remoto**,
   mesmo que o local tenha mais folga; com só o local cadastrado o formulário não pergunta o servidor.
4. **Sem capacidade** (FR-003). Encher o servidor do tenant até o limite de segurança; ligar outro ambiente. Esperado: recusa com a mensagem de capacidade, alerta
   ao super admin, nada em outro servidor.
5. **Cota** (US2). Definir `maxRunning=2`; ligar 2 e tentar o 3º (recusa com o limite, o uso e o máximo); desligar um e ligar de novo (aceito). Repetir para memória,
   CPU, disco e apps criados. Disparar **vários pedidos de ligação ao mesmo tempo** (script ou várias abas): o limite nunca é ultrapassado. Reduzir um limite
   abaixo do uso: nada desliga, o tenant aparece "acima do limite". Conferir os alertas em 80% e 100% (admin do tenant e super admin) e o aviso de sobrealocação.
6. **Medidores** (US4). Abrir a lista de tenants: memória, CPU e disco somados por tenant, ambientes ligados/criados e servidor; cor e texto em 80%/100%; "sem
   limite" nos tenants sem cota; abertura < 2 s (anotar com 20 tenants, SC-004).
7. **Operação da central** (US3). Ver um card por servidor (memória, CPU, disco, reservado, ligados) com histórico de 24 h, a lista de tenants com consumo e, ao abrir um
   tenant, seus ambientes; ordenar por memória; desligar um ambiente com motivo (o admin do tenant recebe o alerta e as duas auditorias registram). Atualiza sozinho a cada 30 s.
8. **Operação do tenant** (US5). Como admin de um tenant: só os ambientes dele e o card de cota (usado/limite/disponível); **nenhum** card, nome ou dado de servidor.
   Em um standalone: o card do servidor continua.
9. **Mover o tenant** (US1). `teste` com 2 apps, 1 ligado, backups existentes: pedir a movimentação para o local. Conferir o resumo (ambientes, disco, ligados, posição),
   confirmar. Esperado: o ambiente ligado desliga com o trabalho salvo; durante a cópia, ligar, criar, suspender e remover são recusados com "em manutenção"; a cópia
   conferida leva **pastas e backups**; ao fim todos os ambientes ficam **desligados** e abrem sob demanda no destino; os backups aparecem na lista do app. Só depois de
   "Apagar a cópia antiga" a origem perde as pastas e os backups.
10. **Falha e cancelamento** (SC-002). Repetir e **cancelar** no meio, e depois derrubar o agente de destino no meio: o tenant continua no servidor de origem, com tudo
    intacto, e volta a funcionar; nada do destino fica ativo (a recuperação limpa as cópias soltas).
11. **Fila** (FR-009a). Pedir duas movimentações juntas: a segunda mostra posição 1 e só começa quando a primeira termina; cancelar na fila funciona.
12. **Servidor perdido** (FR-010). Declarar perdido o servidor de um tenant; atribuí-lo a outro servidor; recriar os ambientes vazios a partir do Git.
13. **Esvaziar** (FR-011). Marcar um servidor com tenants como "esvaziando": os tenants dele continuam criando e ligando; novos tenants e destinos de mover não o escolhem;
    remover o servidor é recusado enquanto houver tenant vinculado.
14. **Origem do agente** (US7). No servidor remoto, definir `AGENT_ALLOW_CIDR` com a origem da central: "Testar conexão" passa. Chamar o agente de outra origem com o token
    certo (`curl`): `403 origin_forbidden`. Definir um valor errado de propósito: o teste diz "origem não autorizada". Sem a variável, tudo como antes.
15. **Desempenho e memória** (SC-004, SC-010). Anotar o tempo da lista com 50 tenants e a memória do Averitor com 20 tenants e 11 servidores; registrar no `MEMORY.md`.
16. **Colocação mista** (FR-015). Num tenant de teste com um ambiente em cada servidor (ligar um deles no outro servidor antes da atualização), conferir que a página do tenant marca
    o ambiente "fora do servidor do tenant", que ele continua funcionando onde está e que mover o tenant copia cada ambiente a partir de onde ele está e os deixa todos no destino.
