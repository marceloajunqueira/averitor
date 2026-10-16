# Contrato: Runtime do Workspace

Define o que o Averitor entrega ao contêiner do workspace e o que a imagem `averitor-workspace` deve fazer. O objetivo é que
o start seja rápido: a imagem é mínima (Python, git e o editor) e nada é baixado no start além do repositório e das
dependências Python do app, instaladas em segundo plano pelo entrypoint (FR-026d, Princípio VI).

## Contêiner

- O contêiner existe só com o ambiente ligado: é criado ao iniciar e removido ao parar (o estado fica no diretório do app).
- Nome: `averitor-ws-{appId}`; **rede própria** `averitor-net-{appId}` (bridge com saída para a internet), criada ao iniciar e
  removida ao parar, na qual só esse contêiner e o Averitor estão conectados; sem portas publicadas no host; o proxy acessa
  `:13337` por essa rede. Nenhum outro contêiner alcança o editor.
- Usuário `averitor` com `sudo` sem senha (root só dentro do ambiente, para instalar pacotes com apt; sem `no-new-privileges`), sem `--privileged`, sem socket do Docker e apenas com as capacidades necessárias ao apt/dpkg (`CHOWN`, `DAC_OVERRIDE`, `FOWNER`, `FSETID`, `SETUID`, `SETGID`, `SYS_CHROOT`, `KILL`, `AUDIT_WRITE`).
- O usuário `averitor` tem uid/gid 1000 (`AVERITOR_WORKSPACE_UID`). O diretório do app precisa pertencer a esse uid: o Averitor,
  que roda sem privilégios, cria e remove o diretório por um contêiner auxiliar de vida curta (usuário root, só com
  `CAP_CHOWN`, `CAP_DAC_OVERRIDE` e `CAP_FOWNER`, sem rede, com a mesma imagem do workspace). Os bind mounts usam o caminho do host informado em
  `AVERITOR_DATA_HOST_PATH` (o `/data` visto do host), não o caminho de dentro do contêiner do Averitor.
- Limites da Receita: `Memory`, `NanoCPUs` e limite de disco. O disco é verificado por medição de uso feita pelo agendador
  (ambientes ligados a cada 5 minutos e ao parar); acima do limite há o alerta `disk_limit` e o start é recusado, sem
  derrubar um ambiente em uso. Quota de projeto do sistema de arquivos é opcional, aplicada fora do Averitor e documentada.
- Dados do app em `/data/workspaces/{appId}/home` (bind mount em `/home/averitor`, todo o estado persistente do usuário), no mesmo
  `/data` do banco do Averitor.
- Rótulos `averitor.app`, `averitor.org`, `averitor.image` (para reconciliação após reinício do servidor).

## Montagens

| Destino no contêiner | Origem | Modo | Conteúdo |
|---|---|---|---|
| `/home/averitor` | diretório do app | leitura e escrita | repositório clonado, dados do code-server, extensões do usuário, conversa com a IA, chaves de implantação |
| `/home/averitor/{app}/AGENTS.md` | arquivo renderizado da Receita (blocos de `internal/prompts` + texto livre, ou só o texto livre em versões antigas) | **somente leitura** (`:ro`) | instruções da IA reaplicadas a cada start |
| `/run/averitor/zoo-settings.json` | arquivo temporário do Averitor | somente leitura (0644 dentro de `/data/run/{appId}`, pasta 0700 do Averitor, apagada ao parar; 0600 não serviria, pois o dono é o uid do Averitor e o editor roda como uid 1000) | configuração do Zoo Code (modelo da organização + política de aprovação da Receita) |
| `/run/averitor/deploy-key` | arquivo temporário do Averitor | somente leitura (mesma pasta e modo dos demais) | chave de implantação de escrita do app, copiada pelo entrypoint para `~/.ssh` (omitida quando o git usa o token HTTPS da pessoa) |

> **Emenda (spec 003)**: os agentes de conversa (`opencode`, `openhands`) têm imagem, arquivos montados (`ai-key`, `opencode.json`,
> `openhands.toml`), variáveis (`AVERITOR_LOCALE`, `AVERITOR_AGENT`) e entrypoints próprios, descritos em
> [`specs/003-openhands-opencode-support/contracts/workspace-runtime.md`](../../003-openhands-opencode-support/contracts/workspace-runtime.md).
> O que não está lá continua como neste documento.

O AGENTS.md não é commitado: o entrypoint o adiciona a `.git/info/exclude` (comportamento igual ao do sistema anterior). A Receita e os
arquivos iniciais nunca incluem `AGENTS.md`; se o repositório já o rastrear, o entrypoint usa
`git update-index --skip-worktree` para evitar conflito.

## Variáveis de ambiente

`AVERITOR_APP` (nome), `AVERITOR_REPO_URL`, `AVERITOR_LOCALE` (`pt-BR`), `AVERITOR_EDITOR_CONFIG` (JSON da Receita: tema,
extensões visíveis, itens ocultos). **Nenhuma** chave de IA nem token de organização em variável de ambiente.

