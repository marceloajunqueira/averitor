# Research: Novos agentes de código (OpenCode e OpenHands)

**Contexto da pesquisa**: esta elaboração não teve acesso à internet nem a documentação dos dois produtos. Os fatos sobre
**OpenCode** e **OpenHands** abaixo vêm de conhecimento prévio e estão marcados **[a validar]**; cada um aponta para o portão
(G) ou a validação (V) que o confirma antes de a tarefa correspondente começar. Os fatos sobre o Averitor vêm da leitura do
código (caminhos citados) e são firmes.

## Decisões

### R1. Registro de agentes em vez de `switch`

- **Decisão**: criar `internal/recipes/agents.go` com uma tabela de `AgentSpec` indexada pelo identificador (`zoo-code`,
  `github-copilot`, `opencode`, `openhands`). Campos: `Kind` (`ide` ou `chat`), `ImageSuffix`, `ReadyPath`, `MinContext`,
  `KeyKinds` (tipos de chave aceitos, com Azure/Foundry marcados), `Render` (gera os arquivos de configuração) e a chave de
  i18n da descrição. `ParseEditorConfig` valida o `agent` pela tabela.
- **Justificativa**: hoje o agente está em `recipes.AgentZoo`/`AgentCopilot`, em dois `if` em `workspaces/service.go`
  (`cfg.Agent == recipes.AgentZoo`), em `entrypoint.sh` e em `RecipesPage.ts`. Uma tabela concentra o que muda por agente
  e cumpre o FR-019 (acrescentar um agente não muda Receitas nem apps de outro).
- **Alternativas**: um campo `agent_kind` novo no banco (rejeitado: duplica o `editor_config.agent` e exige migração);
  agentes como plugins externos (rejeitado: complexidade sem demanda).

### R2. Contrato de execução estável: interface em `:13337` e prontidão no proxy

- **Fato do código**: `runtime/docker/client.go` fixa `EditorPort = 13337` e `Addr(appID)`; `proxy.go` tem um único destino por
  ambiente; a moldura (`EditorFramePage.ts`) sonda `GET {base}healthz`, que só existe no code-server.
- **Decisão**: **todas** as imagens servem a interface do agente em `0.0.0.0:13337`. O proxy ganha a rota
  `GET /w/{slug}/_ready` (junto de `_heartbeat` e `_close`), que sonda no contêiner o `ReadyPath` do agente
  (`/healthz` no code-server) e responde `200` ou `503`. A moldura passa a sondar `_ready`.
- **Justificativa**: nenhuma mudança em `Addr`, em `Start` ou no `docker.Client`; a diferença entre agentes vira dado.
- **Alternativas**: porta por agente em `StartSpec` (rejeitado: espalha a porta pelo runtime, pela reconciliação e pelo
  proxy); sondar pelo navegador o caminho de cada agente (rejeitado: o front precisaria conhecer cada agente).

### R3. Uma imagem por agente, escolhida pelo agente

- **Fato do código**: `Version.ImageOr(def)` devolve a imagem da versão ou a padrão da instalação
  (`AVERITOR_WORKSPACE_IMAGE`); a migração `0007` já zerou o valor antigo `averitor-workspace`, então Receitas existentes
  seguem a padrão.
- **Decisão**: `ImageOr` passa a receber a imagem padrão **do agente** já resolvida pelo chamador:
  `ImageOr(agentDefault string)` devolve a imagem da versão, se houver; senão, `agentDefault`. O chamador calcula
  `agentDefault` com `config.AgentImage(base, spec.ImageSuffix)` (IDE: a padrão atual; `opencode` e `openhands`: a padrão com o
  sufixo `-opencode`/`-openhands` no nome, antes da etiqueta), por exemplo
  `ghcr.io/dono/averitor-workspace:latest` → `ghcr.io/dono/averitor-workspace-opencode:latest`. As variáveis
  `AVERITOR_WORKSPACE_IMAGE_OPENCODE` e `AVERITOR_WORKSPACE_IMAGE_OPENHANDS` substituem a derivação quando definidas.
  O fluxo `workspace-image.yml` passa a publicar uma matriz de imagens (amd64 e arm64).
- **Justificativa**: FR-012; o admin só escolhe o agente. Sem configuração nova na instalação padrão.
- **Alternativas**: imagem única com todos os agentes (rejeitada: tamanho e acoplamento de versões); exigir imagem na
  Receita (rejeitada na clarificação).

### R4. OpenCode **[a validar: G1, G4, G5, V1, V2]**

- **O que se sabe**: binário único (Go/TypeScript empacotado), com modo servidor (`opencode serve`) e modo com interface web
  (`opencode web`); configuração em `opencode.json` (caminho por `OPENCODE_CONFIG`), com provedor compatível com a OpenAI
  (`baseURL`, `model`, `apiKey` aceitando `{file:...}`), bloco `permission` (`edit`, `bash` com `ask`/`allow`/`deny` e
  padrões), leitura nativa de `AGENTS.md`, atualização automática e compartilhamento desligáveis, estado em
  `~/.local/share/opencode` e `~/.config/opencode`, senha opcional do servidor.
- **Decisão**: a imagem instala a versão fixa do binário e inicia o modo web em `:13337`. `agentcfg.go` gera o
  `opencode.json` em `/run/averitor/` (montado somente leitura) com o provedor da chave do app, `autoupdate=false`,
  `share=disabled` e as permissões da política de aprovação (R6). A chave vai em `/run/averitor/ai-key` (modo `0600`), nunca
  em variável de ambiente. O estado fica no `/home/averitor` persistente (FR-010, FR-015).
