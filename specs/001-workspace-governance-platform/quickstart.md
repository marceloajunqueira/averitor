# Quickstart de Validação: Averitor

Guia de validação ponta a ponta, que prova os fluxos da spec. Não contém código de implementação. Contratos:
[contracts/](contracts/). Modelo de dados: [data-model.md](data-model.md).

## Pré-requisitos

- Um host Docker Linux (amd64 ou arm64), com o `docker-socket-proxy` restrito a contêineres/redes/exec.
- Gitea (organização de teste) e Coolify acessíveis em endereços configuráveis; um app OAuth/OIDC no Gitea.
- Um endpoint compatível com a API OpenAI e uma chave (pode ser um servidor falso para os testes automáticos).
- Um domínio curinga para os apps, protegido pela infraestrutura de publicação (hoje, o túnel do Cloudflare).
- Variáveis de instalação: `AVERITOR_SECRET_KEY`, `AVERITOR_BOOTSTRAP_ADMIN_EMAIL`, `AVERITOR_PUBLIC_URL`, endereço do OIDC.

## Subir

1. Construir a imagem do Averitor e a imagem `averitor-workspace`.
2. Subir o Averitor com o diretório `/data` e o socket restrito (ver `deploy/compose.coolify.yaml`).
3. Entrar como o e-mail do primeiro admin. Esperado: tela completa do admin com o nome e o logotipo do Averitor.

## Cenários de validação

Cada cenário lista o que provar (referência à spec).

1. **Configurar o básico (admin)**: cadastrar as integrações (Gitea ou GitHub App, Coolify com o sufixo de domínio, provedor de login com os domínios) e as chaves de IA; definir os tempos, domínios
   de e-mail, TTL, carência, inatividade da janela e máximo de ambientes ligados; criar a marca. Esperado: os testes de
   conexão passam; segredos aparecem mascarados (FR-011, FR-024).
2. **Área e Receita**: criar a área `financeiro` e a Receita padrão (AGENTS.md, estrutura inicial, política de aprovação
   segura); disponibilizar a Receita à área. Esperado: a organização e a equipe são criadas no Gitea só quando o primeiro
   app é criado (FR-015b).
3. **Criar app (admin)**: informar nome, área e Receita, sem digitar a área. Esperado: etapas visíveis e concluídas;
   repositório com arquivos iniciais; aplicação e domínio `nome.sufixo` criados no Coolify; primeiro deploy iniciado;
   ambiente **desligado (Em pausa)**; em até 5 minutos (SC-001, FR-001, FR-034).
4. **Repetir e falhar**: repetir a criação com o mesmo nome (esperado: `app.name_taken` antes de qualquer etapa); derrubar
   o Coolify durante a criação e usar "Tentar de novo" (esperado: retoma da etapa que falhou, sem duplicar) (SC-004).
5. **Primeiro login sem área**: entrar com uma conta nova do domínio autorizado. Esperado: tela "Nenhuma área de
   trabalho"; conta de outro domínio é recusada (FR-014a, FR-014b).
6. **Abrir como user**: adicionar o usuário à área e abrir o ambiente. Esperado: mensagem "Acordando seu ambiente", editor
   em português com o Zoo Code configurado, AGENTS.md presente e imutável (tentar alterar como usuário e como IA falha),
   nenhuma chave visível (FR-010, FR-026, FR-011).
7. **Bloqueio e carência**: com o editor aberto por uma pessoa, uma segunda vê "Em uso por Fulano". Fechar a janela:
   durante 5 minutos só a mesma pessoa reabre; depois, outra pessoa consegue (FR-026a, FR-026b).
8. **Takeover e terminal**: o admin assume o editor; o user vê "O administrador assumiu este ambiente" e não perde nada. Abrir
   o terminal como admin com outro user no editor. Esperado: o terminal não usa o bloqueio; user sem `terminal_enabled` não
   vê o terminal (FR-026g).
9. **Publicar por push**: pedir uma alteração à IA e salvar. Esperado: autoria do commit é da pessoa real; o push dispara o
   webhook; o resultado da publicação aparece na lista do user (FR-006a, FR-016).
10. **TTL e persistência**: fechar todas as janelas e esperar o TTL. Esperado: contêiner e rede removidos (em até 2 min do fim do
    TTL), app publicado continua no ar; reabrir devolve a mesma tela (arquivos, abas, conversa) em até 60 s; reiniciar o
    servidor e repetir (SC-006, SC-014, FR-026d).
11. **Janela esquecida**: manter a aba aberta e parada além do limite de inatividade. Esperado: janela tratada como
    fechada, bloqueio liberado após a carência, TTL iniciado (FR-026h).
12. **Capacidade**: ligar o máximo de ambientes e tentar abrir mais um. Esperado: mensagem "Sem capacidade no momento" e
    alerta no painel do admin; nenhum ambiente é pausado automaticamente (FR-026f).
13. **Segredo exposto**: commitar um segredo falso em um app. Esperado: alerta de gravidade alta no painel do admin em
    minutos (webhook) e sempre em até 24 h (SC-010).
14. **Governança de dados**: excluir área com apps (bloqueado), excluir Receita em uso (bloqueado), excluir app (só admin,
    com confirmação e escolha de manter repositório/publicação) (FR-028, FR-028a, FR-009a).
