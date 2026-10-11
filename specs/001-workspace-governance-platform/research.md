# Pesquisa (Fase 0): Plataforma de Governança de Workspaces (Craftero)

Não restou nenhum ponto pendente de esclarecimento na spec. Esta pesquisa fixa as decisões técnicas, que a spec deliberadamente
não tomou. Fonte de evidências: a spec, a constituição e a leitura do repositório do sistema anterior (templates
`roo-code-dev-env`, `compose.coolify.yaml`, `Dockerfile.coolify`).

## D1. Linguagem e forma de entrega

- **Decisão**: Go (1.23+), um único binário estático com o frontend embutido (`go:embed`), em uma imagem mínima.
- **Justificativa**: menor consumo de memória entre as opções maduras (Princípio I, meta de menos de 512 MB); um processo
  só; concorrência nativa para proxy, WebSocket, agendadores e provisionamento; cliente oficial do Docker em Go.
- **Alternativas**: Node/TypeScript (mais memória base e mais dependências); Python (menor desempenho em proxy/WebSocket);
  Rust (menor memória ainda, mas maior custo de desenvolvimento sem ganho necessário no porte de 200 usuários).

## D2. Armazenamento

- **Decisão**: SQLite em modo WAL (driver `modernc.org/sqlite`, sem CGO), migrações embutidas. Toda tabela de negócio tem
  `org_id`.
- **Justificativa**: elimina um Postgres residente (o sistema anterior mantém um), reduz memória, simplifica o self-hosted e o
  backup (Princípio VI: dados em local único e documentado). `org_id` mantém o multi-tenant habilitável (Princípio VII).
- **Alternativas**: PostgreSQL (mais memória e operação; adiado para quando houver multi-tenant real e alta concorrência);
  arquivos JSON (sem transações nem consultas).
- **Risco**: gravações concorrentes. Mitigado por uma única conexão de escrita com fila e WAL; o porte da v1 é pequeno.

## D3. Frontend

- **Decisão**: TypeScript + Lit + `@material/web` (Material Design 3, tema escuro por tokens), empacotado com Vite e
  embutido no binário. Sem framework de estado pesado.
- **Justificativa**: Material Design nativo (Web Components oficiais), acessibilidade embutida (WCAG 2.1 AA), pacote pequeno;
  a toolchain só existe em tempo de build (não pesa em execução).
- **Internacionalização**: catálogos JSON por idioma (`pt-BR` completo, base), chaves estáveis, e mensagens de erro da API
  por código, traduzidas no cliente. Nenhum texto fixo em componentes (Princípio II).
- **Alternativas**: React + MUI (bundle e runtime maiores); Vue + Vuetify (Material 2 na prática); Go templates + htmx
  (leve, mas Material Design fica manual e o terminal/painéis ricos ficam mais difíceis).

## D4. Runtime dos ambientes

- **Decisão**: Docker Engine API via socket (cliente Go oficial); um contêiner por workspace **ligado**, criado ao iniciar e
  removido ao parar (todo o estado fica no diretório do app), com **rede Docker própria por ambiente ligado**
  (`craftero-net-{appId}`), criada ao iniciar e removida ao parar, à qual só o contêiner do app e o Craftero se conectam.
  No máximo 20 redes existem ao mesmo tempo, o que evita esgotar os pools de endereços padrão do Docker (a instalação
  documenta `default-address-pools`). Os dados ficam em um **diretório por app em `/data/workspaces/{appId}`** (bind mount
  em `/home/craftero`), dentro do mesmo `/data` do SQLite. Ambientes nascem sem contêiner ("Em pausa") e são iniciados na
  primeira abertura.
- **Isolamento**: sem rede compartilhada, nenhum outro contêiner (outros workspaces ou apps do Coolify) alcança o
  code-server (`--auth none`) de um app; o Craftero é o único caminho e exige sessão e área (FR-019, Princípio V).
- **Dados em local único** (Princípio VI): banco, arquivos dos ambientes e chaves ficam sob `/data`; um único backup cobre tudo.
- **Limite de disco** (FR-007): na v1, medição de uso pelo agendador (ambientes ligados a cada 5 minutos e ao parar), com
  alerta `disk_limit` e recusa de novo start acima do limite, sem privilégio no Craftero (Princípio V). A quota de projeto
  do sistema de arquivos (XFS/ext4) fica como opção documentada, aplicada fora do Craftero.