- **Riscos que viram portões**: (G1) a interface funcionar sob o prefixo `/w/{slug}/`; (VII) a interface não buscar recursos
  de serviços do fornecedor (se o modo web carregar a interface de um endereço externo, não serve a um ambiente
  autocontido); (G4) idioma; (G5) Azure OpenAI e Foundry.
- **Alternativas**: usar só a API do servidor com uma interface própria do Averitor (rejeitado: reimplementa o chat, fora do
  escopo e contra a leveza); TUI no terminal do ambiente (rejeitado: contradiz o objetivo de simplicidade).

### R5. OpenHands **[a validar: G1, G2, G4, G5, V3]**

- **O que se sabe**: aplicação web (servidor Python + interface React) pensada para rodar em contêiner; por padrão sobe **outro
  contêiner de sandbox** pelo socket do Docker, o que o FR-009 proíbe; há um modo de execução local (comandos no próprio
  processo), configuração do modelo por variáveis (`LLM_MODEL`, `LLM_BASE_URL`, `LLM_API_KEY`) ou arquivo de configuração,
  modo de confirmação das ações e interface com vários idiomas. É pesado (memória na casa de 1 a 2 GB, imagem grande).
- **Decisão**: o OpenHands entra **depois do portão G2**: só segue se rodar no modo local dentro do ambiente, sem socket do
  Docker, com a chave em arquivo (não em variável), e se o consumo de memória couber no limite por ambiente da Receita
  (hoje `resources`, com mínimos validados em `recipes/service.go`). A imagem `-openhands` instala a versão fixa e inicia a
  interface em `:13337`. Sem G2, o agente permanece fora da lista e a spec é reaberta (não se oferece uma opção que o
  servidor não aguenta; o FR-001 diz "disponíveis desde a liberação", então a liberação do OpenHands é a da fase 4).
- **Alternativas**: sandbox em contêiner irmão (rejeitada: dá controle de contêineres ao agente, FR-009); executar o OpenHands
  como serviço compartilhado único (rejeitada: quebra o isolamento por app e o modelo de um ambiente por app).

### R6. Política de aprovação traduzida e bloqueio na dúvida (FR-021)

- **Fato do código**: `ver.ApprovalPolicy` (`safe` ou `full`) e `ver.ApprovalLists` (`{allow, deny}`) alimentam
  `ZooSettings` só para o Zoo Code.
- **Decisão**: `agentcfg.go` traduz a política para cada agente: no OpenCode, para o bloco `permission` (`safe` = editar
  livre e comandos com confirmação, exceto os de `allow`; `deny` bloqueia; `full` libera os comandos, mantendo `deny`); no
  OpenHands, para o modo de confirmação (`safe` = confirmar toda ação; `full` = sem confirmação; as listas não têm
  equivalente e a `deny` vira "sempre confirmar"). **O que não puder ser expresso fica no lado mais restritivo.**
- **Exposição da chave ao próprio agente**: o agente executa comandos com o mesmo usuário e consegue ler `/run/averitor/ai-key`,
  como hoje o Zoo Code lê o JSON de configuração. Mitigações: `deny` de leitura de `/run/averitor/*` na política `safe` e
  instrução no apêndice do AGENTS.md. É o mesmo nível de exposição dos agentes atuais; fica registrado como risco aceito.
- **A pessoa ou a IA não podem ampliar a política (FR-021) [a validar: V2, V3]**: além do arquivo montado em `/run/averitor/`,
  o agente pode ler configuração do **projeto** (por exemplo, um `opencode.json` na pasta do app, gravável pelo próprio agente),
  que pelo conhecimento prévio pode ter precedência sobre o arquivo montado. A validação confirma a ordem de precedência da
  versão fixada. Se a configuração do projeto puder sobrepor a política, a mitigação adotada é a mesma do `AGENTS.md`: montar um
  arquivo vazio somente leitura no caminho do projeto, com `skip-worktree` se o repositório o versionar, ou entregar a
  política pelo canal de maior precedência que a versão oferecer (sem segredos, a chave continua em arquivo). Um teste de
  integração grava a configuração no projeto e confirma que a política efetiva não muda. O mesmo vale para o OpenHands.
- **Tema escuro (FR-027)**: a geração de configuração de cada agente `chat` define o tema escuro, que a constituição (v1.2.x,
  Princípio II) exige das interfaces de terceiros; só as lacunas de **acessibilidade** podem virar exceção documentada. Se a versão
  fixada não permitir tema escuro, o agente **não é liberado** (ou se emenda a constituição, fora desta spec).

### R7. Isolamento da prévia no mesmo endereço do Averitor (FR-022)

- **Fatos do código**: o cookie de sessão é `HttpOnly`, `Secure` e `SameSite=Lax` (`auth_handlers.go`); o proxy já remove o cookie
  antes de falar com o editor (`stripCookie`); `/w/` e `/t/` ficam fora da política de conteúdo do Averitor
  (`security_middleware.go`); não há token anti-CSRF (a defesa é o `SameSite=Lax`).
- **Ameaça**: o app da prévia é código gerado pela IA e roda em `/w/{slug}/preview/`, a mesma origem da SPA. Um script dele poderia
  chamar `/api/v1/...` com o cookie da pessoa.
- **Decisão**: toda resposta da rota `preview/` leva `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups
  allow-modals allow-downloads` **sem `allow-same-origin`**, além de `Referrer-Policy: no-referrer`,
  `Cross-Origin-Opener-Policy: same-origin` e o cookie de sessão sempre removido. O documento ganha uma origem opaca: o
  navegador o trata como de outro site, então o cookie `SameSite=Lax` não vai em requisições `fetch` e `POST` para a API, e o
  script não lê o armazenamento da SPA. A janela abre com `noopener`. A página de prévia (`PreviewPage`) fica na SPA, e só a rota
  `preview/` é isolada.