15. **Publicação desacoplada**: parar o Averitor. Esperado: os apps publicados continuam funcionando; só os ambientes de
    edição ficam indisponíveis (FR-034b, FR-034c, SC-013).
16. **Idioma, marca e acessibilidade**: alterar a marca e ver a tela do user refletir em menos de 1 minuto; rodar Playwright +
    axe-core nas telas (WCAG 2.1 AA) e a verificação de textos fora do catálogo (SC-008, SC-012, FR-024c).
17. **Orçamento de memória**: semear 200 usuários e 500 apps e medir o RSS do processo do Averitor sem ambientes ligados.
    Esperado: menos de 512 MB, incluindo a coleta de métricas (SC-005, FR-030b).
18. **Isolamento e disco**: a partir do contêiner de um app (ou de um contêiner qualquer na rede do servidor), tentar alcançar o
    editor e o terminal de outro app. Esperado: falha de conexão; encher o disco de um app acima do limite da Receita
    gera o alerta `disk_limit` e bloqueia novo start (SC-011, FR-019, FR-007).
19. **Só TCP**: colocar o Averitor atrás de um proxy reverso que só encaminha TCP (sem UDP). Esperado: login, editor (com
    WebSocket) e terminal funcionam (FR-033).

## Automação e cobertura (estado da implementação)

Comandos: `go test -race ./cmd/... ./internal/... ./tests/...` (Go) e, em `web/`, `npm run build && npx vitest run &&
node scripts/i18n-lint.mjs`. Testes com Docker real exigem `AVERITOR_TEST_DOCKER=1`; os de Playwright rodam em
`tests/e2e` (`npm ci && npx playwright test`).

| # | Cenário | Verificação automatizada | Só manual / ambiente real |
|---|---------|--------------------------|---------------------------|
| 1 | Configurar o básico | `internal/settings`, `internal/connections` (testes de unidade), `tests/contract` (falha/credencial inválida) | conexões reais Gitea/Coolify/IA |
| 2 | Área e Receita | `tests/integration/recipes_test.go`, `internal/areas` | criação da organização no Gitea real |
| 3 | Criar app | `provisioning_test.go` (etapas em ordem, ambiente em pausa), `tests/contract/*` | prazo de 5 min com Coolify real |
| 4 | Repetir e falhar | `provisioning_test.go` (retomada sem duplicar, nome repetido), contratos de repetição/falha | derrubar o Coolify de verdade |
| 5 | Primeiro login sem área | `login_test.go`, `web/tests` (tela "Nenhuma área") | provedor OIDC real |
| 6 | Abrir como user | `lock_test.go`, `internal/workspaces` (mounts, AGENTS.md somente leitura) | editor, Zoo Code e imagem do ambiente (`workspace-image/`), tentativa de alterar AGENTS.md |
| 7 | Bloqueio e carência | `lock_test.go`, `proxy_test.go` | uso com duas pessoas no navegador |
| 8 | Takeover e terminal | `lock_test.go`, `terminal_test.go` | aviso na tela do user (Playwright: `tests/e2e/open_workspace.spec.ts`) |
| 9 | Publicar por push | `hooks_test.go`, `scan_test.go` (webhook assinado) | autoria do commit no editor real; deploy no GitHub depende do destino (ver `docs/providers.md`) |
| 10 | TTL e persistência | `ttl_windows_test.go`, `lock_test.go` (stop mantém diretório), `dockerenv_test.go` (Docker) | restaurar abas/conversa do editor; reinício do servidor com ambientes ligados |
| 11 | Janela esquecida | `proxy_test.go` (heartbeat), `ttl_windows_test.go` | — |
| 12 | Capacidade | `lock_test.go` (`TestCapacityFullRaisesAlert`) | — |
| 13 | Segredo exposto | `scan_test.go`, `tests/memory` (varredura completa) | commit real com segredo falso |
| 14 | Governança de dados | `organize_test.go`, `recipes_test.go` (bloqueios e exclusão) | — |
| 15 | Publicação desacoplada | `decoupling_test.go` (desenho) | `scripts/decoupling-check.sh <contêiner> <url>...` com o Averitor parado |
| 16 | Idioma, marca e acessibilidade | `web/tests`, `scripts/i18n-lint.mjs`, `tests/e2e/{branding,accessibility,i18n_lint}` | rodar o Playwright + axe |
| 17 | Orçamento de memória | `tests/memory/rss_test.go` (servidor + varredura < 512 MB) | 200 usuários/500 apps em produção |
| 18 | Isolamento e disco | `disk_limit_test.go`, `disk_limit_start_test.go`, `dockerenv_test.go` (rede por app, Docker) | teste a partir de um contêiner real |
| 19 | Só TCP | `tcp_only_test.go` (terminal e editor com WebSocket por um repassador TCP) | proxy reverso de produção (login com OIDC real) |

Auditoria (FR-029): `audit_coverage_test.go`. Reconciliação ao reiniciar: `workspaces.Service.Reconcile` +
`docker.Client.Reconcile` + `provisioning.Engine.Run`.

Pendências que exigem ambiente real: build da imagem `workspace-image/`, testes com Docker, Playwright e o
comportamento de Gitea/Coolify/GitHub de verdade (as camadas de adaptador são validadas contra servidores falsos).
