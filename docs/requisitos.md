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
3. **Administrar Receitas**: define agente, recursos (memória, CPU e disco; em branco valem os **padrões escolhidos
   em Configurações**, de fábrica 2048 MB, 1 CPU e 2048 MB), imagem opcional e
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
    100), envia **todos** os commits e registra na auditoria quantos foram e os assuntos (até 50). A confirmação
    mostra só um resumo curto dos commits e deixa a lista de arquivos recolhida.
12. **Variáveis do teste aplicadas ao app**: salvar as variáveis (botão **Variáveis**) reinicia sozinho o app da
    prévia se ele estiver rodando, e o botão **Reiniciar app** da barra do editor força o reinício (encerra o app
    anterior, libera a porta e o inicia de novo lendo o `.env`). Sem comando de início na Receita não há como reiniciar.
13. **Consumo por ambiente no painel Operação**: memória, CPU e disco de cada app, cada um com barra proporcional ao
    limite da Receita.
14. **Testes com cenários reais em todo app**: a IA deve sempre construir e executar o máximo de testes possível,
    usando o app de verdade no navegador. A regra vai no `AGENTS.md` de todo ambiente (qualquer agente e qualquer
    Receita) e o **Chromium** (com `chromedriver`, `pytest`, Playwright e Selenium para Python) já vem na imagem
    do ambiente, sem baixar outro navegador. O comando de testes comuns roda sem pedir aprovação na política segura.
15. **Agentes de conversa**: Zoo Code, GitHub Copilot e OpenCode (opt-in com `ENABLE_AGENTS`); uso visível e
    controlável pelo admin. Cada ambiente é **totalmente isolado** dos outros: nada da conversa nem do estado da
    interface de um ambiente aparece em outro, nem no navegador (todos os ambientes do portal dividem a origem; o
    proxy separa `localStorage`, `sessionStorage` e IndexedDB pelo ID do app). As conversas ficam no disco do próprio
    ambiente e **sobrevivem ao desligamento**: no dia seguinte a pessoa volta e a última conversa abre onde parou.
16. **Hosts de ambientes (spec 005)**: os ambientes de edição podem rodar em vários servidores Docker além do local; o
    super admin (central) ou o admin do standalone cadastra, testa, ativa, esvazia, remove ou declara perdido cada
    servidor. A colocação é automática, por capacidade (memória reservada e disco, com trava de segurança por host,
    padrão 90%), invisível a quem edita. Regras por tenant (permitir ou exclusivo). Um host fora do ar não derruba
    os outros nem o painel; ambientes de um host perdido são recriados vazios a partir do Git. Backups ficam no host do
    ambiente. Mover um ambiente desligado entre hosts é uma cópia conferida, com limpeza só após confirmação.
    Sem host remoto cadastrado, o comportamento é o de sempre.
17. **Backups centralizados e backup externo**: a página **Governança → Backups** (admin) lista todos os apps com o espaço ocupado e abre os backups
    de cada um, com cartões de tamanho (servidor e externo). O admin escolhe onde guardar em **Configurações → Backups**, com caixas: Servidor (padrão), Backup externo ou as duas.
    O destino externo é uma integração do tipo **Backup externo** (Google Drive e S3 e compatíveis: Backblaze B2, Cloudflare R2, Wasabi, MinIO, AWS S3). Retenção, exclusão e restauração valem nos dois
    lugares; falha no envio nunca perde o backup do servidor e gera alerta. Sem integração, nada muda. **Configurações** é dividida em abas.