- **Custos conhecidos do `sandbox`**: o app não tem cookies nem `localStorage` próprios; requisições do app ao próprio servidor
  passam a ser entre origens (`Origin: null`), e WebSockets enviam `Origin: null`. O proxy compensa na rota `preview/`:
  reescreve `Origin: null` para o `Host` público na ida e acrescenta `Access-Control-Allow-Origin: *` (sem credenciais) na volta.
  **G3** valida o Streamlit da Receita padrão nesse modo; se o Streamlit exigir ajustes (por exemplo, desligar a verificação de
  CORS e de XSRF dele), eles entram no comando de início da Receita padrão.
- **Verificação adicional**: nenhuma rota `GET` da API pode mudar estado (um link na prévia leva um `GET` navegacional com o
  cookie `Lax`); confirmar na revisão das rotas e cobrir com teste de integração.
- **Se G3 falhar**: não aceitar o risco em silêncio; reabrir a pergunta de isolamento da spec (prévia em endereço separado, com
  curinga de DNS configurado pelo admin).
- **Alternativas**: endereço separado por ambiente (descartado na clarificação, volta se G3 falhar); reescrita do HTML da
  prévia para remover scripts (frágil e quebra o app); aceitar o mesmo endereço sem proteção (rejeitado, Princípio V).

### R8. Iniciar o app para a prévia de forma idempotente (FR-023)

- **Fatos do código**: `recipe_versions.start_command` existe no banco, na API e na tela ("Comando de início") mas **não é usado**
  pelo `workspaces.start`; o runtime tem `ExecOutput(ctx, appID, user, cmd, stdin)` (usado por `writeIdentity`).
- **Decisão**: reaproveitar `start_command` como o comando de início do app e acrescentar `preview_port` (migração `0014`).
  `Actions.Preview` (1) sonda a porta no contêiner pela rede do app (TCP a `Addr` com a porta da prévia); (2) se estiver fechada
  e houver comando, executa por `exec` como `averitor`, destacado, com a saída em `~/.averitor/preview.log` e o PID em
  `~/.averitor/preview.pid` (se o PID estiver vivo, não inicia de novo); (3) devolve `starting` até a porta abrir ou `failed`
  após o prazo (60 s). A IA que iniciou o app antes é reconhecida pela mesma sonda da porta. O comando aceita os
  marcadores `{{preview.port}}` e `{{preview.basePath}}` (o caminho público, para apps que o pedem).
- **Receita sem comando** (e app parado): estado `unconfigured`; a página de prévia orienta a pedir à IA que inicie o app.
- **Receita padrão**: a migração `0014` preenche `start_command` e `preview_port` (8501, o `Dockerfile` do app inicial usa
  Streamlit) só nas versões da Receita padrão (`recipes.name = 'Padrão'`) que ainda têm o comando vazio, sem tocar
  Receitas personalizadas.
- **Alternativas**: descobrir a porta lendo as portas em escuta (frágil); iniciar pelo `entrypoint` ao ligar o ambiente
  (rejeitado: o ambiente nasce desligado e o app só interessa quando a pessoa pede a prévia).

### R9. Salvar no repositório, resumo e conflito (FR-013)

- **Fatos do código**: `git-identity-wrapper.sh` aplica a identidade de quem detém o bloqueio (`~/.averitor/identity`, gravada
  por `writeIdentity`); o push vai pela chave de implantação de escrita; `pushes.Service` já registra o envio e liga a
  publicação, e `hooks_handlers.go` inicia o acompanhamento da publicação quando o push chega.
- **Decisão**: `Actions` (em `workspaces`) executa por `exec`, como `averitor`, na pasta do app:
  - **Resumo** (`Changes`): lista de arquivos com estado (novo, alterado, removido) e a contagem; é determinístico e sem custo
    de IA (os comandos estão abaixo). O resumo em linguagem natural continua sendo o que a IA escreve na conversa.
  - **Salvar** (`Save`): `git add -A` (o `AGENTS.md` já está fora via `.git/info/exclude`), `git commit` com mensagem padrão
    localizada pelo idioma do sistema (`internal/i18n`, R11), `git fetch` e, **sem mesclagem automática**, `git push` só quando
    `origin/main` é ancestral do `HEAD` (avanço rápido). Se o repositório avançou, o envio é recusado com `repo.conflict` e o
    trabalho fica preservado no commit local do ambiente.
  - **Resumo** com o que será enviado: `Changes` compara com `origin/main` (`git diff --name-status origin/main`, mais os arquivos
    novos e a contagem de commits à frente), de modo que, depois de a IA mesclar, a pessoa vê o resultado antes de confirmar.
  - **Conflito**: a barra mostra o aviso e o botão "Copiar pedido para a IA" com um texto pronto (em i18n) que pede para a IA
    mesclar `origin/main` no trabalho e avisar quando terminar; a pessoa o cola na conversa. O Averitor não escreve na conversa de
    um produto de terceiros. Para a IA **oferecer** a mesclagem, o `Save` grava o resultado (`pushed`, `conflict` ou `unreachable`, sem
    conteúdo de arquivos) em `~/.averitor/last-save.txt`, e o apêndice do AGENTS.md manda a IA consultá-lo a cada mensagem da pessoa
    e, se indicar `conflict`, oferecer mesclar `origin/main`. Depois que a IA mescla, o resumo de `Changes` mostra o resultado e "Salvar" só envia após a
    confirmação da pessoa (nada é sobrescrito nem mesclado sem ela ver).
  - **Auditoria**: o envio já entra como `repo.push` pelo webhook; o `Save` registra `workspace.save` (arquivos e resultado).
