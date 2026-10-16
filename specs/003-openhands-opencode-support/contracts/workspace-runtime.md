# Contrato: emenda ao contrato de execução do ambiente (spec 001)

Altera [`specs/001-workspace-governance-platform/contracts/workspace-runtime.md`](../../001-workspace-governance-platform/contracts/workspace-runtime.md).
O que não está aqui continua como está (um contêiner e uma rede por app, uid 1000, `/home/averitor` persistente, sem porta
publicada, limites de recursos, rótulos e reconciliação).

## 1. Imagens

| Imagem (padrão, derivada de `AVERITOR_WORKSPACE_IMAGE`) | Agentes | `kind` |
|---|---|---|
| `averitor-workspace` | `zoo-code`, `github-copilot` | `ide` |
| `averitor-workspace-opencode` | `opencode` | `chat` |
| `averitor-workspace-openhands` | `openhands` | `chat` |

- Regra de escolha (`Version.ImageOr`): imagem da versão da Receita, se houver; senão a variável do agente
  (`AVERITOR_WORKSPACE_IMAGE_OPENCODE`, `AVERITOR_WORKSPACE_IMAGE_OPENHANDS`), se definida; senão o nome padrão com o sufixo do agente
  antes da etiqueta.
- Todas as imagens têm o rótulo `averitor.image` (versão do contrato), rodam como `averitor` (uid 1000) e **não** incluem o
  socket do Docker nem ferramentas de administração do contêiner.

## 2. Porta e prontidão

- Toda imagem serve a interface do agente em `0.0.0.0:13337` (`EditorPort` não muda).
- O Averitor considera o ambiente pronto quando `GET http://{contêiner}:13337{readyPath}` responde `2xx`; o proxy expõe isso como
  `GET /w/{slug}/_ready` (ver [api.md](api.md)). `readyPath` vem do registro: `/healthz` no code-server e `/global/health` no OpenCode.
- A porta de prévia (`preview_port`, da Receita) é aberta pelo **app**, não pelo ambiente; o Averitor só a alcança pela rede do app.

## 3. Variáveis de ambiente (acrescentadas)

| Variável | Valor | Observação |
|---|---|---|
| `AVERITOR_LOCALE` | `pt-BR` ou `en-US` (idioma do sistema) | Antes era fixa em `pt-BR` |
| `AVERITOR_AGENT` | `zoo-code`, `github-copilot`, `opencode` ou `openhands` | Os dois últimos são novos |

Nenhuma chave, segredo ou token em variável de ambiente (inalterado).

## 4. Arquivos montados pelo Averitor (somente leitura, em `/run/averitor/`)

| Arquivo | Agentes | Modo |
|---|---|---|
| `deploy-key` | todos | como hoje |
| `zoo-settings.json` | `zoo-code` | como hoje, com o idioma do sistema |
| `ai-key` | `opencode`, `openhands` | `0600`, dono `averitor` (se o Averitor não puder trocar o dono, `0644` dentro da pasta `0700` do Averitor) |
| `opencode.json` | `opencode` | `0644` |
| `openhands.toml` | `openhands` | `0644` |
| `{app}/AGENTS.md` (em `/home/averitor/{app}/`) | todos | texto da Receita (blocos escolhidos + texto livre) + apêndice da plataforma nos agentes de conversa; somente leitura |

## 5. Entrypoints

1. `lib/common.sh` (novo): faz o que não depende do agente, na mesma ordem e com o mesmo comportamento do entrypoint atual:
   diretórios, chave SSH, `git init/fetch/checkout`, exclusão do `AGENTS.md`, identidade, instalação do `requirements.txt` em
   segundo plano (`~/.averitor/deps.status`).
2. `entrypoint.sh` (IDE), `entrypoint-opencode.sh` e `entrypoint-openhands.sh`: carregam `lib/common.sh` e depois iniciam
   o agente em `:13337`, com o estado do agente em pastas próprias (FR-015).
3. O agente `chat` é iniciado com atualização automática e compartilhamento desligados, telemetria desligada e a pasta de
   trabalho em `/home/averitor/{app}`. No OpenCode, a política da Receita vai também em `OPENCODE_CONFIG_CONTENT` (conteúdo de
   `/run/averitor/opencode.json`, sem segredo), porque o `opencode.json` da pasta do app vence `OPENCODE_CONFIG` e o conteúdo inline vence
   o do projeto (`research.md`, R6).
4. Os sinais continuam os mesmos: `SIGTERM` encerra o agente e o app da prévia com tempo para gravar o estado.

## 6. Executar comandos no ambiente (`exec`)

Usados pelo Averitor, como `averitor`, em `Changes`, `Save`, `Preview` e para ler os arquivos de auditoria:

| Operação | Comando (resumo) | Saída usada |
|---|---|---|
| Resumo | `git -C ~/{app} status --porcelain=v1 -z` e `git diff --name-status origin/main` | lista de caminhos, estado e commits à frente |
| Salvar | `git add -A`, `git commit`, `git fetch`, `git push` só em avanço rápido (sem `merge` automático) | código de saída e erro; grava `~/.averitor/last-save.txt` |
| Prévia | sonda TCP de rede; início destacado do `start_command` com o PID em `~/.averitor/preview.pid` | estado |
| Auditoria | leitura de `~/.averitor/agent-actions.jsonl` e `git status` | linhas filtradas |

Nenhum comando recebe texto da pessoa sem escape: argumentos vão como lista (sem `sh -c`), exceto o `start_command` da
Receita, definido pelo admin e executado só dentro do ambiente.

## 7. Verificações de aceite do contrato

- O ambiente de cada agente fica pronto em até 60 s (SC-005) e `_ready` responde `200`.
- Nenhuma imagem de agente `chat` contém o code-server (FR-002).
- Um comando executado pelo agente não alcança o socket do Docker, outro app ou o plano de controle (FR-009, SC-004).
- O reinício do servidor e o desligamento por TTL preservam o estado do agente (FR-010).