- **Propriedade do diretório**: o Craftero não roda como root; o diretório de cada app (uid/gid 1000) é criado e removido por
  um contêiner auxiliar de vida curta com apenas `CAP_CHOWN`, `CAP_DAC_OVERRIDE` e `CAP_FOWNER` (necessárias para trocar o dono e remover arquivos de outro uid), e os bind mounts usam `CRAFTERO_DATA_HOST_PATH`.
- **Justificativa**: é o que o sistema anterior usa e o Coolify já roda no mesmo Docker; ambientes isolados (FR-019).
- **Risco**: o socket do Docker equivale a root no host. Mitigação: o Craftero deve usar um `docker-socket-proxy`
  restrito às chamadas de contêiner/rede/exec necessárias (documentado no quickstart); contêineres de workspace sem
  `--privileged`, sem `sudo`, usuário não root, limites de memória/CPU/disco vindos da Receita.
- **Alternativas**: Kubernetes (pesado demais para 20 ambientes); Podman rootless (bom, mas o Coolify do cliente usa Docker).

## D5. Imagem do workspace (o ambiente não sobe "do zero" a cada vez)

- **Decisão**: imagem pré-construída `craftero-workspace` com code-server, extensão Zoo Code, pacote de idioma pt-BR,
  `git`, `ripgrep`, `jq`, locale pt_BR, e os ajustes de `workbench.html`/`ripgrep` já aplicados no build. O entrypoint apenas
  renderiza arquivos de configuração e inicia o code-server; nada é baixado ou instalado no start.
- **Justificativa**: elimina os pontos de dor do sistema anterior (`apt-get`, `curl | sh`, instalação de extensões e hacks fora
  do volume a cada start). Atende FR-026d, SC-006 e SC-014.
- **Pasta de extensões**: as extensões baseline ficam na imagem (somente leitura, em `/opt/extensions`) e entram na lista do usuário (`extensions.json`) pelo caminho absoluto, porque o code-server não tem opção para um segundo diretório de extensões;
  as extensões instaladas pelo usuário e os dados do editor ficam no diretório do app (`--extensions-dir` e
  `--user-data-dir` em `/home/craftero/.local/share/code-server`). Como o contêiner é removido ao parar, nada que o usuário
  instale pode depender da camada do contêiner (FR-026d, Princípio VI).
- **Atualizações**: nova versão da imagem é adotada no próximo start; o diretório do app não é tocado.

## D6. Proxy do editor e do terminal

- **Decisão**: proxy reverso no próprio Craftero, por caminho (`/w/{slug}/…`), com remoção de prefixo, suporte a
  WebSocket, e autenticação por cookie de sessão. O terminal usa `docker exec` com TTY exposto por WebSocket e `xterm.js`,
  independente do editor.
- **Justificativa**: só tráfego TCP/HTTP(S) (FR-033), funciona atrás do túnel do Cloudflare; o sistema anterior já usa acesso
  por caminho. Sem subdomínio curinga extra para ambientes (o curinga fica para os apps).
- **Alternativas**: subdomínio por workspace (exige curinga DNS/túnel adicional; opção futura); agente dentro do contêiner
  de terceiros (mais processos e memória).
- **Risco**: code-server atrás de subcaminho. Mitigado por remoção de prefixo e cabeçalhos `X-Forwarded-*`; validado no
  quickstart (cenário do editor).

## D7. Presença, bloqueio, carência e TTL

- **Decisão**: o proxy registra sessões de janela (editor/terminal) com heartbeat de 15 s e considera a janela fechada após
  45 s sem heartbeat. O bloqueio do editor é um registro por workspace (`workspace_locks`) com dono, início e fim de
  carência. Um agendador interno (tick de 15 s) aplica: carência (padrão 5 min), limite de inatividade da janela, TTL
  (contado só sem janelas ativas), desligamento e alertas.
- **Sinal de atividade**: tráfego útil observado pelo proxy (requisições HTTP e quadros de WebSocket que não sejam
  ping/pong) dentro da janela de inatividade. O heartbeat da SPA só prova que a aba existe; a atividade é registrada
  pelo proxy (`last_activity_at`). Se o code-server não puder ser servido em `iframe`, a moldura vira uma página fina que
  abre o editor na mesma aba e envia o heartbeat por `fetch`/`sendBeacon`; validar em protótipo.