- **Sem envio automático**: o envio só ocorre por clique (FR-013). O guard exige o bloqueio de edição, como na abertura.
- **Alternativas**: pedir que o agente faça o commit pela conversa (rejeitado: não é determinístico nem garante a identidade);
  integrar por `rebase` (rejeitado: reescreve histórico que a pessoa não entende).

### R10. Andamento da publicação para a pessoa e erro para a IA (FR-013)

- **Fato da spec 002**: a gestão completa é do admin ou liberada por app; o acompanhamento por etapas existe
  (`internal/publications`, tabela `publications`).
- **Decisão**: rota nova `GET /api/v1/my/apps/{id}/publication` que devolve só o estado simples (`queued`, `building`, `live`,
  `failed`) e a hora, para qualquer membro com o bloqueio de edição, sem log nem ações. A moldura a consulta a cada 5 s por até
  10 min depois de um envio. Quando a publicação falha, o Averitor grava o trecho do erro **já mascarado pela spec 002** em
  `~/.averitor/last-publication-error.txt` (por `exec`), e o apêndice do AGENTS.md manda a IA consultá-lo a cada mensagem da pessoa e, se ele existir, propor a correção (o arquivo
  é apagado quando uma publicação seguinte dá certo e é sincronizado ao ligar o ambiente, para cobrir uma falha ocorrida com ele
  desligado). A pessoa não ganha tela nem log novos.
- **Tensão registrada**: a pessoa pode pedir à IA que mostre o arquivo; o conteúdo é o mesmo trecho que a spec 002 já mascara,
  então o risco é o mesmo de qualquer erro de build. Se o produto decidir o contrário, a alternativa é não gravar o arquivo e
  entregar o erro à IA pelo servidor do agente (OpenCode), o que depende dos itens G1 e V1.

### R11. Idioma do sistema (FR-017, FR-025)

- **Fatos do código**: o idioma está fixo em quatro lugares: `AVERITOR_LOCALE=pt-BR` (`workspaces/service.go`),
  `"language": "pt-BR"` (`zoo_settings.go`), `lang=pt-br` na URL do iframe (`EditorFramePage.ts`) e `setLocale(navigator.language)`
  (`main.ts`); `settings.Settings` não tem idioma; o servidor só emite códigos de erro (sem texto), então a tradução do
  backend é só o que a SPA faz; `internal/i18n` está vazio.
- **Decisão**:
  - `settings.Settings.Language` (padrão `pt-BR`; valores `pt-BR` e `en-US`), validado no `PUT /api/v1/settings`, com
    auditoria `settings.language`.
  - `GET /api/v1/me` passa a devolver `language`; a SPA chama `setLocale(me.language)` depois do login (antes dele vale o
    idioma do navegador, como hoje).
  - O `workspaces.start` lê o idioma da organização e passa `AVERITOR_LOCALE`; os entrypoints convertem para o idioma do
    code-server (`argv.json`) e o `lang` do iframe; o Zoo Code recebe `language` (`pt-BR` ou `en`). A imagem IDE já traz o
    pacote pt-BR; para `en-US` o code-server usa o inglês nativo.
  - O catálogo `web/src/i18n/en-US.json` tem as mesmas chaves do `pt-BR.json` (cerca de 800), traduzidas; chave ausente cai
    para pt-BR (já implementado em `t()`), e o teste de i18n passa a falhar se uma chave existir só em um catálogo.
  - **AGENTS.md**: `agentsmd.go` monta o arquivo da Receita + um apêndice da plataforma **no fim**, com a instrução de responder
    no idioma do sistema (mesmo que o texto da Receita diga outra coisa), a descrição da prévia e do salvamento e o caminho do
    arquivo de erro da publicação. O arquivo continua montado somente leitura e fora do commit.
  - **Textos gerados no servidor** (mensagem de commit, apêndice do AGENTS.md): `internal/i18n` deixa de ser vazio e ganha
    catálogos embutidos `pt-BR` e `en-US` com `T(lang, key, params)`, usados só por esses textos (a SPA continua com os seus
    catálogos). Assim o FR-017 vale também para o servidor, e o apêndice existe nos dois idiomas desde a primeira versão.
  - A interface de cada agente segue o idioma conforme o suporte dele (G4); o que não tiver tradução segue o idioma do próprio
    produto e é registrado como exceção documentada (FR-017, FR-027). Não é possível forçar o fallback para pt-BR em texto de terceiros.
- **Alternativas**: idioma por pessoa (rejeitado: o spec define uma configuração do sistema); tradução das respostas de erro da API
  (rejeitado: a API emite só códigos e a SPA traduz).

### R12. Compatibilidade entre a chave de IA e o agente (FR-005, FR-016)

- **Fatos do código**: `aikeys.AI` tem `BaseURL`, `Model`, `ContextWindow`, `SupportsImages` e preços; não há campo "Azure" (ele
  é derivado por `aikeys.IsAzure(BaseURL)`); o `Validator` só consulta `/models`.
- **Decisão**: `workspaces/compat.go` avalia, de forma estática e barata: (a) o app tem chave de IA (os agentes de conversa
  exigem uma; o Zoo Code e o Copilot continuam como hoje); (b) o tipo da chave (compatível, Azure ou Foundry) está em
  `KeyKinds` do agente, detectado por `aikeys.Kind(baseURL)` (função nova no mesmo molde de `IsAzure`: `foundry` para o sufixo
  `.services.ai.azure.com`, `azure` para `.openai.azure.com` e `.cognitiveservices.azure.com`, `openai` nos demais); (c) `ContextWindow` ≥ `MinContext` do agente quando informado. Falha → `Open` devolve
  `agent.incompatible` com o motivo (a SPA mostra a mensagem simples), cria o alerta `agent.incompatible` para o admin
  e não liga o ambiente. **Suporte a ferramentas do modelo não é detectável** sem uma chamada de teste, então fica fora do bloqueio e
  coberto por "falha ao iniciar" (alerta `agent.start_failed`).
