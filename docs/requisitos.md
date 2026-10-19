# Requisitos

Resumo dos requisitos do Averitor. A fonte detalhada são as specs em `specs/001-workspace-governance-platform`,
`specs/002-publishing-management` e `specs/003-openhands-opencode-support`.

## Negócio

**Quem usa**
- **Admin**: administra Receitas, integrações, chaves de IA, áreas, configurações e personalização; cria os apps.
- **Usuário (membro de uma área)**: abre o ambiente dos apps da sua área, trabalha com IA e publica. Não cria apps.

**O que o sistema deve fazer**
1. **Criar app a partir de uma Receita** (admin escolhe Receita, nome e área): cria o repositório, prepara o ambiente
   de edição com IA e reserva o endereço de publicação. Etapas idempotentes, com "Tentar de novo".
2. **Trabalhar e publicar**: o usuário abre o ambiente no navegador, edita com a IA e publica; o envio ao repositório
   sai em nome de quem detém o ambiente.
3. **Administrar Receitas**: define agente, recursos (padrão 2048 MB de memória, 1 CPU, 2048 MB de disco), imagem opcional e
   liberação por área. A troca de agente não perde o trabalho.
4. **Login único e acesso por área**: OIDC e outros provedores; domínios de e-mail autorizados; primeiro acesso por
   `BOOTSTRAP_TOKEN`.
5. **Organização**: apps agrupados por organização e pasta.
6. **TTL**: o ambiente desliga depois de fechado (com carência) e religa ao abrir; o disco é preservado.
7. **Interface simples**, em pt-BR (ou en-US, escolhido pelo admin), com logotipo e cor da empresa.
8. **GitHub como repositório**, além do Gitea (GitHub App ou token pessoal).
9. **Detecção básica de segredos** expostos nos apps.
10. **Gestão da publicação pelo portal**: variáveis e segredos, andamento e erro da publicação, auditoria dos envios e
    publicações, quem acessa o app publicado, gestão liberada aos membros da área, republicar/reiniciar/voltar versão.
11. **Histórico completo ao publicar**: a IA faz commits **locais** a cada mudança coerente, com mensagem
    descritiva, e nunca envia (`git push` é negado nas regras de comando). O botão de publicar salva o que sobrou
    num commit cujo assunto conta os arquivos novos, alterados e removidos e cujo corpo os lista (`A`/`M`/`D`, até
    100), envia **todos** os commits e registra na auditoria quantos foram e os assuntos (até 50).
12. **Consumo por ambiente no painel Operação**: memória, CPU e disco de cada app, cada um com barra proporcional ao
    limite da Receita.
13. **Agentes de conversa**: Zoo Code, GitHub Copilot e OpenCode (opt-in com `ENABLE_AGENTS`); uso visível e
    controlável pelo admin.

**Regras e casos especiais**
- Só um usuário detém o ambiente por vez (bloqueio com carência); abrir é recusado a quem não tem acesso à área.
- Abrir um ambiente desligado respeita capacidade, limite de disco e fila (posição visível). Fila separada para
  criar, ligar, desligar e apagar, com concorrência configurável.
- Se o contêiner morrer com o banco ainda marcando "ligado" (por exemplo, SIGKILL por memória), a próxima abertura
  detecta, marca parado e religa sozinha, sem precisar reiniciar o Averitor.
- O `AGENTS.md` do ambiente vem da Receita e nunca é commitado.
- Credenciais ficam criptografadas em repouso com `SECRET_KEY`; perder a chave inutiliza as credenciais gravadas.

## Técnicos

- Averitor em um único contêiner (binário Go + frontend embutido) com **menos de 512 MB** de memória
  (`tests/memory`); nenhuma dependência nova sem medir o impacto (ver [release-checklist.md](release-checklist.md)).
- Acesso ao Docker só pelo `docker-socket-proxy` (contêineres, redes, imagens, exec); volumes, swarm e sistema negados.
- Ambiente por app: rede própria, sem socket do Docker, sem `--privileged`, capacidades reduzidas, sem swap, limite
  de processos, memória e CPU vindos da Receita.
- Banco SQLite (pool de leitura e escrita); dados em `DATA_DIR` (backup: veja [deploy/README.md](../deploy/README.md)).
- Provedores externos atrás de `RepoProvider` e `Publisher`, com erros de código estável e sem segredo em logs
  ([providers.md](providers.md)).
- Nada de endereço, organização ou domínio fixo no código (`scripts/decoupling-check.sh`).
- Testes: Go (`make test`), contrato (`tests/contract`), integração, e2e Playwright, memória.
