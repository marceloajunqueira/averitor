# Lista de entrega (release checklist)

Preencha a cada entrega. O objetivo é que o Averitor continue leve (constituição, princípio I: menos de 512 MB) e que
nenhuma dependência nova entre sem o impacto medido e registrado.

## 1. Verificações obrigatórias

```bash
export PATH=$HOME/.local/go/bin:$HOME/.local/node/bin:$PATH   # se Go e Node estiverem instalados assim
gofmt -l cmd internal tests web/embed.go                       # não pode listar nada
go vet ./cmd/... ./internal/... ./tests/... ./web/
go test -race ./cmd/... ./internal/... ./tests/...             # inclui contrato e integração (sem Docker)
cd web && npm run build && npx vitest run && node scripts/i18n-lint.mjs
```

Com Docker disponível no host de desenvolvimento:

```bash
TEST_DOCKER=1 go test ./tests/integration/ -run 'Persistence|Isolation' -v
cd tests/e2e && npm install && npx playwright install --with-deps chromium && npx playwright test
docker build -f deploy/Dockerfile -t averitor:dev .
docker build -f workspace-image/Dockerfile.base -t averitor-workspace-base:dev workspace-image/
docker build -t averitor-workspace:dev workspace-image/
```

## 2. Orçamento de memória (`tests/memory/rss_test.go`)

O teste compila o servidor, semeia **200 usuários e 500 apps** (ambientes em pausa), sobe o processo com um OIDC de
mentira, aplica carga nas telas do admin com 8 clientes simultâneos e roda a varredura de segredos ao mesmo tempo.
O resultado é a soma do pico de memória residente do servidor e do subprocesso `averitor scan`; precisa ficar
**abaixo de 512 MB**.

```bash
MEM_REPORT=docs/memory-history.txt go test ./tests/memory/ -v
```

| Data | Servidor | Varredura (pico) | Total | Observação |
|---|---|---|---|---|
| 2026-09-30 | 52 MB | 55 MB | 107 MB | 200 usuários, 500 apps, varredura de 300 arquivos; aarch64 |
| 2026-10-09 | 56 MB | 62 MB | 118 MB | Com os agentes de conversa (spec 003): proxy com reescrita, ações do editor, i18n; aarch64 |
| 2026-10-20 | 36 MB | 40 MB | 76 MB | Linha de base antes da spec 004 (multi-tenant); Go 1.27.2, aarch64 |

### Gateway de acesso aos apps

`tests/memory/gateway_test.go` compila o binário, sobe `averitor gateway` (com `GOMEMLIMIT=48MiB`, como no compose) com um
snapshot de **500 hosts × 50 e-mails** e aplica carga com 8 clientes; o pico de memória residente precisa ficar **abaixo de 64 MB**
(medido: 44 MB em 2026-10-08, aarch64).

```bash
go test ./tests/memory/ -run Gateway -v
```

## 2b. Agentes de conversa (spec 003)

Medição por agente (a cada entrega; o plano de controle continua no orçamento acima, sem ambientes ligados):

| Data | Agente (versão) | Ocioso | Depois de uma sessão com comandos | Observação |
|---|---|---|---|---|
| 2026-10-09 | OpenCode 1.18.35 | 373 MB | 579 MB | `opencode web`, aarch64, modelo falso; cabe no padrão de 2048 MB da Receita (antes 1024 MB) |

Interfaces de terceiros (FR-017 e FR-027): o Averitor não altera a interface do agente; cada lacuna é registrada aqui como exceção documentada.

Portões técnicos (detalhes em `specs/003-openhands-opencode-support/research.md`):

| Portão | Resultado (2026-10-09) |
|---|---|
| G1: interface do OpenCode sob `/w/{slug}/` | Passa com a reescrita de HTML/CSS e o script do proxy (Chromium e teste em Go com o binário real) |
| G3: Streamlit em `sandbox` | Passa com o script de compatibilidade da prévia; nada muda no comando da Receita padrão |
| V1/V2/G4/G5: configuração, permissões, plugin de auditoria, precedência, tema, idioma | Passam; `OPENCODE_CONFIG_CONTENT` garante a política da Receita |
| V4/V5 (Docker) | Pendentes: exigem Docker; OpenCode segue fora da lista até `ENABLE_AGENTS=opencode` |

Imagens publicadas por `.github/workflows/workspace-image.yml`: `averitor-workspace-base` (camadas comuns), `averitor-workspace` e `averitor-workspace-opencode` (amd64 e arm64).