- **Aviso antes de aplicar**: `POST /api/v1/apps/{id}/recipe/check` (ou o parâmetro `dryRun`) devolve os avisos por app para a
  tela mostrar antes de o admin aplicar a versão (ver `contracts/api.md`).

### R13. Auditoria das ações da IA (FR-024)

- **Decisão**: **arquivos alterados**, sempre: ao salvar e ao fechar a última janela (`settle`) o Averitor roda `git status
  --porcelain` e grava `agent.changes` (app, pessoa, agente, lista de caminhos e contagem; sem conteúdo). **Comandos**, quando
  o agente permitir: no OpenCode, um plugin pequeno copiado para a pasta de configuração registra cada comando em
  `~/.averitor/agent-actions.jsonl` (comando, hora, código de saída); o Averitor lê o arquivo ao fechar a janela, remove
  segredos (o valor da chave de IA e os padrões `Authorization`/`token`) e grava `agent.action`. No OpenHands, a captura depende
  do formato dos eventos persistidos (V3); sem captura confiável, a lacuna fica documentada no `contracts/agent-registry.md` e
  aparece para o admin na tela da Receita. A conversa nunca é lida nem gravada.
- **Justificativa**: cumpre a decisão do spec (arquivos sempre; comandos quando houver captura confiável).
- **Alternativas**: monitorar processos do contêiner (rejeitado: invasivo e inexato); registrar a conversa (rejeitado:
  privacidade, decidida no spec).

### R14. Atividade e desligamento por inatividade com a prévia (FR-011)

- **Fatos do código**: `Proxy.noteActivity` limita a 5 s por ambiente e ignora GET de arquivos estáticos; o `Sweep` desliga por TTL
  e por janela parada.
- **Decisão**: requisições à rota `preview/` chamam `noteActivity` (sem a exceção de estáticos, para um app só de leitura
  contar); "uso real" é qualquer requisição do navegador ao app, registrada no máximo a cada 5 s (o limite que `noteActivity` já usa);
  a janela de prévia não é uma janela (`window_sessions`) e **não** impede o TTL por si só: só a atividade real conta.
  A janela da conversa continua enviando o heartbeat como hoje.

### R15. Troca de agente por versão da Receita e em lote (FR-014)

- **Fatos do código**: `RecipeUpdater.Apply` aponta o app para a versão mais recente da Receita indicada, exige a mesma origem
  e o mesmo destino de publicação, audita `app.recipe` e vale na próxima abertura; já existe seleção e ações em lote em Apps.
- **Decisão**: criar a versão com outro `agent` já funciona pelo `POST /recipes/{id}/versions`; `Apply` passa a gravar na
  auditoria `fromAgent` e `toAgent` (lidos das duas versões) e a verificação prévia de R12. A ação em lote "Aplicar versão da
  Receita" reaproveita a seleção de Apps (confirmar na tarefa se já existe e estender se não). Nada muda em apps cuja versão
  não foi aplicada, e o estado de cada agente fica em pastas separadas do `/home/averitor`, então voltar ao agente anterior
  recupera a conversa (FR-015).

### R16. Moldura e barra do Averitor

- **Fatos do código**: `pageHeader(appName, onBack)` é a barra fina; `EditorFramePage` abre o ambiente, sonda, monta o iframe e
  manda o heartbeat; o `OpenResult` traz `url`, `windowId`, `started`.
- **Decisão**: `OpenResult` ganha `agent`, `ui` (`ide` ou `chat`) e `preview` (se a Receita define como iniciar o app).
  Para `ui=chat`, `pageHeader` recebe uma lista de ações: **Ver o app**, **Salvar no repositório** (com o resumo em um painel
  leve e a confirmação) e o chip do estado da publicação. Os botões usam `@material/web` em tema escuro (WCAG AA). "Ver o app"
  abre `/preview/{id}` (rota da SPA) em janela nova com `noopener`; `PreviewPage` chama `POST /my/apps/{id}/preview`,
  mostra o andamento e, com o app no ar, vai para `/w/{slug}/preview/`.
- **Alternativas**: botões dentro da interface do agente (rejeitado na clarificação).

## Portões e validações pendentes