- **Justificativa**: implementa FR-026 a FR-026h sem agente no contêiner. O terminal não faz parte do bloqueio, mas conta
  como janela ativa para o TTL.
- **Takeover do admin**: encerra as sessões do editor do dono anterior, mostra o aviso "O administrador assumiu este
  ambiente" e transfere o bloqueio (registrado em auditoria).

## D8. Motor de provisionamento

- **Decisão**: máquina de estados persistida em SQLite (`provisioning_runs` e `provisioning_steps`), executada por um pool
  pequeno de workers (2). Etapas: `validar` → `repositorio` → `acesso` → `chave_implantacao` → `ambiente` → `publicacao`
  → `webhooks` → `primeira_publicacao`. Cada etapa implementa `Ensure` (idempotente) e grava suas saídas.
  A nova tentativa recomeça da etapa que falhou.
- **Justificativa**: substitui os scripts `coolify_provision.sh`/`gitea_*.sh` chamados por `local-exec` (Princípio III),
  sem duplicar lógica por Receita e sem criar recursos fantasmas (o sistema anterior precisou evitar `data external` por causa do
  `terraform plan`).
- **Nomes**: repositório e app usam o nome do app; a aplicação no destino usa `{area}-{app}`; o subdomínio usa só o
  nome do app (FR-034).

## D9. Adaptadores de provedores

- **Decisão**: contratos Go pequenos e estáveis (ver `contracts/provider-adapters.md`):
  - `RepoProvider`: Gitea (v1) e GitHub (v1).
  - `Publisher`: Coolify (v1); SSH e outros no futuro.
  - `IdentityProvider`: OIDC genérico (Gitea como primeiro).
- **Gitea**: espelha área → organização e equipe com escrita (`includes_all_repositories`), cria repositório privado com
  arquivos iniciais, adiciona e remove membros, cria webhooks (deploy e varredura) e chaves de implantação.
- **GitHub**: acesso com uma credencial da organização (GitHub App com permissão por repositório, ou token de organização
  em último caso); sem espelhamento de equipes; chaves de implantação por repositório.
- **Coolify**: projeto por área, aplicação `dockercompose` a partir do repositório via chave de implantação somente leitura
  e domínio `{app}.{sufixo}` (endereço e token configuráveis, sem valores fixos; pode ser outro servidor).
- **Testes**: cada adaptador tem testes de contrato contra um servidor HTTP falso (`httptest`) para sucesso, falha e
  repetição idempotente (constituição, Fluxo de Qualidade).

## D10. Credenciais de Git dentro do ambiente

- **Decisão**: cada repositório recebe, na criação, um par de chaves de implantação de **escrita** exclusivo do ambiente,
  guardado no diretório do app; o Coolify usa uma chave separada **somente leitura**. A identidade do commit (nome e e-mail
  de quem detém o bloqueio) é gravada em `/home/craftero/.craftero/identity` ao adquirir o bloqueio, e um wrapper de `git`
  a aplica em `commit`, `merge`, `rebase` etc.
- **Justificativa**: nenhum token amplo da organização entra no contêiner (a IA tem terminal); a autoria continua sendo da
  pessoa real (FR-016), como no `git-identity-wrapper.sh` do sistema anterior, mas sem consultar um servidor externo.
- **Alternativas**: token OAuth por usuário renovado sob demanda (mais complexo, exige armazenar refresh tokens de cada
  pessoa); token da organização no contêiner (rejeitado: escopo amplo).

## D11. Configuração da IA e proteção do AGENTS.md

- **Decisão**: a configuração do modelo (endereço, nome, chave e características) fica só na organização, criptografada. Ao
  iniciar o ambiente, o Craftero renderiza o arquivo de importação do Zoo Code a partir dela e da política de aprovação da
  Receita e o monta no contêiner em um caminho somente leitura com permissão 0600. O AGENTS.md renderizado da Receita é
  montado **somente leitura** por cima do caminho do repositório (bind mount `:ro`), reaplicado a cada start.
- **Justificativa**: uma montagem `:ro` é mais forte que `chmod 444` (o sistema anterior precisava de `chown root`); sem `sudo`
  no contêiner, nem o usuário nem a IA conseguem alterar o arquivo (FR-010, Princípio V).
