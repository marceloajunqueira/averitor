# Instruções da IA: blocos e stacks

O AGENTS.md de cada ambiente é montado pelo Averitor a partir de blocos (`internal/prompts`), e não digitado inteiro na Receita.

## Ordem de montagem

1. **Núcleo** (`blocks/core.md`): regras do ambiente que não dependem da Receita nem da stack (apresentação do agente e idioma, MEMORY.md, testes locais, botões da barra do topo, segredos, `compose.yaml`). Sempre presente.
2. **Perfil** (`blocks/profile/<id>.md`): como falar com a pessoa. Hoje: `leigo` e `avancado`.
3. **Fluxo** (`blocks/workflow/<id>.md`): como testar e publicar. Hoje: `publicar-direto`.
4. **Opções** (`blocks/option/<nome>/<valor>.md`): itens do fluxo normal que o admin liga ou desliga em listas. Hoje: `reuse` (padrão `avaliar`), `autonomy` (`confirmar`), `tests` (`automatizados`) e `docs` (`completa`). O valor `nenhum` é sempre válido e não acrescenta texto; em `docs` ele quer dizer "somente README e memória" (o README.md é sempre obrigatório, no núcleo) e `completa` pede ainda `docs/requisitos.md`, `docs/manual-de-uso.md` e `docs/integracoes.md`.
5. **Stack** (`stacks/<id>/instructions.md`): instruções técnicas da tecnologia do app. Hoje: `streamlit` (a padrão, sempre a primeira da lista) e `react` (React + TypeScript com Vite e servidor Express, para quem tem conhecimento técnico).
6. **Identidade visual** (`blocks/visual-identity*.md`): só quando a Receita marca "Seguir a identidade visual da empresa". Traz a cor principal e o caminho do logotipo da personalização (Configurações).
7. **Instruções da Receita**: o texto livre do admin, sob o título "Instruções desta Receita". É só para o que for realmente extra; o que faz parte do fluxo normal tem lista própria.
8. **Este app**: nome e pasta de trabalho.

**Em todo AGENTS.md, de qualquer agente e de qualquer Receita (inclusive as de texto livre)**, a plataforma acrescenta no fim a seção
"Testes com cenários reais (sempre)" (chave `agents.tests` em `internal/i18n/catalogs/`, aplicada por `workspaces.WithTestRules`): a IA deve
construir e executar o máximo de testes possível, usando o app de verdade no Chromium que já vem na imagem (Playwright com `channel: 'chrome'`,
Selenium ou `chromium --headless`), guardar os testes em `tests/`, documentá-los no README.md e registrar no MEMORY.md o que foi validado.
Logo depois vem a seção "Memória e disco (cuidado redobrado)" (chave `agents.resources`, no mesmo `WithTestRules`): a IA deve encerrar processos e navegadores ao terminar, rodar uma instância e testes com pouco paralelismo, não instalar nem baixar o que não usa, não guardar vídeos/*traces*/arquivos grandes e conferir `free -m`/`du -sh`. Ao ligar, a plataforma acrescenta a essa seção os **limites reais do ambiente** (chave `agents.limits`: memória, CPU e disco da Receita com o override do app) e pede para ficar abaixo de 70%.
Essas seções valem sobre o texto da Receita; a opção `tests` abaixo só acrescenta o pedido de testes das regras de negócio e fica redundante.
As stacks `streamlit` (pytest e Playwright para Python) e `react` (Vitest e `@playwright/test`) trazem o passo a passo da própria tecnologia.

Nos agentes de conversa (OpenCode) a plataforma ainda acrescenta, depois dessa seção, o apêndice com idioma e botões do Averitor.
O uso dos botões da barra do topo é fixo (núcleo e apêndice) e não precisa estar no texto da Receita. Um exemplo de instruções realmente extras está em [agents-exemplo.md](agents-exemplo.md).

Marcadores trocados nos blocos da plataforma (nunca no texto livre da Receita):

- `{{preview.port}}` e `{{app.name}}`: porta da prévia da stack e nome do app.
- `{{language}}`: nome do idioma do sistema ("português do Brasil", "English"). A frase "Você é um Agente de Software. Responda sempre em ..." faz parte do núcleo, então não precisa ser repetida no texto da Receita.
- `{{button.preview}}`, `{{button.publish}}` e `{{button.variables}}`: nomes dos botões da barra do topo no idioma do sistema (chaves `prompt.button.*` em `internal/i18n/catalogs`).

## Idioma

O idioma do sistema é uma preferência de cada pessoa, guardada no perfil dela (`users.language`). No primeiro acesso a tela usa o idioma do navegador (inglês se não houver catálogo) e já o grava; o seletor ao lado do nome, no menu lateral, troca e grava de novo (`PUT /api/v1/me/language`).
O AGENTS.md é montado quando o ambiente liga, no idioma de quem o liga (sem preferência, vale o idioma padrão das Configurações). Os textos dos blocos continuam em português; só o idioma de resposta e os nomes dos botões seguem o idioma do sistema.

## Identidade visual

Com a opção marcada, a versão da Receita (`visual_identity`) faz duas coisas, sempre a partir da personalização em Configurações (cor principal e logotipo):