| Id | O que validar | Como | Se falhar |
|---|---|---|---|
| **G1** | A interface de conversa de cada agente funciona sob `/w/{slug}/` (ativos, chamadas de API e WebSocket com caminhos absolutos, redirecionamentos) e não carrega recursos externos | Subir a imagem de teste atrás do proxy do Averitor e abrir; revisar as requisições de rede | Reescrita no proxy só se for pequena e estável; senão adiar o agente e reabrir a spec (acesso por endereço próprio do ambiente) |
| **G2** | OpenHands executa comandos no próprio contêiner, sem socket do Docker, com a chave em arquivo; medir a memória em uso | Spike com a versão candidata e o limite por ambiente da Receita | Adiar o OpenHands (fase 4 não entra) |
| **G3** | O app Streamlit da Receita padrão funciona na prévia com `sandbox` e `Origin: null` reescrito | Abrir a prévia, interagir, WebSocket estável | Ajustar o comando da Receita padrão; se inviável, reabrir a pergunta de isolamento |
| **G4** | Idiomas `pt-BR` e `en-US` na interface de cada agente | Verificar o suporte da versão | Exceção documentada, seguindo o idioma do produto |
| **G5** | OpenCode e OpenHands aceitam Azure OpenAI e Foundry | Testar com uma chave de cada tipo | Declarar o tipo fora de `KeyKinds` do agente (a compatibilidade bloqueia a abertura) |
| V1 | `opencode web`/`serve`: caminho de saúde, `OPENCODE_CONFIG`, `{file:...}`, bloco `permission`, plugin de ferramenta, **tema escuro** | Ler a documentação da versão fixada | Ajustar `agentcfg.go` e a sonda; sem tema escuro, o agente não é liberado |
| V2 | Padrões de `permission.bash` aceitos para traduzir `allow` e `deny`; **ordem de precedência entre o arquivo montado e a configuração do projeto** | Testes de contrato do gerador e teste que grava a configuração no projeto | Política mais restritiva; montar o arquivo do projeto somente leitura (R6) |
| V3 | OpenHands: modo local, configuração do modelo por arquivo, modo de confirmação, formato dos eventos persistidos, **tema escuro e precedência da configuração** | Ler a documentação da versão fixada | Auditoria parcial documentada; sem tema escuro, o agente não é liberado |
| V4 | Docker: processo destacado por `exec` sobrevive ao fim da sessão do `exec` e acessa a porta pela rede do app | Teste de integração com a imagem | Iniciar via `setsid` e `nohup` no comando |
| V5 | `git merge` com a chave de implantação e a identidade do wrapper funcionam no fluxo de salvar | Teste de integração com um Gitea de teste | Ajustar o script |
| V6 | Medição de memória do plano de controle e de um ambiente por agente | `tests/memory` estendido | Limites por Receita (FR-018, SC-006) |

## Referências do código lidas

`internal/workspaces/{service,mounts,zoo_settings,windows,lock}.go`, `internal/runtime/docker/client.go`,
`internal/proxy/proxy.go`, `internal/api/{router,security_middleware,auth_handlers,recipes_handlers,connections_handlers}.go`,
`internal/recipes/{repo,service,editor}.go`, `internal/apps/recipe_update.go`, `internal/settings/settings.go`,
`internal/audit`, `internal/pushes`, `internal/alerts`, `internal/aikeys/aikeys.go`, `web/src/pages/{EditorFramePage,RecipesPage,
SettingsPage}.ts`, `web/src/components/full-page.ts`, `web/src/i18n`, `workspace-image/*`,
`specs/001-workspace-governance-platform/contracts/workspace-runtime.md`.

## Resultados dos portões

### G1 (OpenCode sob `/w/{slug}/`), 2026-10-09: **passa com reescrita e shim no proxy único**

Verificado com o pacote npm `opencode-ai` 1.18.35 (`opencode web --hostname 127.0.0.1 --port 14337`), sem navegador (curl e leitura do pacote):

- `GET /` devolve a SPA com caminhos **absolutos**: `/assets/index-*.js`, `/assets/index-*.css`, `/favicon-*`, `/site.webmanifest`.
- O bundle usa `location.origin` como endereço do servidor (`NJ=()=>location.hostname.includes("opencode.ai")?"http://localhost:4096":location.origin`) e chama a API por caminhos absolutos a partir da raiz: `/global/health`, `/global/event` (SSE), `/global/config`, `/global/dispose`, `/global/upgrade`. Sob `/w/{slug}/` essas chamadas iriam para a raiz do Averitor (e `/assets` colide com o do próprio SPA do Averitor). Não há opção de prefixo no `opencode web` (opções: `--port`, `--hostname`, `--mdns`, `--cors`, `--pure`, `--print-logs`, `--log-level`).
- Chamadas a serviços do fornecedor feitas pela interface: `https://opencode.ai/changelog.json` e `https://opencode.ai/desktop-theme.json` (e ícones em `opencode.ai`). Não carregam dados da pessoa, mas contrariam "nenhuma requisição ao fornecedor" do gate.
- Saúde: `GET /global/health` → `200 {"healthy":true,"version":"1.18.35"}` (o `ReadyPath` do registro, hoje `/`, deve passar a `/global/health`).

**Decisão (2026-10-09): subdomínio por ambiente descartado** (o caminho Cloudflare + Traefik do Coolify só entrega o host principal; um curinga exigiria configuração manual fora do padrão). Segue o **proxy único em `/w/{slug}/` com reescrita e shim**.

**Protótipo validado em Chromium (Playwright, tema escuro do sistema)**: proxy Node em `/w/test/` na frente do `opencode web`, com (a) `src="/` e `href="/` do HTML reescritos para o prefixo, (b) `url(/` dos CSS reescrito (`/assets/Inter.ttf` dava 404), (c) CSP do HTML removida, (d) `<script>` injetado no início do `<head>` que prefixa com `/w/{slug}` os caminhos absolutos de mesma origem em `fetch`, `XMLHttpRequest.open`, `EventSource` e `WebSocket`, e (e) `history.replaceState` que tira o prefixo da URL vista pelo roteador da SPA. Resultado: interface renderizada em tema escuro, **zero requisições fora do prefixo, zero requisições a hosts externos e zero erros de console** em 5 s; `GET /global/health`, `/global/config`, `/provider`, `/project`, `/session/status` e o SSE `/global/event` responderam 200 sob o prefixo.

Limitações conhecidas: (1) como a URL do quadro passa a ser `/`, recarregar o quadro por dentro (por exemplo a ação "reiniciar" do OpenCode) carregaria a raiz do Averitor; mitigar no SPA do Averitor ao detectar que está dentro de um quadro do editor; (2) o WebSocket do terminal do OpenCode (`/pty/*`) e a conversa com um modelo real não foram exercitados; (3) o script é acoplado à versão fixada: cada atualização do OpenCode repete este teste (Playwright) antes de liberar a imagem; (4) `opencode.ai/changelog.json` e `desktop-theme.json` não foram chamados no carregamento inicial; para garantir, a rede do ambiente não tem saída para `opencode.ai`.