- **Política de aprovação**: perfis de aprovação da Receita (padrão seguro; "total" opcional) traduzidos para
  `autoApprovalEnabled`, `alwaysAllow*`, `allowedCommands`, `deniedCommands` e `destructiveCommandGuardEnabled`.
- **Risco aceito**: a chave de IA fica em um arquivo 0600 dentro do contêiner; quem tem terminal, ou a própria IA, consegue
  lê-la. A spec aceita isso na v1 (FR-011: chave repassada ao ambiente, sem controle de consumo). Mitigações: a chave nunca
  aparece na interface nem em logs, o terminal é restrito ao admin ou a apps liberados (FR-026g) e a Receita com aprovação
  automática total exibe um aviso de risco. Um proxy de chave do Craftero, que manteria a chave fora do contêiner, fica como
  melhoria futura.

## D12. Identidade, sessões e segredos

- **Decisão**: OIDC com `coreos/go-oidc` + `golang.org/x/oauth2`; sessão em cookie assinado, com estado em SQLite;
  domínios de e-mail autorizados configuráveis (FR-014b); primeiro admin por variável de instalação
  (`CRAFTERO_BOOTSTRAP_ADMIN_EMAIL`, FR-015c). O OIDC inicial vem das variáveis de instalação (sem ele ninguém entra
  para configurar); Conexões `identity` cadastradas depois são adicionais. Segredos em repouso com AES-256-GCM e chave mestra fornecida por variável
  de ambiente (`CRAFTERO_SECRET_KEY`); a API nunca devolve segredos.
- **Alternativas**: biblioteca de auth completa (mais dependências); segredos em texto (proibido, Princípio V).

## D13. Métricas e painel de operação

- **Decisão**: amostragem a cada 30 s via API de estatísticas do Docker (contêineres) e `/proc` (servidor), guardada em
  SQLite com resolução de 1 min e retenção de 7 dias, sem um servidor de métricas separado.
- **Orçamento de memória**: a coleta não mantém séries em memória; consultas do painel agregam no banco.

## D14. Detecção de segredos (User Story 9)

- **Decisão**: biblioteca de regras do gitleaks executada em uma fila de um repositório por vez, disparada por um
  segundo webhook de `push` do repositório para o Craftero, mais uma varredura diária completa de segurança (garante o
  prazo de 24 h, SC-010). O trabalho roda com teto de memória e em processo separado quando ativo, para não elevar o pico
  do processo principal.
- **Alternativas**: executar o binário gitleaks em subprocesso (mais simples de isolar; escolha de implementação livre
  desde que respeite o teto de memória).

## D15. Retenções e agendadores

- **Decisão**: um único agendador em processo (sem serviços externos) para: bloqueios/TTL (15 s), métricas (30 s),
  auditoria (limpeza diária, padrão 12 meses configurável), métricas (7 dias), varredura de segredos (diária).

## D16. Multi-tenant preparado, single-tenant na v1

- **Decisão**: `orgs` com uma linha semeada na instalação; toda consulta passa por um `org_id` do contexto da requisição;
  configurações (marca, modelo de IA, domínios, limites) por organização. A resolução de organização por domínio/cabeçalho
  fica atrás de uma interface, implementada só para "organização única" na v1.

## D17. Testes

- **Decisão**: `go test` com testes de unidade e de contrato dos adaptadores; testes de integração do motor de
  provisionamento com servidores falsos e Docker real em CI opcional; Playwright + axe-core para fluxos do admin e do user
  e verificação de WCAG AA; um teste de orçamento de memória que semeia 200 usuários e 500 apps e mede o RSS do processo.

## D18. Pontos ainda abertos (não bloqueiam o plano)

- Confirmar em protótipo o sinal de atividade do editor (D7) e o code-server atrás de subcaminho (D6).
- Decidir, na implementação, entre GitHub App e token de organização (D9) conforme a conta do cliente.
- Valores padrão já fixados na spec (Assumptions): TTL 4 h, inatividade da janela 60 min, carência 5 min, máximo 20 ambientes,
  auditoria 12 meses e métricas 7 dias.

## D19. Receita padrão

