# Instruções da IA: blocos e stacks

O AGENTS.md de cada ambiente é montado pelo Craftero a partir de blocos (`internal/prompts`), e não digitado inteiro na Receita.

## Ordem de montagem

1. **Núcleo** (`blocks/core.md`): regras do ambiente que não dependem da Receita (testes locais, segredos, `compose.yaml`, MEMORY.md). Sempre presente.
2. **Perfil** (`blocks/profile/<id>.md`): como falar com a pessoa. Hoje: `leigo` e `avancado`.
3. **Fluxo** (`blocks/workflow/<id>.md`): como testar e publicar. Hoje: `publicar-direto`.
4. **Stack** (`stacks/<id>/instructions.md`): instruções técnicas da tecnologia do app. Hoje: `streamlit`.
5. **Instruções da Receita**: o texto livre do admin, sob o título "Instruções desta Receita".
6. **Este app**: nome e pasta de trabalho.

Nos agentes de conversa (OpenCode, OpenHands) a plataforma ainda acrescenta, no fim, o apêndice com idioma e botões do Craftero.
O uso dos botões Pré-visualizar, Publicar alterações e Variáveis é fixo (núcleo e apêndice) e não precisa estar no texto da Receita. Um texto livre de exemplo está em [agents-exemplo.md](agents-exemplo.md).
`{{preview.port}}` e `{{app.name}}` são trocados nos blocos da plataforma, não no texto livre.

## Na Receita

Cada versão guarda `stack`, `prompt_profile` e `prompt_workflow`. Se algum for escolhido, os vazios recebem `leigo` e `publicar-direto`.
Com todos vazios, a versão usa só o texto livre (`agents_md`) como AGENTS.md, como antes.
No formulário, "Ver instruções completas" mostra o texto montado (`POST /api/v1/recipes/prompt-preview`; as opções vêm de `GET /api/v1/recipes/prompt-blocks`).

Uma stack também fornece o que a versão deixar em branco: arquivos iniciais, comando e porta da prévia. O que o admin preencher vale.
Trocar a stack de uma Receita existente não substitui arquivos já gravados; esvazie a lista de arquivos para a nova stack preencher.

## Acrescentar uma stack

1. Crie `internal/prompts/stacks/<id>/` com:
   - `stack.json`: `{"startCommand": "... {{preview.port}} ...", "previewPort": 8501}`.
   - `instructions.md`: começa com `## Stack: <nome>` e diz como rodar, testar e organizar o app.
   - `files/`: arquivos iniciais do repositório. Precisa incluir `compose.yaml` e nunca `AGENTS.md`.
2. Acrescente os textos `recipes.stack.<id>` em `web/src/i18n/pt-BR.json` e `en-US.json`.
3. Se a stack precisar de pacotes na imagem, coloque-os em `workspace-image/Dockerfile.base`, para que todos os ambientes compartilhem as mesmas camadas.

Perfis e fluxos novos seguem o mesmo caminho: um arquivo `.md` em `blocks/profile/` ou `blocks/workflow/` e as chaves `recipes.profile.<id>` ou `recipes.workflow.<id>`.

## Limitações

- Os blocos não têm versão: ao editar um bloco, todos os apps que o usam recebem o texto novo na próxima vez que o ambiente ligar.
- Os blocos estão só em português.