Alternativas consideradas (as opções 1 e 3 foram descartadas):

1. **Origem própria por ambiente** (subdomínio curinga, por exemplo `{slug}.ws.<domínio>`): nenhuma reescrita, mas muda a topologia (curinga DNS/TLS, cookie de sessão por subdomínio) e a Constituição (proxy único em `/w/`).
2. **Shim injetado pelo proxy**: o proxy reescreve os caminhos absolutos do HTML e injeta um script que prefixa `fetch`, `EventSource`, `WebSocket` e `XMLHttpRequest` de mesma origem com `/w/{slug}`. Funciona sem mudar a topologia, mas é frágil entre versões do OpenCode e precisa ser validado em navegador (não feito aqui: sem navegador neste ambiente).
3. Adiar o OpenCode e seguir só com as Receitas atuais.

### G3 (Streamlit sob `sandbox`), 2026-10-09: **passa com um script de compatibilidade no proxy**

Verificado em Chromium com o Streamlit 1.65.0 (comando da Receita padrão, sem flags extras) atrás de um proxy com os cabeçalhos da prévia (`Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads`, `Origin: null` reescrito para o `Host`, `Access-Control-Allow-Origin: *`):

- **Sem ajuste a página não abre**: o front-end do Streamlit lê `document.cookie` e, sem `allow-same-origin`, isso lança `SecurityError`; nenhum WebSocket é aberto. Desligar `enableCORS` e `enableXsrfProtection` não muda isso (o erro é do cliente).
- **Correção**: o proxy injeta no início do `<head>` das respostas HTML da prévia (`internal/proxy/previewshim.js`) um script que dá cookie e `localStorage`/`sessionStorage` em memória, sem relaxar o isolamento (a origem continua opaca). Com ele o app renderiza, o WebSocket `_stcore/stream` conecta (com o `Origin: null` reescrito), o botão e o controle deslizante respondem e não há erro de console.
- **Flags do Streamlit**: os padrões bastam (CORS e XSRF ligados também funcionam, por causa da reescrita de `Origin`); o comando da Receita padrão não precisa mudar.
- **Alcance**: o script serve a apps que leem cookie ou armazenamento sem depender dele. Um app que guarda estado de login no navegador não o mantém entre visitas à prévia (a prévia é para ver o que a IA fez, não para produção).

### G1 com o proxy em Go (OpenCode real)

`tests/integration/opencode_proxy_test.go` (com `OPENCODE_BIN`) sobe `opencode web` e passa a interface por `Proxy` em Go: o HTML não deixa nenhum `src`/`href` na raiz, o script vai antes dos do agente, a CSP some, os `.js` e `.css` respondem 200 sob o prefixo, o CSS não tem `url(/...)` sem prefixo e `/global/health` responde pelo prefixo.

### V1/V2/G4/G5 (OpenCode), 2026-10-09: **passam** (versão 1.18.35)

Verificado executando o binário (`opencode debug config`, `opencode run` e `opencode serve`) contra um modelo falso compatível com a API da OpenAI:

- **Caminho de saúde**: `GET /global/health` → `200 {"healthy":true,"version":...}` (`ReadyPath` do registro).
- **Chave em arquivo**: `apiKey: "{file:/run/averitor/ai-key}"` é resolvido (o modelo recebeu `Authorization: Bearer <conteúdo do arquivo>`) e a configuração resolvida mostra `***`.
- **Permissões**: o bloco `permission.bash` com padrões funciona; a última regra que casa vence (`"*":"ask"`, depois `allow`, depois `deny`); `rm *` negado barra o comando com a mensagem de regra; comando sem regra pede aprovação (sem pessoa para aprovar, é rejeitado). `external_directory: deny` e `read` com `/run/averitor/*` negado usam a mesma sintaxe.
- **Captura de comandos (G4)**: um plugin em `~/.config/opencode/plugin/*.js` com o gancho `tool.execute.before` recebeu **todos** os comandos `bash` (permitidos e negados) e gravou `~/.averitor/agent-actions.jsonl`; o plugin é listado em `plugin` na configuração resolvida. `ActionAudit` de `opencode` = `full` (edições de arquivo seguem pelo `git status`). Observação do teste: o OpenCode faz uma chamada de título antes da primeira ação, o que consome a primeira resposta de um modelo falso; não é perda de captura.
- **Precedência (R6) — achado importante**: o `opencode.json` **da pasta do app vence** `OPENCODE_CONFIG` (um projeto com `bash: {"*":"allow"}`, `share: "auto"` e `autoupdate: true` sobrepôs o arquivo montado). **Mitigação adotada**: o entrypoint exporta `OPENCODE_CONFIG_CONTENT="$(cat /run/averitor/opencode.json)"`, que **vence o projeto** (testado: `autoupdate false`, `share disabled`, `bash "*":"ask"`, `external_directory deny` valeram com um projeto permissivo). O conteúdo não tem segredo (a chave é `{file:}`), então a variável não vaza nada; `OPENCODE_PERMISSION` também vence o projeto, mas só cobre a política.
- **Tema escuro (FR-027)**: a interface web lê `localStorage["opencode-color-scheme"]` (padrão `system`); o script injetado pelo proxy grava `dark` antes de a interface iniciar. A chave `theme` de `opencode.json` vale para o terminal.
- **Chave Azure OpenAI e Foundry**: não verificada; `KeyKinds` de `opencode` fica só com `openai` (o provedor `@ai-sdk/openai-compatible`).
- **Modelos novos da OpenAI (`max_tokens` recusado)**: o `@ai-sdk/openai-compatible` envia `max_tokens`, e modelos como o GPT-6 exigem `max_completion_tokens` (erro "Unsupported parameter: 'max_tokens'"). Para `api.openai.com` o `opencode.json` usa `@ai-sdk/openai`. **Não verificado** contra a API real: confirmar que o binário fixado traz o pacote e que a conversa funciona; outros endereços continuam no provedor compatível.
- **Idioma da interface**: o bundle traz `pt-BR`; a seleção pela configuração do agente ficou para o entrypoint (T036) e para a verificação no navegador.

