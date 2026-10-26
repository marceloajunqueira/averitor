# Pesquisa: Hosts de Ambientes

Decisões que fecham as incógnitas do plano. Código atual consultado: `internal/runtime/docker/*`, `internal/workspaces`,
`internal/backups`, `internal/proxy`, `internal/scheduler`, `cmd/averitor/main.go`.

## R1. Como a central fala com um host remoto

**Decisão**: um **agente** (`averitor agent`), mesmo binário/imagem, que roda no host remoto ao lado do
`docker-socket-proxy` e expõe uma API HTTPS estreita (contracts/agent-api.md). O agente instancia o `docker.Client`
existente *localmente*, então todo o código que usa `os.MkdirAll`, `os.ReadDir`, `du`, contêiner auxiliar e `/data`
continua valendo, só que no host certo.

**Alternativas**:
- *Docker Engine por TCP+TLS*: o certificado de cliente dá root no host (viola FR-003), a central não alcança as redes
  bridge dos contêineres, e o `docker.Client` faz I/O local em `/data` (pastas, `run/`, backups) que teria de ser refeito
  com contêineres auxiliares. Rejeitada.
- *SSH + docker CLI (modelo do Coolify)*: instala software e guarda chave com acesso total; exige processo por
  operação. Rejeitada (o spec diz que o Averitor não instala nada no host).
- *Agente em outra linguagem*: duplica o `docker.Client`. Rejeitada.

Custo de memória: o agente é ~20–30 MB (Go, sem o resto do Averitor carregado). No servidor local nada novo roda.

## R2. Autenticação e transporte

**Decisão**: a central gera, por host, um **par de chaves + certificado autoassinado** e um **token** de 32 bytes. O
cadastro mostra uma única vez o comando de instalação com o certificado, a chave e o token (variáveis do contêiner). A
central guarda a impressão digital (SHA-256 do certificado) e cifra chave e token no `platform.db` (`secrets.Keyring`,
FR-003). O cliente fixa a impressão digital (sem CA, sem resolver DNS confiável) e envia o token; o agente compara em
tempo constante e limita tentativas. A rotação de credenciais (rota própria) gera tudo de novo.

**Alternativas**: CA interna com certificados de cliente (mais peças: emissão, revogação); token sem TLS (rejeitada:
segredos e o túnel do editor em claro). A **rede privada** continua sendo requisito (Assumptions), mas um vazamento de
rede não basta para operar o host.

## R3. Arquivos de execução e abstração de runtime

**Problema**: `workspaces.PrepareMounts` grava AGENTS.md, `zoo-settings.json`, `ai-key`, chave de implantação em
`/data/run/{app}` (0700) e devolve montagens; hoje isso é local ao Averitor.

**Decisão**: `PrepareMounts` passa a **montar uma lista de arquivos** (`[]docker.File{Name, Data, Mode, ContainerPath}`)
e `StartSpec.Files` os leva ao runtime, que os grava no `run/{app}` do host dele e cria as montagens. No local o
`docker.Client` faz exatamente o que o Averitor fazia (mesmas permissões, mesma limpeza ao parar); no remoto os bytes
viajam no pedido TLS. `HostRunDir`/`LocalRunDir` saem da interface `workspaces.RunDirs`.
`EnsureCacheDir` (cache npm por área) vira detalhe interno do runtime (cada host tem o seu cache).

Interface `HostRuntime` (a de hoje, por host): `Start`, `Stop`, `ExecOutput`, `PrepareWorkdir`, `OpenTTY`, `Stats`,
`DiskUsage`, `Reconcile`, `Attach`, `RefreshImage`, `CheckImage`, `Ping`, `RemoveDataDir`, `BackupDataDir`,
`RestoreDataDir`, `ListBackups`, `StatBackup`, `RemoveBackup`, `RemoveAllBackups`, `Dial` e `Status` (memória, disco,
versão). `Attach` e `connectSelf` passam a ser do agente quando remoto (ver R7).