- **Modelo inicial do app:** ao criar o app, o logotipo vai para a pasta `logoDir` da stack (`brand/` no Streamlit, `public/brand/` no React) e os arquivos de `stacks/<id>/branded/` trocam os de mesmo caminho em `files/`. Neles, `{{brand.color}}` e `{{brand.logo_file}}` são trocados pelos dados da marca. Sem logotipo, só a cor entra.
- **Instruções da IA:** a seção "Identidade visual da empresa" cita a cor e o caminho do logotipo no repositório, e pede que a IA siga esse padrão em todas as telas novas.

## Na Receita

Cada versão guarda `stack`, `prompt_profile`, `prompt_workflow`, `prompt_options` (JSON nome -> valor) e `visual_identity`. Se algum for escolhido, perfil e fluxo vazios recebem `leigo` e `publicar-direto`, e as opções vazias recebem o padrão de cada uma.
Com tudo vazio, a versão usa só o texto livre (`agents_md`) como AGENTS.md, como antes.
No formulário, "Ver instruções completas" mostra o texto montado (`POST /api/v1/recipes/prompt-preview`; as listas vêm de `GET /api/v1/recipes/prompt-blocks`).

Uma stack também fornece o que a versão deixar em branco: arquivos iniciais, comando e porta da prévia. O formulário não edita os arquivos iniciais: com uma stack escolhida ele envia a lista vazia, então eles são sempre o modelo padrão da stack. Receitas antigas, sem stack, mantêm os arquivos que já têm.

## Acrescentar uma stack

1. Crie `internal/prompts/stacks/<id>/` com:
   - `stack.json`: `{"startCommand": "... {{preview.port}} ...", "previewPort": 8501, "logoDir": "brand"}` (`logoDir` é onde o logotipo da empresa fica no repositório; sem ele a stack não recebe logotipo).
   - `instructions.md`: começa com `## Stack: <nome>` e diz como rodar, testar e organizar o app.
   - `files/`: arquivos iniciais do repositório. Precisa incluir `compose.yaml` e nunca `AGENTS.md`. Arquivos que começam com ponto (como `.gitignore`) também valem.
   - `branded/` (opcional): versões dos arquivos que mudam com a identidade visual (cor, nome, logotipo).
2. Acrescente os textos `recipes.stack.<id>` em `web/src/i18n/pt-BR.json` e `en-US.json`.
3. Se a stack precisar de pacotes na imagem, coloque-os em `workspace-image/Dockerfile.base`, para que todos os ambientes compartilhem as mesmas camadas.

Perfis e fluxos novos seguem o mesmo caminho: um arquivo `.md` em `blocks/profile/` ou `blocks/workflow/` e as chaves `recipes.profile.<id>` ou `recipes.workflow.<id>`.
Valores novos de uma opção são um arquivo `.md` em `blocks/option/<nome>/` e a chave `recipes.option.<nome>.<valor>`; uma opção nova precisa entrar em `optionDefaults` (`internal/prompts/prompts.go`) e ganhar a chave `recipes.option.<nome>` com o valor `nenhum`.

## Node.js no ambiente

A stack `react` precisa de Node.js e npm, que a imagem base (`workspace-image/Dockerfile.base`) copia da imagem oficial `node`. O `package.json` do app é instalado como o `requirements.txt`: ao ligar o ambiente (`lib/common.sh`) e antes de cada prévia (`depsScript`), só quando o `package.json` ou o `package-lock.json` muda; o andamento aparece em `~/.averitor/deps.status`.
A prévia do app é servida sob um endereço com prefixo e o proxy o remove antes de chegar ao app, então o modelo do React usa `base: './'` e chamadas relativas (`fetch('api/health')`).

## Spec Kit nos ambientes

A imagem do editor traz o Spec Kit pronto em `/opt/speckit` (cópia de `workspace-image/speckit`), em três partes: `common/.specify` (modelos e scripts, com a constitution em branco), `copilot/.github/skills` (comandos do chat do Copilot) e `zoo/.roo/commands` (os mesmos comandos no formato do Zoo Code, gerados a partir das skills; chamam-se `/speckit-plan` etc.). Ao ligar o ambiente, o entrypoint copia para a pasta do app os modelos e os comandos do agente da Receita, cada parte uma única vez (só se ainda não existir). Depois disso os arquivos são do app: entram na publicação e podem ser editados. Para atualizar a cópia da imagem, gere o Spec Kit com `specify init --here` num repositório limpo e refaça as três partes. Os comandos de skills exigem um code-server com VS Code recente; a imagem instala a versão mais recente, ou a do build-arg `CODE_SERVER_VERSION`.

## O que a pessoa pode configurar nos ambientes com editor

O `settings.json` do editor é regerado a cada ligação, mas as chaves que a pessoa mudou nele são mantidas (as que diferem do que o Averitor gerou da última vez, em `~/.averitor/settings.generated.json`). O que o agente e a Receita definem, como a trava de IA no Zoo Code, sempre vale sobre o que a pessoa escreveu. Se o arquivo tiver comentários ou não for um JSON válido, as mudanças dele não são mantidas. MCP, comandos e skills da pessoa ficam em arquivos próprios (`mcp.json`, `.roo/`, `.github/skills`) e não são tocados.

## Limitações

- Os blocos não têm versão: ao editar um bloco, todos os apps que o usam recebem o texto novo na próxima vez que o ambiente ligar.
- Os blocos estão só em português: o idioma de resposta e os nomes dos botões seguem o idioma do sistema, mas o texto das instruções não é traduzido.
