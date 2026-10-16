# Implementation Plan: Gestão da publicação pelo portal do Averitor

**Branch**: `002-publishing-management` | **Date**: 2026-10-07 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/002-publishing-management/spec.md`

## Summary

O admin (e, app a app, os membros liberados da área) passa a gerenciar a publicação inteira pelo portal: variáveis e
segredos, progresso e logs da build, republicar, reiniciar, voltar versão e quem acessa o app. O Coolify continua sendo
o motor no MVP, mas fica escondido atrás do contrato `Publisher`, que cresce o necessário. Cada push ao repositório e
cada publicação entram na auditoria. A abordagem, detalhada em [research.md](research.md), tem cinco partes:

- **Publicações como entidade própria** (`publications`, `repo_pushes`): o `PublicationTracker` atual vira um acompanhamento
  por etapas, com log sob demanda, trecho do erro guardado, alerta e auditoria. O navegador consulta a cada 3 s enquanto há
  publicação em andamento (sem streaming novo).
- **Variáveis com o Averitor como fonte de verdade** (`app_env_vars`): valores selados com a chave mestra, variáveis
  declaradas lidas do `compose.yaml` do repositório e enviadas ao Coolify por lote; "Aplicar" reinicia o app.
- **Gateway de acesso** (`averitor gateway`, mesmo binário, processo separado): proxy reverso por host na frente do
  Traefik do Coolify que exige login pelo provedor de login dos apps (Google, Microsoft 365 ou outro OIDC), valida a
  sessão sem consultar o Averitor e continua servindo se o plano de controle cair (FR-031, FR-032).
- **Login dos apps independente do login do Averitor**: reaproveita as conexões de identidade existentes
  (`kind=identity`), escolhidas em uma configuração da organização; o Averitor faz só o handshake e entrega um ticket de
  uso único ao gateway do host do app.
- **Liberação por app** (`apps.publication_mgmt_enabled`), no molde de `terminal_enabled`: um guard novo
  (admin ou membro da área com a liberação) protege as rotas de gestão; acesso e exposição pública ficam só com o admin.

## Technical Context

**Language/Version**: Go 1.26 (backend e gateway, binário estático único); TypeScript 5 (frontend)

**Primary Dependencies**: as já existentes (`coreos/go-oidc`, `golang.org/x/oauth2`, `go-jose/v4`, `modernc.org/sqlite`,
`gorilla/websocket`). Nova dependência direta: `gopkg.in/yaml.v3` (já presente como indireta; lê o `compose.yaml` para
achar as variáveis declaradas). O gateway usa só a biblioteca padrão (`net/http/httputil`, `crypto/hmac`). Frontend:
Lit e `@material/web` já usados.

**Storage**: SQLite (WAL) em `/data/averitor.db`, migração `0011_publication_mgmt.sql`; o gateway guarda só um arquivo
de snapshot (`/data/gateway/snapshot.json`) para sobreviver a reinício com o Averitor fora do ar. Sem banco novo.

**Testing**: `go test` (unidade; contrato do adaptador Coolify com `httptest`; contrato do gateway), testes de integração
(`tests/integration`: ticket, cookie, revogação, desacoplamento, push e auditoria), Playwright + axe-core (telas novas,
WCAG AA), teste de memória estendido (500 hosts no gateway; RSS do Averitor).

**Target Platform**: Linux (amd64 e arm64), contêineres Docker; o gateway é um segundo serviço do compose, na frente do
Traefik do Coolify; tráfego só web TCP.

**Project Type**: web-service (backend Go + SPA embutida), com um segundo modo de execução do mesmo binário (`gateway`).

**Performance Goals**: progresso visível em até 10 s após o push (SC-004); retirada de acesso efetiva em até 5 min
(SC-008); gateway acrescenta menos de 5 ms (p95) por requisição e usa menos de 64 MB de RSS com 500 hosts; voltar versão em
até 1 min (SC-010, limitado pela build do Coolify).

**Constraints**: plano de controle com menos de 512 MB (SC-005 da 001, FR-039); nenhum segredo em tela, log, erro ou
auditoria (SC-006); texto de interface só por i18n pt-BR; apps protegidos continuam acessíveis a quem já tem sessão
com o Averitor parado (FR-032); contêineres dos apps só alcançáveis pelo caminho protegido (FR-031).

**Scale/Scope**: porte da v1 (200 usuários, 500 apps, 20 ambientes); 500 rotas e, no máximo, algumas centenas de e-mails
no snapshot do gateway; cerca de 3 telas novas (seção "Publicação" do app para admin e membros, tela de acesso negado,
campos novos em Configurações).

**Validações pendentes contra o Coolify em uso** (sem acesso à documentação nesta elaboração; ver
[research.md](research.md), V1 a V8): API de variáveis por lote, endpoint de reinício, logs do app, campo de commit fixo
e de commit da publicação, e esquema HTTP entre o gateway e o Traefik. Cada uma tem alternativa registrada e nenhuma
muda a arquitetura.

## Constitution Check

*GATE: avaliado antes da Fase 0 e reavaliado após a Fase 1.*

| Princípio | Verificação | Resultado |
|---|---|---|
| I. Leveza | Sem novo banco nem fila. O gateway é o mesmo binário em um processo à parte (meta de 64 MB com 500 hosts, medida no teste de memória). O Averitor não fica no caminho de dados dos apps. Consulta ao Coolify só sob demanda e a cada 5 s enquanto há publicação ativa | Passa, com componente residente novo justificado (Complexity Tracking) |
| II. Simplicidade para não técnicos | Seção "Publicação" em linguagem simples, etapas em português, estado simples para quem não tem a liberação; textos via i18n; WCAG AA com axe-core. Porém o user liberado passa a configurar algo | **Exige emenda** (E1) |
| III. Provisionamento nativo e idempotente | O app novo nasce `protected` e com variáveis detectadas na etapa de publicação; aplicar variáveis e voltar versão são operações idempotentes; valores de ambiente (upstream, domínios, tempos) vêm de conexão e configurações | Passa |
| IV. Desacoplamento | Cria-se contrato `Publisher` ampliado e `RepoProvider.ReadFile`; o Coolify não é citado na interface do usuário. Mas, para apps `protected` e `public`, o tráfego passa pelo gateway do Averitor | **Exige emenda** (E2) |
| V. Segurança e governança | Segredos selados, mascarados e fora de logs; auditoria de push, publicação, variáveis e acesso; cookie por host, ticket de uso único, cabeçalhos de identidade sobrescritos pelo gateway; negação por padrão. A opção de app público contraria "nada é público" | **Exige emenda** (E3) |
| VI. Trabalho nunca se perde | Voltar versão não apaga dados (volume persistente do app); excluir variável exige confirmação; mudanças pendentes sobrevivem a indisponibilidade do destino | Passa |
| VII. Self-hosted e multi-tenant | Gateway e Averitor rodam no servidor da empresa; todas as tabelas novas têm `org_id`; provedor de login dos apps é por organização | Passa |

### Emendas propostas à constituição (pendentes de aprovação)

Não alterei `.specify/memory/constitution.md`; as emendas abaixo precisam ser aprovadas antes da implementação (versão
1.0.0 → 1.1.0, mudança MINOR por ampliar princípios).

- **E1 (Princípio II)**: acrescentar: "Exceção: o admin pode liberar, app a app, a gestão limitada da publicação (variáveis,
  republicar/reiniciar/voltar versão, logs) aos membros da área, como já ocorre com o terminal. Acesso ao app, exposição
  pública e exclusão continuam exclusivos do admin."
- **E2 (Princípio IV)**: trocar "MUST NOT ficar no caminho de acesso" por: "O Averitor MUST NOT ficar no caminho de dados do app
  publicado pelo plano de controle. A verificação de acesso MAY ser feita por um gateway (processo separado do plano de
  controle) que valide sessões sem consultar o plano de controle e mantenha o último estado conhecido, de modo que os apps
  continuem no ar com o plano de controle parado. Apps do destino de publicação sem gateway continuam totalmente
  independentes."
- **E3 (Princípio V)**: trocar "Nada é público" por: "Nada é público por padrão: todo app novo exige login e autorização.
  O admin MAY tornar um app público, com confirmação explícita e auditoria, sem prazo de expiração."

**Reavaliação pós-design**: o desenho ([data-model.md](data-model.md), [contracts/](contracts/)) manteve o resultado: sem
violação nova além das três emendas e do gateway; o requisito FR-032 foi cumprido com validação local no gateway.

## Project Structure

### Documentation (this feature)

```text
specs/002-publishing-management/
├── plan.md              # Este arquivo (/speckit-plan)
├── research.md          # Fase 0 (/speckit-plan)
├── data-model.md        # Fase 1 (/speckit-plan)
├── quickstart.md        # Fase 1 (/speckit-plan)
├── contracts/           # Fase 1 (/speckit-plan)
│   ├── provider-adapters.md   # Publisher ampliado e RepoProvider.ReadFile
│   ├── rest-api.md            # rotas novas, públicas e internas
│   └── gateway.md             # protocolo averitor ↔ gateway, ticket e cookie
├── checklists/
│   └── requirements.md
└── tasks.md             # Fase 2 (/speckit-tasks; NÃO criado aqui)
```

### Source Code (repository root)

```text
cmd/
└── averitor/
    └── main.go                       # + subcomando `gateway`; composição dos serviços novos