## R4. Colocação por reserva

**Decisão**: tabela `host_placements` no `platform.db` (por ambiente: tenant, app, host, memória e disco reservados,
estado). A escolha roda numa **transação** (`BEGIN IMMEDIATE`) que soma as reservas do host, calcula a folga e grava a
reserva do ambiente novo; assim duas partidas simultâneas não ultrapassam o limite.

Regras (FR-006, FR-007, FR-007a):
- Já colocado → sempre o mesmo host; se `indisponível`/`perdido`, recusa com a mensagem do estado (nunca outro host).
- Candidatos: `disponível`, versão da API do agente compatível, imagem presente (ou baixável), regras do tenant.
- **Memória**: `base + Σ reservas ligadas + nova ≤ limite% × total físico`, onde `base` = memória em uso que **não** é
  de ambiente (`total − disponível − Σ uso dos ambientes`, pelo `Stats`), o que desconta Averitor e Coolify no host local.
  **Disco**: `base_disco + Σ limites dos ambientes colocados + novo ≤ limite% × tamanho do sistema de arquivos de dados`.
- Também recusa se o uso real já passou do limite. Nunca desliga o que está ligado.
- Desempate: maior folga de memória (reserva após a colocação), depois disco, depois id.
- Limite padrão = limiar de proteção já existente (90 %); por host, 50–99, separado para memória e disco.
- Uma linha de reserva é criada na transação e **confirmada** quando o start termina; falha no start a remove; o
  reconciliador limpa reservas órfãs (sem contêiner por > 2 ciclos).

Servidor local: host `local` (id fixo), sem linha em `workspace_hosts`; as preferências (ativo/desativado, limites) ficam
em `workspace_hosts` com `kind='local'` criada na primeira consulta, sem cadastro nem credenciais. Ambientes existentes
não têm linha em `host_placements`: ausência = `local`, preenchida de forma preguiçosa no primeiro start.

## R5. Saúde e reconciliação que escalam por host

**Decisão**: um job único de plataforma (`hosts.health`, 30 s) com pool fixo (até 8) e prazo de 5 s por host,
chamando `GET /v1/status`. Três falhas seguidas → `indisponível` (≤ ~100 s, cumpre FR-013), com alerta aos super admins;
a primeira resposta boa volta a `disponível` e dispara a reconciliação. `status` já devolve memória, disco, versão,
imagem presente e uso por ambiente (poupa chamadas). O custo é O(hosts). Hosts em falha usam recuo exponencial até 2 min
entre tentativas para não acumular conexões.

A reconciliação (5 min e na recuperação) lê `GET /v1/containers` (rótulos `averitor.app`/`averitor.org`), compara com
`host_placements` e o estado dos ambientes por tenant (`orgctx`), e: corrige estado ligado/parado no registro, alerta
contêiner desconhecido e **nunca remove** nada (FR-015). Não roda para host indisponível ou perdido.

Os jobs que hoje chamam o runtime por ambiente (medição de disco, métricas, backup diário, TTL/sweep, atualização de
imagem) resolvem o host do app; erro `HostUnavailable` é pulado e contado, sem falhar o job inteiro nem encher o log.

## R6. Mover, esvaziar, perder

- **Esvaziar**: estado `em esvaziamento` = desativado para novos + a tela lista o que falta mover/desligar. Nada é
  movido automaticamente.
- **Mover** (só desligado, sem backup/restauração em andamento): a central abre `GET /v1/apps/{id}/export` na origem
  (tar com manifesto: arquivos, bytes, sha256) e faz *streaming* para `PUT /v1/apps/{id}/import` no destino, que extrai
  numa pasta de preparo e só renomeia após conferir contagem e tamanho. Em seguida, em uma transação no `platform.db`, a
  colocação passa ao destino e a origem fica `aguardando limpeza` (`host_moves`). O super admin confirma e a central
  chama `DELETE /v1/apps/{id}/data` na origem. Falha ou interrupção: o destino apaga o preparo, a origem não muda.
  Os backups ficam no host de origem enquanto existirem e são mostrados como "no servidor X"; o backup diário passa a ser
  criado no novo host. O tráfego da cópia passa pela central (relay); aceito pela raridade da operação.
