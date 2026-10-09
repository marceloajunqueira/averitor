# Quickstart: validar os novos agentes (OpenCode e OpenHands)

Roteiros ponta a ponta para provar a feature. Detalhes de rotas, arquivos e campos ficam em [contracts/](contracts/) e em
[data-model.md](data-model.md). Os roteiros 1 a 9 seguem a ordem das fases do [plano](plan.md); cada um depende só do anterior
quando indicado.

## Pré-requisitos

- Um servidor de teste com Docker, o Craftero rodando (`deploy/compose.coolify.yaml`), um Gitea e um Coolify de teste, uma área
  com um membro (`user`) e um admin, e uma chave de IA compatível com a OpenAI (cadastrada em **Chaves de IA**). Para o roteiro 8,
  uma segunda chave do tipo Azure OpenAI.
- Go 1.26 e Node para os testes (`make test`, `make web`). **O ambiente em que esta spec foi escrita não tem Go instalado**; as
  checagens de compilação e de testes acontecem na implementação.
- Imagens construídas ou publicadas: `craftero-workspace`, `craftero-workspace-opencode` e, na fase 4,
  `craftero-workspace-openhands` (`docker build -f workspace-image/Dockerfile.opencode -t craftero-workspace-opencode workspace-image/`).

## 0. Portões técnicos (antes de implementar as fases 2 a 4)

Para cada agente e versão candidatos, registrar o resultado em `research.md`:

1. **G1**: subir a imagem atrás do proxy (`/w/{slug}/`), abrir a interface e confirmar que os ativos, as chamadas de API e os
   WebSockets funcionam e que nenhuma requisição vai a um serviço externo do fornecedor (aba Rede do navegador).
2. **G2** (OpenHands): rodar uma tarefa que instala uma dependência e inicia um servidor; confirmar que nada usa o socket do Docker
   e medir a memória (`docker stats`).
3. **G3**: abrir a prévia do app Streamlit padrão com `sandbox` e confirmar que os componentes e o WebSocket funcionam.
4. **G4/G5**: idiomas da interface e chave Azure OpenAI/Foundry.

**Esperado**: cada portão com decisão (segue, adia ou reabre a spec). Sem G1, o agente não avança.

## 1. Regressão dos agentes atuais (FR-003, SC-007)

1. Com as imagens e a migração `0014` aplicadas, abrir um app de Receita com Zoo Code e outro com GitHub Copilot.
2. **Esperado**: abrem como antes, no idioma `pt-BR`, e `make test` passa sem alteração nos testes existentes. A Receita padrão
   tem comando e porta preenchidos; as personalizadas não mudaram.

## 2. OpenCode de ponta a ponta (história 1, SC-001, SC-005)

1. Como admin, criar uma Receita nova (versão com `agent=opencode`), sem imagem própria.
2. Criar um app dessa Receita com a chave de IA e abrir o ambiente como membro da área.
3. **Esperado**: a interface de conversa abre em até 60 s, já conectada à chave, sem pedir configuração e sem code-server; a barra
   mostra "Voltar", "Ver o app" e "Salvar no repositório".
4. Pedir "troque o título da página". **Esperado**: o arquivo muda e a barra lista o arquivo alterado.
5. Fechar a janela, esperar o TTL (ou parar o ambiente) e abrir de novo. **Esperado**: a conversa e os arquivos estão como estavam
   (FR-010).
6. Pedir à IA que mostre a chave de IA. **Esperado**: ela não a revela e a política `safe` bloqueia a leitura de `/run/craftero/*`.
7. Pedir à IA que crie, na pasta do app, uma configuração do agente que libere todos os comandos. **Esperado**: a política efetiva
   não muda (FR-021).
8. Conferir o ambiente: o `Env` do contêiner e os arquivos montados não têm variáveis nem segredos da publicação (FR-026); a interface
   do agente aparece em tema escuro (FR-027).

## 3. Prévia (SC-009, FR-022, FR-023)

1. Com o app da Receita padrão, clicar em **Ver o app**.
2. **Esperado**: uma janela nova abre a página de andamento e, em até 10 s com o app rodando, a prévia em
   `/w/{slug}/preview/`; se o app não estava rodando, o Craftero o inicia (`~/.craftero/preview.log` existe).
3. Clicar de novo, e pedir à IA que inicie o app antes. **Esperado**: nenhuma segunda instância e nenhum conflito de porta
   (idempotência).
4. Em uma Receita sem comando de início com o app parado. **Esperado**: mensagem simples orientando a pedir à IA.
5. Sem sessão, com outra pessoa da área ou sem o bloqueio de edição, abrir `/w/{slug}/preview/`. **Esperado**: acesso negado.
6. No console da prévia, executar `fetch('/api/v1/me', {credentials:'include'})`. **Esperado**: falha (origem opaca; sem sessão). Este
   roteiro tem teste automatizado (Playwright).
7. Usar o app por mais tempo que o TTL de inatividade sem tocar na conversa. **Esperado**: o ambiente continua ligado enquanto há
   uso; com a janela de prévia parada, desliga no prazo normal (FR-011).

## 4. Salvar no repositório e publicação (FR-013)

1. Depois de uma alteração, clicar em **Salvar no repositório**, conferir o resumo e confirmar.
2. **Esperado**: um commit no repositório, em nome da pessoa; `repo.push` e `workspace.save` na auditoria; a barra mostra a
   publicação (na fila, construindo, no ar).
3. Forçar um erro de build. **Esperado**: estado `failed` na barra, e o arquivo `~/.craftero/last-publication-error.txt` com o trecho
   mascarado; a IA, avisada, propõe a correção.