internal/
├── publications/                     # NOVO: publicações, etapas, logs (máscara e retenção), acompanhamento (Tracker)
├── appenv/                           # NOVO: variáveis (selagem, declaradas, aplicação, deriva)
├── pushes/                           # NOVO: leitura do payload de push (GitHub/Gitea) e registro em repo_pushes
├── appaccess/                        # NOVO: autorização por host/e-mail, concessões, snapshot, ticket, SSO dos apps
├── gateway/                          # NOVO: proxy por host, cookie por host, cache do snapshot, saúde e heartbeat
├── apps/                             # + publication_mgmt_enabled, visibility, pinned_commit; remove o Tracker antigo
├── api/
│   ├── publication_handlers.go       # NOVO: /apps/{id}/publication...
│   ├── appaccess_handlers.go         # NOVO: acesso do app e /apps-auth/*
│   ├── gateway_internal_handlers.go  # NOVO: /internal/gateway/* (bearer)
│   └── hooks_handlers.go             # + registra push e dispara publicação por provedor
├── providers/
│   ├── types.go                      # Publisher ampliado, PublisherCapabilities, RepoProvider.ReadFile
│   ├── publisher/coolify/            # + envs, restart, logs, commit fixo, lista de publicações
│   └── repo/{gitea,github}/          # + ReadFile
├── settings/                         # + appLoginConnectionId, appSessionHours, retenção de logs
├── connections/                      # + config do destino: gatewayUpstream
├── alerts/                           # + env_missing, drift, app_login_unavailable
├── audit/                            # + ações novas (repo.push, publication.*, env.*, app.access.*)
├── scheduler/                        # + retenção de publicações/pushes; sonda de deriva sob demanda
└── db/migrations/
    └── 0011_publication_mgmt.sql     # NOVO