- **Perdido**: confirmação + motivo; ambientes → `perdido` (some a colocação, o registro e a auditoria ficam); no
  próximo start o ambiente é colocado em outro host e recriado vazio a partir do repositório, pelo mesmo caminho de
  "primeiro start" de um app novo com repositório existente (verificar na implementação que o clone inicial cobre apps
  com repositório; ver tasks).

## R7. Alcance de rede do editor, da prévia e do proxy de IA

- **Central → editor/terminal/prévia**: o agente expõe um túnel `CONNECT averitor-ws-{id}:{porta}` (porta do editor ou
  da prévia; recusa qualquer outro nome). O `proxy.Proxy`, a prévia e a sonda `portOpen` passam a obter conexões por
  `Dial(ctx, appID, host:porta)` do host do app (no local, o `net.Dialer` de hoje). O terminal usa
  `POST /v1/apps/{id}/tty` com *upgrade* (stdin/stdout brutos + redimensionamento).
- **Ambiente → proxy de IA**: no local, o Averitor se conecta à rede do ambiente com o apelido `averitor-ai`. No remoto,
  é o **agente** que se conecta (`connectSelf`) e atende `averitor-ai:8090` como *forwarder* HTTP para o proxy de IA da
  central (`AI_UPSTREAM`, endereço privado do listener `:8090`). A credencial é por ambiente e continua sendo a única
  coisa que o ambiente conhece (a chave real nunca sai da central). O listener de IA precisa ser alcançável pela rede
  privada (documentar; padrão continua `:8090` na rede do compose).
- **Rede entre tenants**: igual ao local, uma rede bridge por app; o agente só conecta a si próprio, nunca dois
  ambientes entre si (FR-012).

## R8. Dados e backups no host

Backup, restauração, lista, retenção e remoção rodam no agente (que usa `docker.Client`). `backups.Service` troca
`Runtime` único por um resolvedor por app; os métodos `LocalBackupDir`+`os.*` viram `ListBackups/StatBackup/RemoveBackup/
RemoveAllBackups` do runtime (no local, a mesma lógica de `os`). Backup diário: itera tenants e ambientes como hoje, pulando
host indisponível com um alerta único por host. Remoção de tenant (FR-023) chama `RemoveDataDir` e `RemoveAllBackups` no host
de cada ambiente; host indisponível adia a remoção do que ficou lá (estado visível), host perdido é ignorado.

## R9. Imagem e versão por host

`GET /v1/status` informa a imagem do ambiente presente (referência e digest) e a versão/`apiVersion` do agente. A central
exige `apiVersion` compatível (faixa mínima/máxima) para colocar ambientes; o job de atualização de imagem passa a rodar
por host e a ação "atualizar imagem" existe por host. Atualizar o agente é feito pelo operador (puxar a imagem do Averitor
e recriar); a central mostra a versão e alerta incompatibilidade.

## R10. Compatibilidade com instalações atuais

Migração só do `platform.db` (tabelas novas, nenhuma coluna alterada); imagem anterior ignora as tabelas. Sem linha em
`workspace_hosts` além do local e sem `host_placements`, o caminho de código é o de hoje (resolvedor devolve o runtime
local). Interface visível só quando existe host remoto ou o operador abre a tela de servidores (rota dedicada).

## R11. Orçamento de memória da central (SC/FR-027)

Por host: uma entrada de registro (~1 KB), um `http.Client` com `Transport` pequeno (~100 KB com conexões ociosas
limitadas a 2) e uma goroutine de verificação. Para 10 hosts: < 3 MB. Medição prevista num teste com 10 agentes falsos e
a verificação da carga máxima atual (tarefa de desempenho).