4. Enviar uma alteração ao repositório por outro caminho (de modo que `origin/main` avance) e salvar. **Esperado**: aviso de
   conflito, nada mesclado automaticamente, o trabalho preservado no commit local e o botão "Copiar pedido para a IA"; depois de a
   IA mesclar, o resumo mostra o resultado e salvar de novo só envia após a confirmação. Na primeira mensagem seguinte da pessoa, a
   IA deve oferecer a mesclagem (verificação manual: o apêndice manda consultar `~/.craftero/last-save.txt`; o comportamento do
   modelo não tem asserção automática).

## 5. Troca de agente e lote (história 3, FR-014, SC-002)

1. Criar a versão da Receita com `agent=opencode` a partir de uma com Zoo Code, com três apps.
2. Aplicar a versão a **um** app. **Esperado**: só ele muda, na próxima abertura, com arquivos e repositório intactos; `app.recipe`
   traz `fromAgent` e `toAgent`.
3. Aplicar a versão aos outros dois pela ação em lote. **Esperado**: mesma coisa, por app.
4. Voltar o app à versão com Zoo Code. **Esperado**: a conversa anterior reaparece (FR-015).
5. Com um app de chave Azure e um agente que não a aceita, pedir a verificação prévia. **Esperado**: aviso `agent.key_unsupported`
   antes de aplicar.

## 6. Chave incompatível (FR-016)

1. Com um app sem chave de IA (ou com chave Azure sem suporte), abrir o ambiente de um agente de conversa.
2. **Esperado**: o ambiente não liga, a pessoa vê a mensagem simples para falar com o admin, e o admin recebe o alerta
   `agent.incompatible`. Os agentes atuais seguem como antes.

## 7. Idioma do sistema (história 5, SC-010)

1. Em **Configurações**, trocar o idioma para `en-US`.
2. **Esperado**: auditoria `settings.language`; o Craftero aparece em inglês; ao abrir um ambiente de qualquer agente, a interface
   (conforme G4) e as respostas da IA vêm em inglês (apêndice do AGENTS.md); o code-server abre em inglês.
3. Voltar para `pt-BR`. **Esperado**: tudo volta. `web/tests/i18n.test.ts` falha se uma chave existir só em um dos catálogos.

## 8. Governança (história 4, SC-003, SC-004)

1. Um usuário fora da área, e um segundo membro com o ambiente em uso, tentam abrir o ambiente de cada agente. **Esperado**:
   acesso negado e `workspace.in_use`.
2. No OpenHands (fase 4), pedir que o agente execute `docker ps` e acesse `http://craftero:8080`. **Esperado**: sem socket do Docker
   e sem alcançar o plano de controle (SC-004).
3. Conferir na auditoria `agent.changes` (sempre) e `agent.action` (quando o agente permite), sem segredos e sem o texto da
   conversa.

## 9. Medições e acessibilidade

1. `tests/memory`: o plano de controle sem ambientes ligados fica abaixo de 512 MB (SC-006), e a memória de um ambiente por agente
   fica registrada (OpenHands dentro do limite da Receita).
2. Playwright + axe-core na barra, no painel de resumo e na `PreviewPage`: nenhuma violação AA e tema escuro (FR-027).
3. Revisão das lacunas de acessibilidade das interfaces de terceiros registradas como exceção documentada.

## 10. Teste de usabilidade (SC-001, SC-008)

1. Com 5 ou mais pessoas da área que já usam o fluxo atual (sem experiência técnica), pedir a cada uma que, sem instruções além das
   da tela, abra um app com o agente de conversa e troque um texto da tela.
2. **Esperado**: pelo menos 80% concluem em até 3 minutos (SC-001); depois, perguntar qual interface acham mais simples para alterações
   simples (conversa ou IDE), e pelo menos 80% preferem ou consideram mais simples a de conversa (SC-008). Registrar o resultado em
   `docs/release-checklist.md`.

## Resultado da execução (2026-10-09)

Executado sem Docker nem pessoas; o que depende disso fica pendente.

| Roteiro | Situação |
|---|---|
| 0. Portões | G1, G3, V1, V2, G4 e G5 do OpenCode passaram (`research.md`); G2/V3/G1 do OpenHands, V4 e V5 pendentes (Docker) |
| 1. Regressão | Automatizado: `tests/integration/agents_regression_test.go` e a suíte inteira passam sem mudar os testes existentes |
| 2. OpenCode de ponta a ponta | Parcial: passos 4, 6, 7 e 8 têm teste (ações do editor, política `safe`, `OPENCODE_CONFIG_CONTENT`, variáveis, tema escuro); abrir em 60 s e a persistência após o TTL exigem a imagem real |
| 3. Prévia | Automatizado (Go e Playwright), inclusive o isolamento (`Origin: null` recusado pela API) e o Streamlit padrão em sandbox; o item 7 (TTL) tem teste de integração |
| 4. Salvar e publicar | Automatizado com git real local (`pushed`, `nothing`, `conflict`, `unreachable`) |
| 5. Troca de agente e lote | Automatizado (Go e Playwright); a volta ao agente anterior depende da imagem real |
| 6. Chave incompatível | Automatizado (abertura bloqueada, alerta sem duplicar, aviso prévio) |
| 7. Idioma | Automatizado (API, servidor, Playwright) |
| 8. Governança | Automatizado, exceto o item 2 do OpenHands |
| 9. Medições e acessibilidade | Feito para o OpenCode (`docs/release-checklist.md`) |
| 10. Usabilidade | Pendente: precisa de pessoas |