| Agente (versão) | Verificação | Resultado | Exceção |
|---|---|---|---|
| OpenCode 1.18.35 | axe-core, WCAG 2.1 AA, tela inicial em tema escuro, atrás do proxy de `/w/{slug}/` | 1 violação: `aria-allowed-attr` (1 elemento) | Aceita: atributo ARIA não suportado em um elemento da interface do agente; fora do controle do Averitor. Repetir a cada atualização da versão fixada. |
| OpenCode 1.18.35 | Idioma | A interface tem `pt-BR`; o proxy fixa o idioma pelo `?lang=` do quadro. Textos que o agente não traduz seguem em inglês. | Aceita (registro único com o tema e a acessibilidade) |
| OpenCode 1.18.35 | Tema escuro | O proxy grava `opencode-color-scheme=dark` antes de a interface iniciar | Sem exceção |

Isolamento da prévia: o app abre em uma janela de origem opaca (CSP `sandbox` sem `allow-same-origin`); o navegador ainda envia o cookie de
sessão (mesmo site), então a API recusa qualquer pedido que mude estado vindo de `Origin: null` ou de outra origem
(`internal/api/crossorigin.go`).

## 3. Impacto de cada dependência relevante

Meça o binário (`go build -o /tmp/averitor ./cmd/averitor && ls -l /tmp/averitor`) antes e depois de adicionar uma
dependência e registre aqui.

| Dependência | Para que serve | Impacto no binário | Impacto em memória |
|---|---|---|---|
| `modernc.org/sqlite` | Banco (SQLite em Go puro, sem CGO) | base | incluído no total acima |
| `github.com/moby/moby/client` | Docker Engine (rede, contêiner, exec, estatísticas) | base | pequeno; sem conexão persistente |
| `github.com/coreos/go-oidc/v3`, `golang.org/x/oauth2` | Login único | base | desprezível |
| `github.com/go-jose/go-jose/v4` | Ticket de login dos apps (JWS HS256) | a medir | coberto pelo teste de memória do gateway |
| `gopkg.in/yaml.v3` | Leitura do `compose.yaml` (variáveis declaradas) | a medir | coberto pelo teste de memória do servidor |
| `github.com/gorilla/websocket` | Terminal do ambiente | +0,3 MB | desprezível |
| `golang.org/x/crypto` (ssh) | Geração das chaves de implantação | +0,5 MB | desprezível |
| `github.com/zricethezav/gitleaks/v8` | Detecção de segredos (regras padrão) | +9 MB (17,5 → 26,7 MB) | só no subprocesso `averitor scan` (pico 55 MB; teto de 256 MB) |
| Lit + `@material/web` + xterm.js | Interface | 66 KB gz (principal) + 76 KB gz (terminal, sob demanda) | no navegador |

## 4. Documentação e compatibilidade

- [ ] `deploy/README.md` reflete as variáveis e os passos de instalação desta versão.
- [ ] `docs/providers.md` reflete as interfaces (`RepoProvider`, `Publisher`).
- [ ] Migrações novas em `internal/db/migrations/` são apenas de acréscimo (sem apagar colunas em uso).
- [ ] A imagem do workspace foi versionada (`averitor.image`) e a Receita padrão aponta para ela.
- [ ] `specs/001-workspace-governance-platform/tasks.md` e `quickstart.md` atualizados.

## 5. Acesso aos apps publicados (gateway)

Só se aplica a quem usa o gateway do Averitor (`deploy/compose.coolify.gateway.yaml`). Com a proteção externa (Cloudflare Access
ou similar), use `deploy/compose.coolify.yaml`, sem `GATEWAY_*`; o gateway fica desligado sozinho e nada deste bloco é
necessário.

- [ ] `GATEWAY_TOKEN` (16+ caracteres) e `GATEWAY_KEY` (32+ caracteres) definidos, **iguais** no Averitor e no
  gateway; guardados fora do repositório. Rotação: trocar nos dois serviços e reiniciar ambos (encerra as sessões dos apps).
- [ ] Topologia conferida (`deploy/README.md`, "Acesso aos apps publicados"): os endereços dos apps apontam para o ingresso e
  este para o gateway; o Traefik do Coolify só aceita conexões do gateway; `/internal/gateway/*` **não** é roteado no ingresso.
- [ ] No destino de publicação, `gatewayUpstream` preenchido (por exemplo, `http://coolify-proxy:80`); em Configurações, o login
  dos apps escolhido e o endereço `{PUBLIC_URL}/apps-auth/callback` cadastrado no provedor (Google ou Microsoft).
- [ ] **Cenário 4** (quickstart): app protegido sem sessão leva ao login e volta; pessoa fora da área e sem concessão vê o acesso
  negado; conceder e retirar por e-mail vale dentro do prazo de revogação; app público só com confirmação.
- [ ] **Cenário 8** (quickstart): com o contêiner do Averitor parado (`scripts/decoupling-check.sh <contêiner> <url-público>
  <url-protegido@cookie>`), apps públicos respondem e quem já tem sessão continua entrando; ao religar, o snapshot atualiza.
- [ ] O alerta "login dos apps indisponível" aparece quando o gateway fica 3 minutos sem avisar.