- **Decisão**: a instalação semeia uma Receita padrão (`internal/recipes/default/`) que escolhe a stack `streamlit`, o perfil `leigo` e o
  fluxo `publicar-direto` (blocos de `internal/prompts`; o AGENTS.md antigo foi dividido neles: linguagem simples, testar antes de
  publicar, `compose.yaml` sem `ports`, MEMORY.md), com os arquivos iniciais da stack (Dockerfile, compose, `app.py`,
  `requirements.txt`), política de aprovação `safe` e a imagem padrão do workspace. É apenas um ponto de partida editável pelo admin.

## D20. Sonda da chave de IA

- **Decisão**: como a chave vai direto do ambiente ao modelo, o Craftero valida a chave ao salvar (`Test`) e a sonda a cada
  hora com uma chamada barata ao endpoint; falha gera o alerta `ai_key_invalid` no painel do admin (FR-030a).

## D21. Análise competitiva (referência, sem pesquisa web; confirmar antes de uso comercial)

- **Workspace como serviço**: Gitpod/Ona, GitHub Codespaces, Eclipse Che/OpenShift Dev Spaces,
  Daytona, DevPod, code-server. Cobrem a camada de IDE, não a governança por área nem o fluxo para não técnicos.
- **Não técnicos criando apps com IA (maior risco)**: Replit Teams/Enterprise (mais próximo ponta a ponta), Lovable, Bolt.new,
  v0; open source: Bolt.diy, Dyad, OpenHands. São SaaS e com governança limitada.
- **Low-code corporativo**: Power Apps, OutSystems, Mendix (caros, rígidos); Appsmith, Budibase, ToolJet, NocoBase (open source).
- **Catálogo/templates**: Backstage, Port (equivalem à Receita, sem ambiente de edição com IA).
- **Destinos de publicação** (Coolify, Dokploy, CapRover) são parceiros, não concorrentes.
- **Diferenciais**: self-hosted leve sem Kubernetes, governança por área com admin como único criador, Receita única com
  AGENTS.md protegido, bloqueio/TTL/persistência do ambiente, i18n e branding próprios, publicação desacoplada.
- **Riscos**: Replit/Lovable Enterprise para quem aceita SaaS; IA deixa de ser diferencial;
  custo de manter integrações e a imagem do workspace.

## D22. Alternativas ao Coolify como destino de publicação

- **Requisitos do adaptador** (D9): projeto/agrupamento por área, aplicação a partir de `compose.yaml` no repositório via chave
  de implantação somente leitura, domínio `{app}.{sufixo}` com SSL automático, deploy disparado por webhook/API, API autenticada.
- **Candidatas** (ordem de aderência):
  1. **Dokploy** (open source): projetos, aplicações Docker Compose a partir de Git, Traefik com Let's Encrypt, API e webhooks.
     É a mais próxima do Coolify e o melhor segundo adaptador HTTP.
  2. **Kamal 2** (37signals): deploy por SSH, `kamal-proxy` com Let's Encrypt; sem painel nem API REST. Encaixa no adaptador SSH.
  3. **Dokku**: PaaS estilo Heroku (`git push`, Dockerfile, plugin Let's Encrypt, nginx); controlado por SSH/CLI, sem API REST
     oficial. Também encaixa no adaptador SSH.
  4. **CapRover**: Docker Swarm, nginx, Let's Encrypt, API e CLI; usa `captain-definition`, sem suporte nativo a compose.
  5. **Portainer** (stacks a partir de Git, com webhook): não inclui proxy/SSL; exige Traefik ou Caddy ao lado.
  6. **Easypanel**: painel proprietário com API; licença não totalmente aberta.
  7. **Caseiro (Traefik/Caddy + compose + webhook)**: menor consumo e total controle, mas o Craftero teria de manter a lógica.
  8. **Kubernetes + Argo CD + cert-manager**: robusto, porém pesado e contrário ao objetivo de simplicidade.
  9. **SaaS (Render, Railway, Fly.io, Vercel)**: conflitam com o requisito de intranet e self-hosted.
- **Observação**: com o túnel do Cloudflare à frente (spec), o SSL público pode ser terminado no Cloudflare; ainda assim o destino
  precisa roteirizar o domínio por proxy interno.
- **Decisão sugerida**: manter o contrato `Publisher` e, quando houver demanda, adicionar Dokploy (HTTP) e um adaptador SSH genérico
  (Kamal/Dokku). Nada muda na v1.