web/src/
├── components/PublicationPanel.ts    # NOVO: variáveis, progresso, histórico, logs, ações
├── components/AccessPanel.ts         # NOVO (admin): visibilidade, concessões
├── pages/AppsPage.ts                 # + painel de publicação e acesso (admin)
├── pages/MyAppsPage.ts               # + estado simples e painel para membros liberados
├── pages/AppDeniedPage.ts            # NOVO: acesso negado ao app
├── pages/SettingsPage.ts             # + provedor de login dos apps e retenções
└── i18n/pt-BR.json                   # + catálogos

deploy/
├── compose.coolify.yaml              # + serviço `gateway`
└── README.md                         # + topologia, DNS/túnel, variáveis do gateway

tests/
├── contract/coolify_test.go          # + envs, restart, logs, commit fixo
├── contract/gateway_test.go          # NOVO
├── integration/                      # + appaccess, pushes_audit, publication_env, decoupling (gateway)
└── e2e/                              # + publication_panel.spec.ts, app_access.spec.ts
scripts/
└── decoupling-check.sh               # ajustado: para o Averitor (não o gateway) e consulta os apps
```

**Structure Decision**: mantém-se o monorepo da 001 (backend Go + SPA embutida). O gateway não é um novo projeto: é um modo
do mesmo binário (`averitor gateway`), publicado como segundo serviço do compose, para que o acesso aos apps não dependa do
processo do plano de controle (FR-032) sem duplicar bibliotecas nem criar outra imagem.

## Complexity Tracking

| Violação / risco | Por que é necessário | Alternativa mais simples rejeitada porque |
|---|---|---|
| Processo residente novo (`averitor gateway`) e emenda E2 | Impor login nos apps sem túnel e sem depender de rótulos do compose do repositório, que a IA e o usuário podem editar; manter apps acessíveis com o plano de controle parado | Embutir no processo principal derruba os apps com o Averitor (FR-032); `forwardAuth` por rótulos é contornável e depende do suporte da API do Coolify; arquivos dinâmicos do Traefik exigem acesso ao servidor do Coolify (que pode ser outro) |
| Cache do snapshot em arquivo no gateway | Sobreviver a reinício do gateway com o Averitor fora do ar | Só memória perderia as regras de acesso e negaria tudo (ou liberaria tudo) até o retorno |
| Dependência direta `gopkg.in/yaml.v3` | Ler `${VAR}` e `environment` do `compose.yaml` com robustez | Expressões regulares sobre YAML quebram em blocos multilinha e comentários |
| Pinagem de commit para "voltar versão" | A API do Coolify não oferece rollback de compose; fixar o commit e republicar entrega o resultado do spec | Reconstruir imagens antigas exigiria registro de imagens e mudaria o desenho de publicação |
| Estados `unmanaged` para apps existentes | Não interromper apps já publicados e protegidos pelo túnel (spec, casos de borda) | Migrar todos de uma vez obrigaria mudar DNS e túnel em janela única |
