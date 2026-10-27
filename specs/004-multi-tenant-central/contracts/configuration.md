# Contrato: configuração da instalação

Tudo vem de variáveis de ambiente (`${VAR:-padrão}` no `compose`), como hoje. Só as variáveis **novas ou alteradas**
aparecem aqui. As atuais (`PUBLIC_URL`, `SECRET_KEY`, `BOOTSTRAP_ADMIN_EMAIL`, `BOOTSTRAP_TOKEN`, `DOCKER_HOST`,
concorrências da fila etc.) mantêm o significado.

| Variável | Padrão | Modo | Significado |
|---|---|---|---|
| `AVERITOR_MODE` | vazio (= `standalone`) | ambos | `standalone` ou `multi-tenant`. Vale **só na primeira subida**; o modo fica gravado em `install_meta`. Se o valor definido conflitar com o gravado, a instalação recusa subir com mensagem clara |
| `SUPER_ADMIN_EMAILS` | vazio | multi-tenant | lista de e-mails (vírgula) dos super admins fixos; reaplicada a cada subida; `BOOTSTRAP_ADMIN_EMAIL` conta como o primeiro item. No multi-tenant, lista e `BOOTSTRAP_ADMIN_EMAIL` vazios recusam a subida |
| `TENANT_DOMAIN` | host de `PUBLIC_URL` | multi-tenant | sufixo dos subdomínios dos tenants (`<slug>.<TENANT_DOMAIN>`). O host de `PUBLIC_URL` é sempre o da central |
| `TENANT_DB_OPEN` | `16` | multi-tenant | máximo de bancos de tenant abertos ao mesmo tempo (LRU) |
| `AI_PROXY_ADDR` | `:8090` | ambos | listener do proxy de IA; deve ficar fora do ingresso |
| `AI_PROXY_PUBLIC_URL` | vazio | ambos | (spec 005) endereço HTTPS do proxy de IA visto de fora; os hosts remotos de ambientes o usam |
| `HOSTS_HEALTH_INTERVAL`, `HOSTS_FAIL_THRESHOLD`, `HOSTS_RECONCILE_INTERVAL`, `HOSTS_WORKERS` | `30s`, `3`, `5m`, `8` | ambos | (spec 005) saúde e reconciliação dos hosts de ambientes |
| `SERVER_PROTECT_PERCENT` | `90` | ambos | valor inicial do limiar de proteção do servidor (depois, editável em `platform_settings`) |

Regras de validação (`config.Load`, falha na subida com mensagem clara, como as validações de `PUBLIC_URL`):

- `AVERITOR_MODE` desconhecido; `SUPER_ADMIN_EMAILS` com item que não é e-mail; `TENANT_DB_OPEN < 2`;
  `SERVER_PROTECT_PERCENT` fora de 50 a 99; `AI_PROXY_ADDR` igual à porta do portal.
- Multi-tenant sem `SECRET_KEY` de 32 bytes (já obrigatório hoje).
- Multi-tenant com `PUBLIC_URL` sem `https` em produção: aviso, não erro (o ingresso pode terminar o TLS).

## Comandos de linha

| Comando | Para que serve |
|---|---|
| `averitor` | serve o portal, o gateway interno e o proxy de IA (como hoje) |
| `averitor gateway` | o gateway (como hoje, agora com os hosts de portal no snapshot) |
| `averitor tenant import <arquivo>` | importa um pacote de tenant numa instalação standalone nova e vazia (FR-041h) |
| `averitor tenant export --out <arquivo>` | gera o pacote da própria instalação standalone (FR-041h) |
| `averitor tenant import-installation --source-data <pasta> --slug <slug> [--source-secret-key-file <arquivo>] [--no-copy-workspaces] [--dry-run]` | importa uma instalação standalone existente como novo tenant de um multi-tenant (FR-041i, R16); a pasta da origem é montada somente para leitura; `--dry-run` valida sem gravar; a chave da origem é lida de arquivo (nunca por argumento ou variável) e não é registrada em log |
| `averitor convert-to-multi-tenant --slug <slug> --login-provider <arquivo>` | conversão guiada de standalone para multi-tenant (a tela do admin chama a mesma lógica) |
| `averitor scan` | subprocesso de varredura (como hoje) |

## `compose` e implantação

- `deploy/compose.coolify.yaml` ganha `expose: ["8080", "8090"]` (nunca `ports`) e as variáveis novas.
- No multi-tenant o `gateway` é obrigatório: use `deploy/compose.coolify.gateway.yaml`. O curinga `*.<TENANT_DOMAIN>`
  (DNS e certificado) aponta para o gateway; o host da central aponta para o Averitor **ou** também para o gateway, que o
  encaminha (o snapshot o lista como portal do tipo `central`).
- Nenhum dado novo fica fora de `/data`: `platform.db` e `tenants/` ficam sob ele, na mesma pasta de backup documentada
  (princípio VI). Backup recomendado: `/data` inteiro; o backup por tenant é feito pelo próprio Averitor.
- O `docker-socket-proxy` não muda; o apelido `averitor-ai` é criado na conexão do Averitor às redes dos ambientes, com as
  mesmas permissões atuais (`NETWORKS=1`).

## Documentação a atualizar

`deploy/README.md` (modos, DNS e certificado curinga, variáveis, gateway no multi-tenant, rede do proxy de IA, backup por
tenant, conversão e importação), `docs/release-checklist.md` (memória no cenário multi-tenant e conferência do SC-008) e
`docs/providers.md` (capacidade `Stop` do `Publisher`).