## Entrypoint (`workspace-image/entrypoint.sh`)

1. Cria diretórios necessários no diretório do app (idempotente).
2. Instala a chave de implantação de escrita do repositório, se ainda não existir.
3. Obtém o repositório na primeira vez com `git init`, `git remote add`, `git fetch` e `git checkout` por SSH com a chave de
   escrita (não usa `git clone`, que falharia porque o AGENTS.md montado já existe na pasta).
4. Lê `AVERITOR_AGENT` (`zoo-code`, padrão, ou `github-copilot`, definido pelo campo `agent` do `editor_config` da Receita).
   Com o Zoo Code, o Averitor grava `/run/averitor/zoo-settings.json` a partir do modelo da Receita (`editor_config.zoo`, com
   placeholders `{{ai.apiKey}}` etc.) ou da política de aprovação; com o Copilot, não há esse arquivo, o chat próprio do
   code-server fica habilitado e a extensão Zoo Code sai da lista de extensões.
   Renderiza `settings.json` do code-server a partir de `AVERITOR_EDITOR_CONFIG` e aponta o Zoo Code para
   `/run/averitor/zoo-settings.json` (`zoo-code.autoImportSettingsPath`).
5. Se o repositório tem `requirements.txt`, instala as dependências em segundo plano com `pip install --user` (pacotes em
   `~/.local`, que persiste; o editor não espera). Só reinstala quando o hash do arquivo muda (`~/.averitor/requirements.sha256`);
   o andamento fica em `~/.averitor/deps.status` (`installing`, `done`, `failed`) e a saída em `~/.averitor/deps.log`.
6. Inicia `code-server --auth none --bind-addr 0.0.0.0:13337 --locale pt-br` com
   `--extensions-dir /home/averitor/.local/share/code-server/extensions` (extensões do usuário, no diretório do app),
   as extensões baseline da imagem (`/opt/extensions`, registradas em `extensions.json`) e
   `--user-data-dir /home/averitor/.local/share/code-server`. **Não** executa `apt`, `curl | sh`, nem instala extensões.

## Identidade do commit

- Ao adquirir o bloqueio, o Averitor executa no contêiner (via `exec`) a gravação de `/home/averitor/.averitor/identity`
  com `name` e `email` da pessoa que detém o bloqueio.
- `/usr/local/bin/git` (wrapper da imagem) lê esse arquivo nos comandos que gravam autoria (`commit`, `merge`, `rebase`,
  `cherry-pick`, `revert`, `am`, `pull`, `tag`, `stash`) e exporta `GIT_AUTHOR_*` e `GIT_COMMITTER_*`; sem o arquivo,
  usa a identidade do último detentor. O push usa a chave de implantação de escrita do repositório (Gitea e GitHub).

## Imagem (`workspace-image/Dockerfile`)

- Parte da base comum `workspace-image/Dockerfile.base` (`averitor-workspace-base`): Debian leve com `git`, `openssh-client`, `ripgrep`, `jq`,
  locale `pt_BR.UTF-8`, Python, Streamlit, usuário `averitor`, wrapper do `git` e `lib/common.sh`. A imagem do OpenCode usa a mesma base,
  então essas camadas são baixadas e guardadas uma vez só. Acima dela, esta imagem acrescenta o `code-server`.
- Extensões baseline pré-instaladas em `/opt/extensions`: `ZooCodeOrganization.zoo-code` e o pacote de idioma pt-BR.
- Ajustes aplicados no build: link do `ripgrep` esperado pelo Zoo Code, script de abertura automática do painel do Zoo Code
  em `workbench.html`, ocultar o chat nativo. Nada disso roda no start.
- Versionada (`averitor.image`); o start usa a versão fixada na configuração e não altera o diretório do app.

## Ciclo de vida

| Evento | Ação do Averitor |
|---|---|
| Criação do app | Cria o diretório do app e valida imagem e limites; não cria contêiner nem rede (Em pausa) |
| Abrir | Verifica capacidade e bloqueio; cria a rede, cria e inicia o contêiner, conecta o Averitor à rede; grava a identidade; libera o proxy |
| Última janela fecha | Inicia a contagem do TTL (`workspaces.ttl_started_at`) |
| TTL vence | Desconecta o Averitor, remove o contêiner e a rede (o diretório permanece) |
| Reinício do servidor | Reconcilia por rótulos; ambientes voltam ao estado correto sem recriar diretórios |
| Exclusão pelo admin | Remove o contêiner e a rede (se ligados) e, com confirmação, o diretório do app |

## Terminal

- Aberto via `docker exec` interativo com TTY no contêiner do app (`bash` como `averitor`), transportado por WebSocket.
- Só admin, ou membros da área quando `terminal_enabled` for verdadeiro; não usa o bloqueio, mas conta como janela ativa para o TTL.