**Servidor por tenant, cota e Operação da central (spec 006, multi-tenant)**
18. **Backup do próprio Averitor**: cópia diária e sob demanda da configuração (platform.db e bancos dos tenants), cifrada (AES-256-GCM, chave derivada da `SECRET_KEY`), sem os arquivos dos apps. No standalone segue o destino e a retenção dos backups dos apps; no multi-tenant a central tem configuração e integrações de backup próprias (menu **Backup**). Restauração offline pelo comando `averitor restore`, que valida o manifesto e não apaga dados existentes. Falha gera alerta.
19. **Averitor Padrão**: o antigo "backup local" passa a ser o destino padrão. No standalone é a pasta de backups do servidor; no multi-tenant a central escolhe se é a pasta do servidor ou uma integração de backup da central (Drive/S3), valendo para os tenants que não configuraram nada, para os que escolhem o Padrão e para o backup da própria central. O tenant pode combinar Padrão e integração própria (grava nos dois). No destino externo da central cada tenant tem subpasta/prefixo próprio.
20. **Backup dos apps publicados (spec 007)**: para o app cuja publicação é **gerenciada pelo Averitor** (hoje, o Coolify), o Averitor guarda os **dados persistentes** (volumes) e as **variáveis de ambiente**, cifrados, nos mesmos destinos dos demais backups (Averitor Padrão e/ou integração externa). Ligado por padrão, um backup por dia e sob demanda, **sem parar o app** (consistente a falhas, não a transações abertas). Só administradores veem, restauram e apagam. A restauração mostra antes o plano (dados e **nomes** das variáveis a adicionar, alterar e remover, sem valores), guarda uma cópia do estado atual, para o app, troca os dados, espelha as variáveis e religa. **Os dados só são lidos quando o Coolify roda no mesmo servidor do Averitor**; com o Coolify em outro servidor o app fica "só variáveis" com o motivo. App publicado fora do Averitor aparece como "Publicado fora do Averitor". Nenhum app aparece "Protegido" sem um backup bom das últimas 48 h. Retenção, hora e destino são **configuráveis à parte** dos ambientes (espelham-nos até serem gravados) e o detalhe de cada app (backups, histórico de 90 dias, limite) fica na página de backups do app, em aba própria.
21. **Limite de tamanho dos dados dos apps publicados**: padrão de 5 GB por app, com exceções por tenant e por app (100 MB a 2 TB). Acima do limite o Averitor **não liga, reinicia nem republica** o app e as variáveis seguem sendo guardadas; o app que já está no ar **não é derrubado**, e o deploy feito direto pelo Coolify (gancho de push) não é bloqueado. A recusa informa tamanho, limite e a quem pedir. No standalone o admin da instalação edita (**Configurações → Backups**); no multi-tenant só o super admin, na central (**Backup → Limite dos apps**), e o tenant vê o limite e a quem pedir aumento.
22. **Layout de pastas dos backups**: dentro da pasta (ou prefixo) configurada, os backups dos ambientes ficam em `workspaces/<app>/`, os dos apps publicados em `apps/<app>/` e o do Averitor na raiz; no multi-tenant a raiz de cada tenant é a pasta do slug (com `apps/` e `workspaces/` dentro). Os backups antigos são migrados sem perda (a leitura aceita os dois layouts até terminar).
23. **Monitoramento dos apps publicados na Operação**: estado (ligado, parado, desconhecido), memória, processamento (milésimos de núcleo) e armazenamento ao lado do limite, histórico de 7 dias, destaque a partir de 80% e alerta ao cruzar 100%. App cujo consumo não pode ser lido aparece como "sem monitoramento" com o motivo, nunca com valor antigo; dado novo em até 2 minutos.

- O servidor de ambientes é escolhido **por tenant** (na criação) e o tenant inteiro pode ser movido (dados e backups, uma movimentação
  por vez em toda a central, com fila; ambientes ficam desligados depois; cópia antiga só some com confirmação).
- Cota por tenant (memória, CPU, disco, ambientes ligados, apps criados): recusa de ligar e de criar com mensagem clara, à prova de
  pedidos simultâneos; alerta em 80% e 100%; aviso de sobrealocação do servidor sem bloquear.
- Medidores de consumo na lista de tenants; tela Operação na central (servidores, histórico de 24 h, consumo por tenant e por ambiente);
  a Operação do tenant mostra a cota e **nunca** dados de servidor; menu lateral na central.
- Agente com origem autorizada opcional (`AGENT_ALLOW_CIDR`).
- Standalone e multi-tenant só com o servidor local e sem limites se comportam como antes.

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
  O backup dos apps publicados também passa só por contêineres: um auxiliar efêmero, sem rede, monta o volume do app (somente
  leitura ao copiar) e compacta em fluxo (tar → cifra → conferência): um app de 5 GB sobe o RSS do Averitor em poucos MB, e 50 apps
  monitorados por 1 h ficam dentro do orçamento (`tests/memory/published_backup_test.go`).
- Imagem do ambiente com o Chromium do Debian (amd64 e arm64), `--no-sandbox --headless=new --disable-gpu` por padrão
  (`workspace-image/chromium-averitor.conf`): cerca de 0,6 GB a mais descompactada. Em uso, um navegador consome
  algumas centenas de MB: a memória padrão de 2048 MB comporta o editor, o app e um teste no navegador.
- Ambiente por app: rede própria, sem socket do Docker, sem `--privileged`, capacidades reduzidas, sem swap, limite
  de processos, memória e CPU vindos da Receita.
- Host remoto: agente `averitor agent` (menos de 50 MB), API HTTPS com token por host, sem acesso direto ao Docker; a
  central aguenta 10 hosts (e aceita mais) dentro do orçamento de 512 MB; o proxy de IA é alcançado por HTTPS
  (`AI_PROXY_PUBLIC_URL`), sem a chave real no host.
- Movimentação de tenant: 6 GB pelo pipe da central com ~2 MB de heap a mais; central com 20 tenants e 11 servidores continua muito
  abaixo de 512 MB (`tests/memory/tenant_quota_test.go`); a lista de 50 tenants abre em menos de 2 s.
- Banco SQLite (pool de leitura e escrita); dados em `DATA_DIR` (backup: veja [deploy/README.md](../deploy/README.md)).
- Provedores externos atrás de `RepoProvider` e `Publisher`, com erros de código estável e sem segredo em logs
  ([providers.md](providers.md)).
- Nada de endereço, organização ou domínio fixo no código (`scripts/decoupling-check.sh`).
- Testes: Go (`make test`), contrato (`tests/contract`), integração, e2e Playwright (`make test-e2e`), memória e
  suíte contra uma instância instalada (`make test-remote`). O CI roda tudo a cada push e pull request.