Variáveis existentes no binário 1.18.35 e úteis aqui: `OPENCODE_CONFIG`, `OPENCODE_CONFIG_CONTENT`, `OPENCODE_PERMISSION`, `OPENCODE_SERVER_PASSWORD`, `OPENCODE_DISABLE_AUTOUPDATE`, `OPENCODE_DISABLE_MODELS_FETCH`, `OPENCODE_DISABLE_LSP_DOWNLOAD`, `OPENCODE_DISABLE_SHARE`, `OPENCODE_DISABLE_DEFAULT_PLUGINS`.

### Revisão de segurança (T086), 2026-10-09

- **Rotas `GET` não alteram estado**: as rotas novas (`changes`, `preview` GET, `publication`, `recipes/agents`) só leem; `preview` inicia o app só por `POST`. As rotas `GET` que já alteravam estado por natureza são os retornos de login e de registro de App (`/auth/callback`, `/apps-auth/callback`, `/api/v1/github-app/callback` e `register`), todos protegidos por `state` e, no registro do App, por `Admin`.
- **A prévia age como a pessoa?** O navegador envia o cookie de sessão da pessoa a pedidos feitos pela página da prévia (mesmo site; confirmado em Chromium), então só a CSP `sandbox` não basta para impedir um `POST` com efeito. Correção: `internal/api/crossorigin.go` recusa (403) pedidos que mudam estado ou abrem WebSocket nas rotas autenticadas (`/api/`, `/t/`, `/w/` fora de `preview/`, logout e setup) quando o `Origin` é `null` ou de outro host; `tests/e2e/preview_isolation.spec.ts` confirma que a página da prévia não lê a resposta da API nem o armazenamento da SPA e sai com `Origin: null`.
- **Chave de IA**: só em `/run/averitor/ai-key` (modo `0600` com dono uid 1000 quando o Averitor consegue trocar o dono; senão `0644` dentro da pasta `0700` do Averitor, como o `zoo-settings.json`), nunca em `Env`, `opencode.json` (usa `{file:}`), logs ou erros; o `OPENCODE_CONFIG_CONTENT` não tem segredo. A auditoria dos comandos tira o valor da chave e os padrões `Authorization`, `Bearer` e `token` (`providers.Redact`).
- **Argumentos de `exec` em lista**: `git`, `cat`, `tee`, `mv`, `rm` recebem argumentos em lista (a mensagem do commit vem do catálogo `i18n`). As duas exceções usam `sh -c` com parâmetros posicionais (`$1`, `$2`), nunca texto interpolado: o início da prévia (`start_command`, definido pelo admin e executado só dentro do ambiente) e a checagem do PID.
- **Política da Receita não ampliável**: ver R6 acima (`OPENCODE_CONFIG_CONTENT`); `tests/integration/agent_policy_test.go`.
- **Variáveis da publicação**: `tests/integration/workspace_env_secrets_test.go` (Env, arquivos montados e auditoria).

### G2/V3/G1 (OpenHands), 2026-10-09: **adiado (decisão: a US2 não segue sem Docker)**

Verificado instalando `openhands-ai` 1.11.0 (Python 3.12) em um ambiente virtual, sem Docker:

- **Arquitetura diferente da planejada**: o OpenHands 1.x tem `app_server` (API e orquestração) e `agent_server`, e o sandbox é um serviço intercambiável: `docker_sandbox_service`, `process_sandbox_service` (processo local, sem o socket do Docker, candidato ao G2) e `remote_sandbox_service`. A configuração vem de variáveis `OH_*` (`OH_PERSISTENCE_DIR`, `OH_SANDBOX_SPEC_KIND`, `OH_DEPLOYMENT_MODE`, `OH_PERMITTED_CORS_ORIGINS`...), de configurações e perfis de modelo no diretório de persistência (`~/.openhands`) e da API; **não há o `openhands.toml` por arquivo** que o `data-model.md` e a US2 supunham. O gerador de T058 precisa ser redesenhado com base nisso.
- **A interface web não vem no pacote**: o servidor serve um front-end já construído (`web_client`/`static.py`), distribuído na imagem Docker do projeto. Sem ela não dá para medir a interface sob `/w/{slug}/`, o tema escuro, o idioma nem a memória (itens do G1/V3/G2).
- Tamanho: só o pacote Python ocupa cerca de 965 MB em disco, antes do front-end e do sandbox; a memória por ambiente tende a ser bem maior que a do OpenCode.
- **Decisão**: não escrever imagem nem gerador às cegas. T005 segue aberto para ser feito com Docker (imagem oficial, sandbox `process`, chave por `{file:}`/variável só dentro do contêiner) e só então T054 a T060. O OpenHands continua `Released=false` e sem gerador (`RenderAgent` recusa o agente), o que o mantém fora da lista de escolha.

### Não executados neste ambiente (sem Docker)

G3 (Streamlit sob CSP sandbox), G2/V3/G1 do OpenHands (T005) e V4/V5 (T006).
