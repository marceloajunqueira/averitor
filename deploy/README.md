# Instalação do Averitor

O Averitor é um único contêiner (binário Go com o frontend embutido) mais um contêiner `docker-socket-proxy` que o
separa do Docker do host. Cabe em menos de 512 MB de memória.

## O que você precisa

- Um host com Docker Engine (Linux).
- Um Gitea (login único por OIDC e repositórios) e um Coolify (publicação). O GitHub também funciona como origem de
  repositório (veja `docs/providers.md`).
- Um modelo de IA com API compatível com a da OpenAI (endereço, nome do modelo e chave).
- Um nome de domínio para os apps (por exemplo, `apps.exemplo.com`, com registro curinga apontando para o Coolify).

## Passo a passo

1. Use `deploy/compose.coolify.yaml` como está: toda configuração vem de variáveis de ambiente (as obrigatórias são
   `PUBLIC_URL`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY` e `BOOTSTRAP_TOKEN`; as demais têm padrão). Para um OIDC inicial, acrescente os três
   `OIDC_*` ao bloco `environment` (não vêm no arquivo porque o Coolify não aceita variável em branco).
   No **Coolify**, aponte o recurso (Docker Compose) para esse arquivo no repositório e preencha as variáveis na tela do
   recurso, sem editar o arquivo. O arquivo é feito para o Averitor rodar no mesmo servidor do Coolify: ele entra na rede
   externa `coolify`, e na integração de publicação você pode usar o endereço interno (`http://coolify:8080`), sem passar
   pela internet. Fora do Coolify, crie a rede antes (`docker network create coolify`), defina as variáveis em um `.env`
   na raiz do repositório e suba com `docker compose --project-directory . -f deploy/compose.coolify.yaml up -d --build`.
2. Gere a chave mestra e guarde-a fora do servidor (ela protege as credenciais gravadas):
   ```bash
   openssl rand -base64 32
   ```
3. No Gitea, crie um aplicativo OAuth2 com o endereço de retorno `https://SEU_AVERITOR/auth/callback` e anote o
   identificador e o segredo.
4. Construa as duas imagens e suba:
   ```bash
   docker build -f deploy/Dockerfile -t averitor:latest .
   docker build -f workspace-image/Dockerfile.base -t averitor-workspace-base:dev workspace-image/
   docker build -t averitor-workspace:latest workspace-image/   # ou use a imagem publicada (veja abaixo)
   docker compose up -d
   ```
5. Abra o Averitor e entre com a conta do e-mail definido em `BOOTSTRAP_ADMIN_EMAIL`: ela vira o primeiro
   admin.
6. Em **Integrações**, escolha no catálogo a origem do código (Gitea ou GitHub) e o destino de publicação (Coolify) e use
   **Testar conexão**. No GitHub, prefira o **GitHub App** (o formulário abre o cadastro do App já com as permissões);
   o token pessoal continua disponível. O **sufixo de domínio dos apps** é informado no destino de publicação.
   A **Receita padrão** aparece sozinha quando existirem a origem e o destino.
7. Ainda em **Integrações**, na aba **Provedores de login**, ajuste os domínios de e-mail autorizados do login criado a
   partir das variáveis `OIDC_*` ou adicione outros provedores (Google, Microsoft Entra ID, Keycloak, Okta,
   qualquer OpenID Connect). Cadastre o modelo de IA em **Chaves de IA**: cada app escolhe uma chave ao ser criado.
   Em **Configurações** ficam os tempos e limites e a **Personalização** (logotipo e cor).
8. Crie uma área, adicione pessoas a ela, libere a Receita para a área e crie o primeiro app.

## Variáveis de ambiente

| Variável | Obrigatória | Descrição |
|---|---|---|
| `PUBLIC_URL` | sim | Endereço público do Averitor (usado no login e nos webhooks). |
| `BOOTSTRAP_ADMIN_EMAIL` | sim | E-mail do primeiro admin. |
| `SECRET_KEY` | sim | 32 bytes em base64 ou hexadecimal; criptografa as credenciais em repouso. **Não perca**: sem ela as credenciais gravadas não abrem. |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` | não (acrescente ao compose) | Login inicial (OIDC), os três juntos. Na primeira inicialização vira o provedor "Login padrão" em **Integrações**; depois a configuração do banco vale. Dispensável se `BOOTSTRAP_TOKEN` estiver definida. |
| `BOOTSTRAP_TOKEN` | sim, sem OIDC | Token (16+ caracteres) do **primeiro acesso**: sem nenhum provedor de login ativo, a tela de entrada pede esse token e abre a sessão do admin (`BOOTSTRAP_ADMIN_EMAIL`) para você cadastrar o login em Integrações (por exemplo, registrar um GitHub App e ativar o login com GitHub). Com um provedor ativo ele continua disponível (link "Não consigo entrar" na tela de login, ou `/?setup=1`) até alguém entrar com sucesso por um provedor; só então deixa de funcionar. Depois disso pode remover a variável. |
| `PROVISION_CONCURRENCY`, `START_CONCURRENCY`, `STOP_CONCURRENCY` | não (acrescente ao compose) | Quantos processos pesados rodam ao mesmo tempo: criação de apps (padrão 2), ligar ambientes (4) e desligar ambientes (4). O excedente espera numa fila, em ordem de chegada, e a pessoa vê a posição dela ao abrir o ambiente; o painel **Operação** mostra a fila de cada tipo. Baixar a mesma imagem várias vezes ao mesmo tempo acontece uma vez só. |
| `GATEWAY_TOKEN` | só com `compose.coolify.gateway.yaml` | Token (16+ caracteres) das rotas internas `/internal/gateway/*`, igual no Averitor e no gateway. Com a chave abaixo, liga o acesso aos apps publicados. |
| `GATEWAY_KEY` | só com `compose.coolify.gateway.yaml` | Segredo (32+ caracteres) das assinaturas de ticket e cookie, igual nos dois. |
| `GATEWAY_TRAEFIK`, `APPS_DOMAIN`, `CERT_RESOLVER`, `INSTANCE` | só com `compose.coolify.gateway.yaml`, sem túnel | `GATEWAY_TRAEFIK=true` liga as etiquetas do Traefik no gateway (padrão `false`); `APPS_DOMAIN` é o sufixo dos apps (por exemplo, `apps.exemplo.com`); `CERT_RESOLVER` é o resolvedor do Traefik (padrão `letsencrypt`); `INSTANCE` nomeia o router do Traefik (padrão `averitor`; use um nome diferente em cada instalação do servidor). Veja "Com o gateway e o Traefik do Coolify, sem túnel". |
| `GATEWAY_CONTROL_URL`, `GATEWAY_CONSOLE_URL`, `GATEWAY_LISTEN`, `GATEWAY_SECURE_COOKIES`, `GATEWAY_DATA_DIR` | só no gateway | Endereço interno do Averitor, endereço público do Averitor (para onde o login redireciona), porta (padrão `:8081`), cookies seguros (padrão `true`; `false` só em teste sem TLS) e pasta do snapshot (padrão `/data/gateway`). |
| `DATA_DIR` | não | Padrão `/data`: onde o Averitor grava o banco e os diretórios dos apps. |
| `DATA_HOST_PATH` | não (acrescente ao compose) | O mesmo `/data`, visto pelo Docker do **host** (os ambientes montam subpastas dele). Em branco, o Averitor descobre sozinho olhando as montagens do próprio contêiner, o que serve a volumes nomeados. Defina só se os dados ficarem em uma pasta do host e o Averitor não rodar em contêiner. |
| `DOCKER_HOST` | não | Padrão `unix:///var/run/docker.sock`; no exemplo, `tcp://docker-proxy:2375`. |
| `WORKSPACE_IMAGE` | não | Padrão `ghcr.io/marceloajunqueira/averitor-workspace:latest`. É a imagem **padrão** de todos os ambientes: as Receitas só têm imagem própria se o admin preencher o campo opcional **Imagem do ambiente**. Também é a do contêiner auxiliar que ajusta o dono do diretório. Com um nome de registro (por exemplo `ghcr.io/dono/averitor-workspace:latest`), o Docker baixa a imagem sozinho. |
| `WORKSPACE_IMAGE_OPENCODE` | não | Imagem padrão do agente de conversa. Em branco, o nome é **derivado** de `WORKSPACE_IMAGE` inserindo o sufixo do agente antes da etiqueta (`ghcr.io/dono/averitor-workspace:latest` vira `ghcr.io/dono/averitor-workspace-opencode:latest`). A variável explícita vence a derivação, e o campo **Imagem do ambiente** da Receita vence as duas. O workflow `workspace-image.yml` publica as imagens. |
| `ENABLE_AGENTS` | não | Lista (separada por vírgula) de agentes de conversa ainda em validação que o admin pode escolher nesta instalação, por exemplo `opencode`. Sem ela, só aparecem o Zoo Code e o GitHub Copilot. Memória de referência do OpenCode: cerca de 370 MB ocioso e 580 MB depois de uma sessão; o padrão de 2048 MB (ajustável em Configurações, em "Recursos padrão dos ambientes") comporta. |
| `WORKSPACE_UID` | não | Padrão `1000`: o uid do usuário `averitor` dentro do ambiente. Precisa ser o mesmo da imagem do workspace. |
| `AVERITOR_MODE` | não | `standalone` (padrão: um só tenant, no domínio principal, como sempre foi) ou `multi-tenant`. Só vale na **primeira** subida: o modo fica gravado em `platform.db`, e um valor que o contradiga impede a subida. No compose do Coolify o padrão é `auto` (vale como em branco). Veja "Modos de instalação". |
| `SUPER_ADMIN_EMAILS` | não | Lista (separada por vírgula) dos super admins fixos do modo multi-tenant; `BOOTSTRAP_ADMIN_EMAIL` conta como o primeiro. Sem efeito no standalone, onde o admin da instalação acumula o perfil. |
| `TENANT_DOMAIN` | não | Sufixo dos subdomínios dos tenants no multi-tenant (os tenants ficam em `<slug>.<TENANT_DOMAIN>`); padrão (`auto`): o host de `PUBLIC_URL`. |
| `PORTAL_UPSTREAM` | não | Só multi-tenant com o gateway ligado: endereço do Averitor visto pelo gateway (por exemplo `http://averitor:8080`). Com ele o gateway também encaminha os domínios da central e dos tenants; sem ele esses domínios devem apontar direto para o Averitor no proxy do servidor. |
| `TENANT_DB_OPEN` | não | Padrão `16`: quantos bancos de tenant ficam abertos ao mesmo tempo (os demais abrem sob demanda e fecham ao ficar ociosos). Mínimo 2. |
| `AI_PROXY` | não | `1` liga o **proxy de IA**; em branco ou `0`, desligado (padrão: nada muda). Veja "Proxy de IA e consumo". |
| `AI_PROXY_ADDR` | não | Padrão `:8090`: endereço do proxy de IA dos ambientes (não pode ser a porta do portal e nunca deve ser publicado no ingresso). |
| `PUBLISHED_BACKUP_CONCURRENCY` | não | Padrão `1`, de 1 a 4: quantos backups de apps publicados (de tenants diferentes) rodam ao mesmo tempo. |
| `SERVER_PROTECT_PERCENT` | não | Padrão `90`, de 50 a 99: valor inicial do limiar de proteção do servidor (memória e disco). |

O idioma do sistema (`pt-BR`, o padrão, ou `en-US`) não é variável de ambiente: o admin escolhe em **Configurações**, e vale para o
Averitor, para o editor e para os textos que o Averitor escreve nos apps.

## Modos de instalação

O Averitor funciona em dois modos, escolhidos na instalação (spec 004):

- **Standalone** (o padrão, e o modo de qualquer instalação que já existe): um **único tenant**, no domínio de `PUBLIC_URL`, sem
  subdomínios, sem DNS nem certificado curinga. O administrador da instalação acumula o perfil de **plataforma** e vê, no mesmo portal,
  o servidor, a fila e os ambientes (a tela **Operação**). Nada na interface fala em "tenant".
- **Multi-tenant**: vários tenants, cada um num subdomínio (`<slug>.<TENANT_DOMAIN>`), com uma **central** de super admins no
  endereço de `PUBLIC_URL`. Veja "Instalar em multi-tenant". Cada tenant tem o próprio banco, a própria chave de segredos, o próprio
  login e as próprias sessões; as tarefas periódicas rodam por tenant e a falha de um não afeta os outros.

### Atualizar uma instalação existente

A atualização **não exige nenhuma ação**: ao subir pela primeira vez, o Averitor converte o `averitor.db` em dois níveis de dados
(`platform.db` para a plataforma e `tenants/<id>/tenant.db` para o único tenant), sem mudar endereço, login, sessões abertas, chaves de IA
nem conexões. O banco antigo **não é apagado**: passa a se chamar `averitor.db.pre-004`. Se a conversão for interrompida, a subida
seguinte a refaz sozinha. Uma instalação cujo banco tenha **mais de uma organização** (arranjo manual) é recusada com uma mensagem clara,
sem alterar nada.

Ordem recomendada com mais de uma instalação: atualize **primeiro a instância de teste**, valide (login, sessões abertas, chaves de IA,
apps, abrir um editor) por alguns dias e só depois as de produção, cada uma com uma cópia do `/data` antes.

Para **voltar atrás**: pare o Averitor, devolva `averitor.db.pre-004` (e os `-wal`/`-shm`, se existirem) para `averitor.db`, apague
`platform.db` e a pasta `tenants/`, e volte a imagem anterior. O que foi criado depois da atualização se perde, por isso a cópia prévia.

Os segredos (chaves de IA, tokens de Git, credenciais de publicação) passam a ser cifrados com uma chave própria do tenant, derivada de
`SECRET_KEY`. Os valores antigos continuam abrindo, e uma tarefa em segundo plano (`reselar-segredos`) os regrava aos poucos; **`SECRET_KEY`
continua sendo a chave que não pode ser perdida**.

### Exportar e importar um tenant (instalação dedicada)

`averitor tenant export --out <arquivo.tar.gz> [--slug <slug>]` grava o pacote de um tenant (numa instalação standalone, o único):
um `.tar.gz` com `manifest.json` e `tenant.db`. O pacote **não leva segredos** (chaves de IA, credenciais das conexões, variáveis dos
apps e tokens vão zerados e ficam listados no manifesto), nem sessões, nem as pastas de trabalho dos ambientes (o código está no
repositório). O arquivo é criado só para o dono e o comando se recusa a sobrescrever um existente.

`averitor tenant import <arquivo.tar.gz>` cria, numa instalação **standalone nova e vazia**, o tenant do pacote. Ele confere o formato,
o hash e a versão do esquema antes de gravar e recusa instalações que já têm apps ou pessoas, pacotes corrompidos e pacotes de esquema
mais novo, sem alterar nada. O relatório lista os segredos a recadastrar. Depois: cadastre o endereço de retorno do login, recadastre os
segredos e recrie os webhooks.

### Converter uma instalação standalone em multi-tenant

`averitor convert-to-multi-tenant --central-url <https://central…> --slug <slug> --by <seu-email> --login-provider <arquivo.json>
[--dry-run]` valida tudo (slug, endereços, login da central), guarda uma cópia do banco do tenant (`tenant.db.pre-convert-…`) e faz a
troca numa única transação. O tenant passa a viver em `<slug>.<TENANT_DOMAIN>`; o endereço atual vira alias que redireciona por 30 dias.
Quem converte e a lista `SUPER_ADMIN_EMAILS` viram super admins; as sessões são encerradas; os dados do tenant não mudam. **A conversão
inversa não existe.**

A central pode ficar no **mesmo endereço que a instalação tem hoje** (o tenant passa para `<slug>.<TENANT_DOMAIN>`): nesse caso o endereço antigo
não redireciona para o tenant, porque passa a ser da central. Ela só não pode ser o endereço do tenant.

Passo a passo (ensaie primeiro com `--dry-run`, que mostra os avisos sem gravar nada):

1. Faça **cópia do `/data`**. Prepare o DNS curinga `*.<TENANT_DOMAIN>` e o certificado curinga (ou um certificado por tenant), e um
   endereço novo para a **central**, diferente do endereço atual da instalação e do subdomínio do tenant.
2. Cadastre, no provedor de login, os endereços de retorno: `https://<central>/central/auth/callback` (login dos super admins) e
   `https://<slug>.<TENANT_DOMAIN>/auth/callback` (login do tenant). O arquivo `--login-provider` tem o OIDC da central.
3. **Pare o Averitor** e rode o comando no contêiner (ele precisa de `DATA_DIR`, `SECRET_KEY`, `TENANT_DOMAIN` e das variáveis
   de login que a instalação já tem). Se o login da central não responder, nada é alterado.
4. Ajuste `PUBLIC_URL` para o endereço da **central**, ponha `TENANT_DOMAIN`, aponte o domínio da central e o curinga para o
   Averitor e suba de novo. As sessões foram encerradas (o cookie é do endereço): todos entram de novo, com a mesma conta.
5. Se o gateway estiver em uso, os webhooks e os endereços dos apps não mudam, mas os **webhooks de Git** apontavam para o endereço
   antigo: recrie-os com `averitor tenant resync-webhooks --slug <slug>`. O endereço antigo redireciona (`GET`) por 30 dias e aceita
   os webhooks no período.

### Instalar em multi-tenant

Para uma instalação **nova** (por exemplo, o ambiente de teste), suba o mesmo compose com `AVERITOR_MODE=multi-tenant`,
`PUBLIC_URL=https://<central>`, `TENANT_DOMAIN=<domínio dos tenants>`, `BOOTSTRAP_ADMIN_EMAIL` (o primeiro super admin),
`SECRET_KEY` e `BOOTSTRAP_TOKEN` (abre o primeiro acesso da central), mais `SUPER_ADMIN_EMAILS` se quiser outros fixos. O modo fica
gravado em `platform.db` na primeira subida.

1. **DNS e certificado:** `<central>` e `*.<TENANT_DOMAIN>` apontam para o servidor; o proxy (Traefik) precisa de um certificado
   que cubra o curinga (desafio DNS) e de uma regra que mande a central e os subdomínios para a porta 8080 do Averitor, por exemplo
   ``Host(`central.exemplo.com`) || HostRegexp(`^[a-z0-9-]+\.exemplo\.com$`)``. O Averitor decide pelo cabeçalho `Host`: host que não é
   da central nem de um tenant recebe uma página neutra.
2. **Central:** abra `https://<central>`, entre com o `BOOTSTRAP_TOKEN`, cadastre o **login da central** (OIDC) e confira em
   **Super admins**. Depois de ativo, o token deixa de abrir a central.
3. **Criar um tenant:** na central, **Tenants → Novo**, com nome, slug e os e-mails dos admins. A central mostra o **link do convite**
   (uso único); quem abre o link no subdomínio do tenant entra para cadastrar o login do tenant (**Integrações**), com o endereço de
   retorno `https://<slug>.<TENANT_DOMAIN>/auth/callback`.
4. **Suspender, renomear, remover:** pela central. Suspender bloqueia o portal, a API, os webhooks, a fila e os apps do tenant (no
   gateway, "aplicativo indisponível"); o outro tenant não é afetado.
5. **Acompanhar:** `GET /api/v1/central/jobs` (com `?failing=1`) mostra a última execução de cada tarefa por tenant; a auditoria da
   central registra cada ação de super admin.

**Com um túnel do Cloudflare** (o servidor não fica exposto, o TLS termina no Cloudflare):

1. No Cloudflare, o DNS precisa de um registro **curinga** `*` (CNAME, com proxy) apontando para `<id-do-túnel>.cfargotunnel.com`, e o túnel
   de um *public hostname* `*.<TENANT_DOMAIN>` (e outro para `central.<TENANT_DOMAIN>`, se a central ficar nesse domínio) para o
   **mesmo destino que hoje atende o Averitor** (normalmente o Traefik do Coolify, `http://localhost:80`). O certificado universal do
   Cloudflare cobre `*.<domínio>` de **um** nível: `central.acme.com` e `slug.acme.com` servem; `slug.averitor.acme.com` (dois níveis) exige
   o Advanced Certificate Manager, que é pago. Prefira `TENANT_DOMAIN=acme.com`.
2. No Coolify, o campo **Domains** do Averitor leva **só a central**, com `http://` (`http://central.acme.com`): o túnel já entrega
   por HTTP, e `https://` faria o Traefik redirecionar em laço. `PUBLIC_URL` continua `https://central.acme.com` (é ele que define o
   esquema dos links e dos cookies).
3. Os subdomínios dos tenants não entram no campo Domains (o Coolify não aceita curinga): o roteador deles vai num arquivo em
   *Servers → Proxy → Dynamic Configurations* do Coolify, na entrada `http` e sem TLS (o Cloudflare já o terminou). O compose **não**
   traz etiquetas do Traefik para isso: o Coolify não substitui `${VARIÁVEL}` nas etiquetas, então elas chegariam ao Traefik com o texto
   literal. Troque `acme.com` pelo seu domínio:
   ```yaml
   http:
     routers:
       averitor-tenants-tunnel:
         rule: "HostRegexp(`^[^.]+\\.acme\\.com$`)"
         entryPoints: [http]
         priority: 1
         service: averitor-tenants-tunnel
     services:
       averitor-tenants-tunnel:
         loadBalancer:
           servers:
             - url: "http://averitor:8080"
   ```
   Confira antes com `docker exec coolify-proxy wget -qO- http://averitor:8080/healthz`. A prioridade 1 só vale quando nenhum outro roteador do
   servidor casa com o host.
4. Um curinga no túnel recebe **todo** `*.<TENANT_DOMAIN>` que não tenha entrada mais específica antes dele: ponha-o por último na
   lista de hostnames do túnel e confira que apps e painéis que já usam esse domínio seguem abrindo.

**Sem túnel, com o Traefik do Coolify** (o Coolify gera os certificados; é o caminho do gateway sem túnel descrito em "Acesso aos
apps publicados"):

1. **DNS** (no Cloudflare, ou onde estiver): `central.acme.com` e o curinga `*.acme.com` com registro `A` para o IP do servidor. Com o
   proxy do Cloudflare ligado (nuvem laranja), use o modo SSL **Full (strict)**; com "somente DNS" (nuvem cinza) o certificado do
   servidor é o que o navegador vê.
2. **Certificado curinga** do Traefik por **DNS-01** (o curinga não sai por HTTP-01): em *Servers → Proxy → Configuration* do
   Coolify, o resolvedor `letsencrypt` com o provedor `cloudflare` e o token de API do Cloudflare nas variáveis do proxy
   (`CF_DNS_API_TOKEN`, com as permissões **Zone / Zone / Read** e **Zone / DNS / Edit**, limitado à zona do domínio). Na
   configuração do proxy, troque as duas linhas `--certificatesresolvers.letsencrypt.acme.httpchallenge…` por
   `--certificatesresolvers.letsencrypt.acme.dnschallenge=true` e `--certificatesresolvers.letsencrypt.acme.dnschallenge.provider=cloudflare`,
   salve e use **Restart Proxy**. É a mesma configuração que o curinga dos apps (`*.apps.acme.com`) já exige; um resolvedor serve aos dois.
   Para pedir o curinga, crie em *Dynamic Configurations* o arquivo do Coolify (`wildcard-acme-com.yaml`, roteador de prioridade 1 com
   `tls.domains` principal `acme.com` e `*.acme.com`) e acompanhe *Proxy → Logs* até a emissão. Se o navegador mostrar
   `ERR_CERT_AUTHORITY_INVALID`, o Traefik está servindo o certificado padrão dele ("TRAEFIK DEFAULT CERT"): a emissão falhou ou o
   domínio não tem roteador com `certResolver`; o motivo está no log do proxy. Fonte: documentação do Coolify (DNS challenge e Wildcard
   certificates) e do lego (provedor Cloudflare).
3. **Central:** no campo **Domains** do Averitor no Coolify, `https://central.acme.com` (o Coolify trata esse domínio como qualquer outro).
   `PUBLIC_URL=https://central.acme.com` e `TENANT_DOMAIN=acme.com`.
4. **Tenants:** o Coolify não aceita curinga no campo Domains, então o roteador dos tenants vai num arquivo de configuração dinâmica
   do Traefik (*Servers → Proxy → Dynamic Configurations*; o nome do arquivo termina em `.yaml`). Ajuste o domínio:
   ```yaml
   http:
     routers:
       averitor-tenants:
         rule: "HostRegexp(`^[^.]+\\.acme\\.com$`)"
         entryPoints: [https]
         priority: 1
         service: averitor-tenants
         tls:
           certResolver: letsencrypt
           domains:
             - main: acme.com
               sans: ["*.acme.com"]
       averitor-tenants-http:
         rule: "HostRegexp(`^[^.]+\\.acme\\.com$`)"
         entryPoints: [http]
         priority: 1
         middlewares: [averitor-https]
         service: averitor-tenants
     middlewares:
       averitor-https:
         redirectScheme: { scheme: https, permanent: true }
     services:
       averitor-tenants:
         loadBalancer:
           servers:
             - url: "http://averitor:8080"
   ```
   `averitor` é o nome do serviço na rede `coolify` (o compose já põe o Averitor nela); confira com
   `docker exec coolify-proxy wget -qO- http://averitor:8080/healthz`. Com mais de um Averitor no servidor esse nome é ambíguo: dê um
   alias de rede diferente a cada um. A sintaxe `HostRegexp` é a do Traefik v3; confira a versão do seu proxy.
5. **Gateway:** `GATEWAY_TOKEN`, `GATEWAY_KEY`, `GATEWAY_TRAEFIK=true` e `APPS_DOMAIN=apps.acme.com` (o domínio dos apps **não** pode
   ser `acme.com`). O `GATEWAY_CONTROL_URL=http://averitor:8080` do compose continua valendo. Cada tenant preenche, na conexão de
   publicação dele, o sufixo `apps.acme.com` e o **Endereço do destino para o gateway** `http://coolify-proxy:80`. Siga o resto de
   "Com o gateway e o Traefik do Coolify, sem túnel" (o login dos apps de cada tenant abre no portal dele).
   **Apps no formato com hífen** (`nome-avt1.acme.com`, sufixo `-avt1.acme.com` na conexão de publicação, um nível só): o certificado
   curinga `*.acme.com` já os cobre, mas as etiquetas `GATEWAY_TRAEFIK` só servem ao formato com ponto. Nesse caso **não** ligue
   `GATEWAY_TRAEFIK` e acrescente ao mesmo arquivo dinâmico um roteador para o gateway, com prioridade acima da dos tenants:
   ```yaml
       averitor-apps:
         rule: "HostRegexp(`^[^.]+-avt[0-9]+\\.acme\\.com$`)"
         entryPoints: [https]
         priority: 10000
         service: averitor-gateway
         tls:
           certResolver: letsencrypt
           domains:
             - main: acme.com
               sans: ["*.acme.com"]
     services:
       averitor-gateway:
         loadBalancer:
           servers:
             - url: "http://gateway:8081"
   ```
   (`routers:` e `services:` já existem no arquivo: junte os blocos em vez de repetir as chaves.) Um slug de tenant que termine em
   `-avt1` casaria com essa regra: com este formato, evite slugs assim.
6. **Feche a porta 80 para a internet** só depois de validar, como pede a seção do gateway: aberta, a rota HTTP dos apps pula o login.
   Os portais não dependem dela (a 443 serve tudo; o redirecionamento HTTP→HTTPS é só conveniência).

Com o **gateway**: o snapshot passa a juntar os apps de todos os tenants e cada rota leva o endereço do portal do tenant, onde a
pessoa faz o login do app. O gateway continua lendo o snapshot pelo endereço interno (`GATEWAY_CONTROL_URL=http://averitor:8080`): as rotas `/internal/gateway/*` respondem em qualquer host (exigem o token). Um app nunca pode ocupar o host de um portal nem o de outro tenant: a rota é descartada e o log avisa.

O proxy de IA (`AI_PROXY=1`) serve todos os tenants: a credencial do ambiente identifica o tenant, e o consumo de cada um vai para o
banco dele.

Em multi-tenant **não** existe a tela de operação do servidor dentro do tenant: a operação global (servidor e ambientes de todos os
tenants) é da central (`/api/v1/platform/*`, ainda sem tela). Limites por plano, fila justa entre tenants e cotas de IA da plataforma
**ainda não existem**: todos os tenants dividem o servidor sem limite individual.

### Recriar os webhooks de um tenant

`averitor tenant resync-webhooks --slug <slug>` recria os webhooks de Git e os ganchos de publicação dos apps do tenant com o endereço
dele (também disponível como `--resync-webhooks` na importação). Os webhooks antigos não são apagados. Um app que falhar aparece como
pendente no relatório, sem impedir os outros.

### Juntar várias instalações em uma só

`averitor tenant import-installation` traz uma instalação standalone existente como tenant de uma instalação multi-tenant, **sem
alterar a origem** (ela pode ficar montada só para leitura) e sem recadastrar os segredos, desde que se informe a chave da origem.

1. **Atualize as origens** para esta versão (a ordem recomendada acima: teste primeiro) e confirme que funcionam. A importação lê
   tanto o formato novo (`platform.db` + `tenants/<id>/tenant.db`) quanto o anterior (`averitor.db`).
2. **Pare cada origem** antes de importá-la: a importação recusa uma origem com ambientes ligados ou com dados pendentes no `-wal`.
3. Suba a instalação multi-tenant **nova e vazia**, com `AVERITOR_MODE=multi-tenant`, `TENANT_DOMAIN`, `SUPER_ADMIN_EMAILS` e **uma
   `SECRET_KEY` própria**; monte o volume de dados de cada origem com `:ro` (por exemplo em `/origens/filial-a`).
4. Guarde a `SECRET_KEY` de cada origem num arquivo (só o valor, uma linha; **nunca** em argumento nem em variável de ambiente) e
   ensaie: `averitor tenant import-installation --source-data /origens/filial-a --slug filial-a --source-secret-key-file /chaves/filial-a --dry-run`.
   O relatório mostra as contagens, quantos segredos seriam regravados e quais precisariam de recadastro.
5. Rode sem `--dry-run`, uma origem por vez. O tenant nasce em `provisioning` e só vira `active` no fim; se o comando for interrompido,
   **repita o mesmo comando**: ele refaz os passos sem duplicar nada. As pastas dos apps são copiadas para `workspaces/<appId>`
   conferindo contagem de arquivos e tamanho (`--no-copy-workspaces` pula a cópia quando o volume já é compartilhado de outro modo).
6. Depois de cada importação: cadastre o endereço de retorno do login do tenant (`https://<slug>.<TENANT_DOMAIN>/auth/callback`) no
   provedor de login, recrie os **webhooks de Git** dos apps apontando para o endereço novo e, só então, passe o tráfego.
   As sessões abertas não migram (o cookie é do endereço): todos entram de novo.
7. Mantenha a origem **parada**, não apagada, por alguns dias, como caminho de volta.

Recusas (antes de gravar qualquer coisa): slug em uso ou reservado; id de app igual ao de outro tenant (as pastas de trabalho são
compartilhadas por id); origem com ambiente ligado, com `-wal` pendente, de esquema mais novo que esta versão, com mais de uma
organização ou com arquivo ilegível nas pastas de trabalho.

## Proxy de IA e consumo

Com `AI_PROXY=1`, o Averitor passa a ser a **única passagem** das chamadas de IA dos ambientes de edição: o ambiente recebe uma
**credencial do proxy** (`avt_…`) no lugar da chave real, e o proxy troca a credencial pela chave real, repassa a chamada ao provedor
e **mede** o consumo por app e por pessoa (quem detinha o editor na hora). Desligado (padrão), nada disso existe e os ambientes
recebem a chave como sempre.

**O que muda ao ligar**
- Só os ambientes que **ligarem depois** usam o proxy. Os que já estão ligados seguem com a chave direta até serem desligados e
  ligados de novo (ninguém é reiniciado à força).
- A chave real **nunca entra no ambiente**: nem no arquivo, nem em variável, nem na configuração do agente (o OpenCode e o Zoo Code
  apontam para `http://averitor-ai:8090/v1`). Erros do provedor que ecoem a chave são limpos antes de chegar ao ambiente.
- O Averitor entra em cada rede de ambiente também com o apelido `averitor-ai`. Não publique a porta do proxy (`AI_PROXY_ADDR`) no
  ingresso: ela só precisa ser alcançada de dentro das redes dos ambientes.
- A credencial vale enquanto o ambiente roda e é revogada ao desligá-lo (vale na hora). A chave real é lida a cada chamada: alterar
  o cadastro da chave de IA vale já na chamada seguinte, e uma chave removida faz o proxy responder "a chave de IA deste app foi removida".
- Cada ambiente faz até 8 chamadas simultâneas, o corpo do pedido vai até 20 MB, e uma resposta que fique 120 s sem dados é cortada.
- O GitHub Copilot não passa pelo proxy (ele usa a autenticação do próprio GitHub).

**Onde ver o consumo:** menu **Governança → Consumo de IA**. Mostra chamadas, tokens (entrada, saída e cache), custo, latência média
e chamadas estimadas, agrupados por app, pessoa, chave, modelo ou dia (UTC), com filtro de período e exportação em CSV. O custo usa
os preços cadastrados em cada chave de IA (dólares por milhão de tokens); sem preços, o custo fica em zero. Quando o provedor não
informa o uso, o proxy **estima** (caracteres ÷ 4) e marca a chamada como estimada. Os eventos ficam 12 meses.

**Diagnosticando um problema de IA num ambiente (por exemplo, erros 429 de limite do provedor):** a mesma tela lista as **últimas 20
falhas** do período com app, pessoa, modelo, status e o **motivo devolvido pelo provedor**. Para cada falha mostra também o que o
pedido pedia (tamanho, nº de mensagens e de ferramentas, teto `max_tokens` de saída), quantas chamadas daquele ambiente estavam
**em andamento ao mesmo tempo** e os **cabeçalhos de limite da resposta** (`Retry-After`, `x-ratelimit-*`, ids de requisição, que o
suporte do provedor costuma pedir). Os agrupamentos **Minuto mais pesado** e **Chave · minuto mais pesado** listam os 100 minutos (UTC) com mais tokens: compare o pico
com o limite de tokens por minuto do seu provedor (o segundo separa por chave, útil quando a conta tem um limite global e cada área usa uma chave). A coluna **Pico simultâneas** mostra o maior número de chamadas ao mesmo tempo
num ambiente. Uma chamada que nem chegou ao provedor aparece como "sem resposta" com a causa de rede. Erros não são cobrados.
O conteúdo das mensagens **não** é gravado.

**OpenCode: imagens e custo da sessão.** O `opencode.json` gerado passa a declarar, por modelo, `attachment`/`modalities` (imagens) e
`cost` (preços) a partir do que está marcado na chave de IA: **Suporta imagens**, preços de entrada/saída e, se a chave usa cache de
prompt, preços de cache. Sem essa declaração o OpenCode não envia imagens ao modelo nem calcula custo (verificado com a versão 1.18.35).
Vale para ambientes iniciados depois da atualização; a chave precisa ter esses campos preenchidos.

**Cache de prompt (DeepSeek e similares).** O cache do DeepSeek é automático no provedor: a marcação "O modelo tem prompt cache" da chave
só faz o Zoo Code marcar o cache nos pedidos, e o Foundry recusa isso, então deixe-a desligada. O **preço de leitura do cache** agora
é informado à parte e vale mesmo com a marcação desligada. O proxy lê os tokens servidos do cache na resposta (`prompt_tokens_details.cached_tokens`
ou `prompt_cache_hit_tokens`) e cobra essa parte pelo preço de leitura. Se a coluna **Cache** da tela de consumo ficar em zero com
pedidos que repetem o mesmo prefixo, o provedor não está informando o cache e o custo medido será o teto (sem desconto).

**Compatibilidade com provedores:** para ter o uso exato no streaming, o proxy pede `stream_options.include_usage` ao provedor. Se um
provedor recusar esse campo, o proxy aprende, refaz a chamada sem ele e passa a **estimar** o uso daquela chave (o ambiente não vê
erro). Azure OpenAI e Azure AI Foundry usam o endereço `/openai/v1` e o cabeçalho `api-key`, como o cadastro da chave já distingue.

**Limites desta versão:** cotas por plano, tetos de gasto, modelos da plataforma e o aviso de ambientes ainda com a chave direta fazem
parte do modo multi-tenant e ainda não existem; o relatório mede, mas não bloqueia.

**Voltar atrás:** retire `AI_PROXY` (ou ponha `0`) e reinicie; os ambientes que ligarem depois recebem a chave direta de novo. As
tabelas `ai_credentials` e `ai_usage_events` ficam no banco do tenant (vazias ou com o histórico) e não atrapalham.

## docker-socket-proxy

O Averitor **não** recebe o socket do Docker diretamente. O `docker-socket-proxy` expõe só o necessário:
contêineres, redes, imagens e exec (`CONTAINERS`, `NETWORKS`, `IMAGES`, `EXEC`, `POST`, `DELETE`). Volumes, swarm,
serviços, segredos e sistema ficam negados. A rede do proxy é interna (sem saída para a internet).

## Onde ficam os dados (backup)

Tudo o que precisa de backup está em **um lugar só: `/data`** (o volume `averitor_data`, ou a pasta indicada em `DATA_HOST_PATH`):

- `platform.db` (e `-wal`/`-shm`): dados da plataforma (tenants, hosts, auditoria e alertas da central, estado das tarefas).
- `tenants/<id>/tenant.db` (e `-wal`/`-shm`): usuários, áreas, Receitas, apps, auditoria, métricas do tenant. Em uma instalação anterior
  à spec 004 o banco era o `averitor.db`, que fica guardado como `averitor.db.pre-004` depois da atualização.
- `workspaces/{appId}/home`: o diretório de cada ambiente (arquivos, conversa com a IA, extensões, chaves).
- `cache/npm/{areaId}`: cache de pacotes do npm, compartilhado só entre os apps da mesma área (descartável: pode ser apagado sem perda; só deixa as próximas instalações mais lentas). Não entra no limite de disco dos apps nem nos backups.
- `backups/workspaces/{appId}/*.tar.gz`: cópias compactadas do diretório de cada app, feitas pelo próprio Averitor (veja abaixo). Instalações anteriores à spec 007 tinham `backups/{appId}/`: a pasta é movida para `backups/workspaces/{appId}/` na subida (idempotente).
- `backups/apps/{appId}/*.avpub`: backups cifrados dos **apps publicados** (dados persistentes + variáveis; veja "Backup dos apps publicados"). O backup do Averitor continua em `instance-backups/`.

Para um backup consistente dos bancos, use `sqlite3 platform.db ".backup 'copia.db'"` e o mesmo em cada `tenants/<id>/tenant.db` (ou pare o Averitor por um instante).
Guarde também a `SECRET_KEY`. Os apps já publicados **não** dependem do Averitor para continuar no ar.

### Backup dos dados dos apps

Uma vez por dia, a partir da hora configurada em **Configurações → Backups** (padrão 3h, fuso do servidor), o Averitor compacta
`workspaces/{appId}` em `backups/workspaces/{appId}/AAAAMMDDTHHMMSSZ-auto.tar.gz` e apaga os backups mais velhos que o prazo configurado (padrão 7 dias; 0 desliga;
o mais recente nunca é apagado). Em **Governança → Backups**, o admin vê todos os apps com o espaço ocupado pelos backups; ao clicar num app, vê os
backups dele, faz um manual, exclui ou restaura (a lista de apps também leva a essa tela). Restaurar desliga o ambiente, guarda o estado
atual como backup `pre-restore` e troca a pasta pelo conteúdo do backup. A compactação e a restauração rodam num contêiner auxiliar (a imagem do ambiente,
que precisa ter `tar` e `gzip`) com acesso a `/data/workspaces` e `/data/backups`.

**Onde guardar (Configurações → Backups → Onde guardar os backups):** duas caixas, **Servidor** (padrão: o mesmo disco do `/data`) e **Backup externo (integração)**; marque uma ou as duas.
O destino externo é uma integração do tipo **Backup externo** (**Integrações → Backup externo**; hoje, Google Drive). Depois de gerar o backup, o
Averitor o envia à integração (pelo agente, se o ambiente está em outro host) e, no modo só externo, tira a cópia do servidor. Restaurar uma cópia que só
existe no externo baixa o arquivo antes de desligar o ambiente. Retenção e exclusão valem nos dois lugares; o backup "antes de restaurar" fica só no servidor.
Se o envio falhar, o backup do servidor é mantido e o admin recebe o alerta de backup falhou. Excluir um app apaga os backups do servidor, **não** os do
externo (apague-os no Drive se quiser). Sem integração cadastrada, tudo continua só no servidor.

### Layout de pastas nos destinos externos

Dentro da pasta (Drive) ou do prefixo (S3) configurado: `workspaces/{appId}/` (backups dos ambientes), `apps/{appId}/` (apps publicados) e o backup do Averitor na raiz (`averitor-instance/`). No **multi-tenant**, a raiz de cada tenant é a pasta do slug dele (no S3, o prefixo fica fixo no slug do primeiro uso; no Drive a pasta acompanha a renomeação do slug), com `apps/` e `workspaces/` dentro. `workspaces`, `apps` e `averitor-instance` são nomes reservados (não podem ser id de app). Instalações anteriores guardavam `{pasta}/{appId}/`: antes do primeiro backup do dia o Averitor **move** o que existe para `workspaces/` (idempotente e retomável; se cair no meio, continua na próxima vez; a listagem lê os dois layouts até terminar) ou, no multi-tenant, para `{slug}/workspaces/`. `POST /api/v1/backups/migrate-layout` (admin) força a migração agora. Nada é apagado.

### Backup dos apps publicados (spec 007)

Para o app cuja publicação é gerenciada pelo Averitor (Coolify), um job por hora (`backup-apps-publicados`, na hora configurada em **Configurações → Backups**) faz um backup por dia **sem parar o app**: um contêiner auxiliar efêmero (a imagem do ambiente, sem rede) monta cada volume em somente leitura e gera um `tar`; o Averitor soma as variáveis lidas pela API do Coolify, cifra tudo (AES-256-GCM, chave derivada da `SECRET_KEY` **por tenant**; formato `.avpub`) e grava em `backups/apps/{appId}/` e/ou no destino externo. Cada arquivo é conferido (SHA-256 de cada volume) antes de valer. Retenção igual à dos ambientes; a cópia "antes de restaurar" (as 3 últimas) fica só no servidor.

- **Só com o Coolify no mesmo servidor.** O Averitor acha os contêineres do app no Docker local (rótulo `coolify.managed=true` + UUID do app no nome/projeto compose). Com o Coolify em outro servidor ou o app não encontrado, ficam só as variáveis ("só variáveis", com o motivo).
- **`docker-socket-proxy`:** nada novo. A cópia usa só `CONTAINERS` e `POST` (o auxiliar monta o volume pelo nome); `/volumes` continua negado. Não é preciso liberar pastas do Coolify.
- **Espaço:** o backup precisa de cerca de 2,2× o tamanho dos dados livres em `/data` (o `tar` e o arquivo cifrado); sem espaço, o backup falha com alerta e nada é gravado pela metade. O processo do Averitor fica em poucos MB mesmo com 5 GB (tudo em fluxo; `tests/memory/published_backup_test.go`).
- **Configuração própria:** retenção, hora e destino dos apps publicados ficam em **Configurações → Backups → Backup dos apps publicados** (`GET/PUT /api/v1/published-backups/config`, em chave própria de `org_settings`); enquanto não gravada, espelha a dos ambientes. O backup do próprio Averitor segue a dos ambientes.
- **`PUBLISHED_BACKUP_CONCURRENCY`** (1 a 4, padrão 1): quantos backups de apps (de tenants diferentes) rodam ao mesmo tempo.
- **Limite de volumes:** padrão 5 GB por app (100 MB a 2 TB), exceção por tenant e por app. Standalone: **Configurações → Backups**. Multi-tenant: central (**Backup → Limite dos apps**). Acima do limite o Averitor recusa ligar, reiniciar, republicar, aplicar variáveis e ativar o tenant (422 `volume_limit_exceeded`, com tamanho, limite e contato); parar e consultar nunca são recusados e o app no ar não cai. **Limitação:** o deploy que o Coolify faz ao receber o push do Gitea não passa pelo Averitor e não é bloqueado.
- **Restaurar** (admin): `POST /api/v1/apps/{id}/published-backups/{nome}/restore` com `dryRun` mostra o plano (sem valores); com `confirm` guarda a cópia do estado atual, para o app, troca os dados, espelha as variáveis (as que não estavam no backup são removidas) e religa. Antes de trocar os dados o arquivo é todo conferido (se estiver corrompido, nada é alterado); se algo falhar depois, o erro aparece e a cópia "antes de restaurar" permite desfazer restaurando-a.
- **Instalação nova:** restaure primeiro o backup do Averitor (`averitor restore`, abaixo) com a mesma `SECRET_KEY`; depois restaure cada app publicado pela tela **Governança → Backups**.
- **Monitoramento:** a Operação mostra, para cada app publicado no mesmo servidor, estado, memória, CPU e armazenamento (medido a cada hora e antes de ligar), com histórico de 7 dias e alerta ao cruzar 100% do limite.

### Averitor Padrão (destino padrão dos backups)

Em **Configurações → Backups**, a caixa **Averitor Padrão** é o destino padrão (antes "Servidor"); a outra é a integração própria (Google Drive/S3), e dá para marcar as duas.

- **Standalone:** o Padrão é a pasta de backups do servidor (`/data/backups`).
- **Multi-tenant:** a central define o Padrão no menu **Backup → Averitor Padrão**: a pasta do servidor ou uma **integração de backup da central** (Drive/S3). Com integração, quem não configurou nada (ou escolheu o Padrão) tem os backups enviados direto a ela e **nada fica no disco do servidor**; no Drive/S3 cada tenant ganha uma subpasta/prefixo próprio (chave = id do tenant; no Drive a pasta leva o nome do tenant). Se o tenant marcar também a integração própria, o mesmo arquivo vai aos dois destinos. Trocar o Padrão vale para os backups novos; os existentes não são movidos (os que estão na pasta do servidor seguem até a retenção apagar).
- O backup do próprio Averitor (abaixo) também usa o Padrão quando a central marca **Averitor Padrão**.

### Backup do próprio Averitor (instalação)

Além dos apps, o Averitor guarda a **sua própria configuração**: `platform.db` (multi-tenant) e o banco de cada tenant (`tenants/{id}/tenant.db`; no standalone, só o do tenant único). Uma vez por dia (job `backup-averitor`, mesma hora da retenção dos apps) e sob demanda ele gera `/data/instance-backups/averitor-AAAAMMDDTHHMMSSZ-{auto|manual}.tar.gz.enc`: cópias consistentes dos bancos (`VACUUM INTO`, sem parar o serviço) num `tar.gz` com manifesto (tamanho e SHA-256 de cada arquivo), **cifrado** com AES-256-GCM (chave derivada da `SECRET_KEY`). Os arquivos dos apps (`workspaces/`) não entram, pois já têm o backup próprio.

- **Standalone:** segue as mesmas configurações dos apps (**Configurações → Backups**: onde guardar, integração e retenção); lista e botão **Fazer backup do Averitor agora** em **Governança → Backups**.
- **Multi-tenant:** configuração própria da central (menu **Backup** da central), com retenção, horário, destino e **integrações de backup próprias** (Google Drive/S3, guardadas em `platform.db` e cifradas com a chave da plataforma; independem das integrações de cada tenant).
- Falha no backup gera alerta (`alert.instance_backup_failed`) e o último erro aparece na tela. Nada é apagado por falha.

**Guarde a `SECRET_KEY` fora do servidor** (cofre de senhas): sem ela o backup não abre. O restauro é feito **offline**, com o serviço parado:

```sh
export SECRET_KEY=...            # a mesma da instalação que gerou o backup
averitor restore averitor-20261104T030000Z-auto.tar.gz.enc --data-dir /data          # instalação nova/vazia
averitor restore <arquivo> --data-dir /data --force   # já existem bancos: os atuais viram *.pre-restore-<data>
```

O comando valida os SHA-256 do manifesto antes de gravar e nunca apaga o que existe (com `--force`, renomeia). Ao subir de novo, o Averitor aplica as migrações pendentes. Os apps (`workspaces/`) voltam pelo backup de cada app.

## Acesso aos apps publicados

Cada app tem uma política de acesso com **três opções** (aba **Acesso** da publicação do app):

| Opção | Quem entra | Quem pode escolher |
|---|---|---|
| Aberto para as áreas selecionadas | Administradores e os membros das áreas marcadas | Admin, ou o membro liberado (só áreas das quais faz parte) |
| Aberto para e-mails específicos | Administradores e os e-mails da lista | Admin ou membro liberado |
| Público | Qualquer pessoa, sem login | **Somente o admin**, com confirmação; os demais veem a opção desativada |

Quem executa a política é o **Cloudflare Zero Trust** (recomendado) ou, opcionalmente, o gateway próprio do Averitor.

### Cloudflare Zero Trust (Access)

O Cloudflare cuida do login e do certificado; o Averitor só cria e mantém a política de cada app (uma *Access application* por
endereço de app, com uma política chamada "Averitor: <nome do app>" que libera os e-mails e os domínios calculados, ou `bypass` para os públicos).
As políticas criadas por versões antigas (todas só "Averitor") são renomeadas sozinhas na próxima sincronização, sem duplicar nada).

1. No Cloudflare, o túnel, o *public hostname* dos apps (por exemplo `*.apps.exemplo.com`, ou um por app) e o provedor de login do
   Zero Trust (Google, Microsoft, e-mail com código...) continuam sendo feitos por você, uma vez.
2. Crie um **token de API** com a permissão **Account → Access: Apps and Policies → Edit** e anote o **ID da conta** (32 caracteres).
3. No Averitor, em **Integrações → Acesso aos apps**, escolha **Cloudflare** e informe o ID da conta, o token e (opcional) a duração
   da sessão. Use **Testar** para validar o token.
   Para a opção **Aberto para o domínio** (qualquer e-mail de um domínio entra, sem lista), preencha também **Domínios de e-mail autorizados**
   nessa integração (por exemplo, `acme.com`): o Averitor os envia ao Cloudflare como a regra `email_domain`. Em branco, a opção não aparece nos
   apps. Sem o gateway, o login dos apps não existe, então essa lista é a única fonte dos domínios. Se a integração do Cloudflare não estiver
   cadastrada, o Averitor trata o acesso como controlado fora dele (a aba **Acesso** só informa isso e nada é enviado ao Cloudflare).
4. Pronto: ao salvar a política de um app, o Averitor a sincroniza com o Cloudflare (o estado aparece na aba **Acesso**, com **Tentar de
   novo** em caso de falha). Uma tarefa do agendador (`sincronizar-acesso`, a cada minuto) reaplica o que mudou sem passar pelo portal,
   como a entrada ou saída de membros das áreas. Excluir o app remove a aplicação do Cloudflare.

Observações: o token nunca é exibido nem gravado em texto; se o Cloudflare estiver fora do ar, a política fica pendente e é reenviada
depois; apps públicos viram uma política de *bypass*. Um app só é sincronizado se tiver endereço publicado.

### Gateway próprio (opcional)

Os apps nascem **protegidos**: só entram admins, membros da área do app e pessoas que o admin liberou por e-mail. O login é
feito por um provedor próprio dos apps (Google, Microsoft 365 ou outro OpenID Connect), independente do login do Averitor. O
admin torna um app **público** só com confirmação, no painel de acesso do app.

O gateway (`averitor gateway`, serviço `gateway` do `deploy/compose.coolify.gateway.yaml`) é um processo separado e sem banco.
Para usá-lo, no Coolify troque o **Docker Compose Location** do recurso para `/deploy/compose.coolify.gateway.yaml` (o arquivo
padrão `compose.coolify.yaml` não o inclui) e preencha `GATEWAY_TOKEN` e `GATEWAY_KEY`. Ele busca no
Averitor um *snapshot* do acesso (quem entra em cada host), guarda uma cópia em `/data/gateway/snapshot.json` e encaminha as
requisições ao destino de publicação. Por isso:

- **Averitor parado**: quem já tem sessão continua entrando nos apps e os públicos seguem no ar; ninguém novo consegue entrar
  (o login passa pelo Averitor) e o gateway segue com o último snapshot, sem ver mudanças de acesso até o Averitor voltar.
- **Revogação**: retirar uma pessoa vale em segundos com o Averitor no ar (o gateway espera mudanças) e, no pior caso, no prazo
  de **revogação** definido em Configurações (padrão 5 minutos), porque a autorização é reavaliada no snapshot a cada requisição.

### Gateway ligado ou desligado (automático)

O gateway só é usado quando `GATEWAY_TOKEN` e `GATEWAY_KEY` estão **as duas** definidas (não há opção em
Configurações). Por isso há dois arquivos de compose, e você escolhe no Coolify em **Docker Compose Location**:

| Arquivo | Gateway | Quando usar |
|---|---|---|
| `deploy/compose.coolify.yaml` (padrão) | Não tem o serviço nem as variáveis | A proteção dos apps é feita por fora (por exemplo, túnel do Cloudflare com Access) ou os apps não precisam de login |
| `deploy/compose.coolify.gateway.yaml` | Serviço `gateway` e as duas variáveis | O Averitor controla o acesso aos apps (login Google ou Microsoft, lista por e-mail) |

Sem o gateway **e sem uma integração de acesso** (Cloudflare):
- os apps novos nascem **sem gestão de acesso** (`unmanaged`) e aparecem assim no portal, mesmo que estejam marcados como
  protegidos no banco;
- o painel de acesso só informa que o controle é externo, a gravação da política responde `access.external`,
  e as Configurações escondem o login dos apps;
- não há alerta de "login dos apps indisponível";
- variáveis, progresso, logs, histórico, reiniciar, voltar versão e publicar continuam iguais.

Para ligar o gateway depois, troque o arquivo, defina as duas variáveis e proteja os apps existentes um a um no painel de
acesso. Definir só uma das duas impede o Averitor de subir (erro de configuração).

### Com o gateway e um túnel do Cloudflare

Se quiser que o Averitor controle o acesso (login Google ou Microsoft, lista por e-mail) mesmo usando túnel, o túnel passa a
encaminhar o domínio dos apps ao gateway em vez do Traefik: no Cloudflare Zero Trust, o *public hostname*
`*.apps.exemplo.com` aponta para `http://gateway:8081` (se o `cloudflared` estiver na rede `coolify`) ou para o endereço do
host e a porta 8081. Desligue o Access desses hostnames para não pedir login duas vezes, e feche o Traefik a conexões que não
venham do gateway.

Topologia e requisitos de rede:

1. Os endereços dos apps (registro curinga, por exemplo `*.apps.exemplo.com`) devem apontar para o **ingresso** que termina o
   TLS (túnel ou balanceador), e este encaminha ao serviço `gateway` (porta 8081), **não** ao Traefik do Coolify.
2. O Traefik do Coolify só deve aceitar conexões do gateway (firewall ou regra de rede); senão, quem descobrir o endereço
   direto pula o login. Em **Integrações**, no destino de publicação, preencha o campo **Endereço do destino para o gateway**
   (por exemplo `http://coolify-proxy:80`, alcançável pela rede `coolify`). O endereço é de confiança do admin: o gateway
   encaminha tudo o que é de um app a ele, então aponte só para o Traefik do Coolify.
3. `/internal/gateway/*` (snapshot e heartbeat) **não** pode ser roteado no ingresso: só o gateway fala com essas rotas, pela
   rede interna, com o bearer `GATEWAY_TOKEN`.
4. O app recebe `X-Averitor-User-Email`, `X-Averitor-User-Name` e `X-Averitor-Gateway: 1`; qualquer cabeçalho de identidade
   enviado pelo cliente é descartado. Apps não podem usar o prefixo `/_averitor/` (reservado ao gateway).
5. Em **Integrações → Provedores de login**, cadastre o login dos apps (OIDC) e, em **Configurações**, escolha-o em *Login dos
   apps*. No provedor, registre o endereço de retorno `{PUBLIC_URL}/apps-auth/callback` (a tela mostra com botão de
   copiar). O GitHub não serve como login dos apps.
6. **Rotação dos segredos**: troque `GATEWAY_TOKEN` e `GATEWAY_KEY` nos dois serviços e reinicie ambos. Trocar a
   chave encerra as sessões dos apps (todos fazem login de novo).

O indicador "Protegido e recebendo tráfego" do painel de acesso e o alerta "login dos apps indisponível" (gateway sem avisar por
3 minutos, ou provedor de login sem resposta) dependem do aviso periódico (*heartbeat*) que o gateway envia ao Averitor.

### Com o gateway e o Traefik do Coolify, sem túnel

Sem Cloudflare, o Traefik do Coolify é o ingresso: ele termina o TLS e entrega os apps ao gateway, que valida o login e
encaminha de volta ao próprio Traefik pela rede interna. O gateway não precisa de certificado (fala HTTP na porta 8081).

```mermaid
flowchart LR
  U[Usuário] -->|443| T[Traefik: TLS]
  T -->|"*.apps.exemplo.com"| G[gateway: login e regras]
  G -->|"rede interna, porta 80"| P[Traefik: rota do app]
  P --> A[App]
```

1. **DNS**: um registro curinga `*.apps.exemplo.com` apontando para o IP do servidor.
2. **Certificado curinga**: no Coolify, em *Servers → Proxy → Configuration*, configure no Traefik o desafio **DNS-01** do seu
   provedor de DNS (o curinga não sai por HTTP-01) e use o nome do resolvedor em `CERT_RESOLVER` (padrão `letsencrypt`).
3. **Variáveis do Averitor**: `GATEWAY_TRAEFIK=true` e `APPS_DOMAIN=apps.exemplo.com` (o sufixo dos apps, sem
   `http://`). Elas ligam as etiquetas do serviço `gateway` em `compose.coolify.gateway.yaml`.
4. **Destino de publicação** (Integrações, conexão do Coolify): **sufixo de domínio** `apps.exemplo.com` (com um hífen no começo, como
   `-instancia.exemplo.com`, o endereço vira `nome-instancia.exemplo.com`, sem ponto: serve para túnel ou certificado de um só nível de
   subdomínio; as etiquetas do Traefik deste modo valem só para o formato com ponto), **esquema do domínio**
   `http` e **Endereço do destino para o gateway** `http://coolify-proxy:80`. Com `http`, o Coolify cria só a rota da porta 80
   (sem redirecionamento nem certificado por app); o Averitor continua guardando e devolvendo a pessoa ao endereço `https://`.
5. **Feche a porta 80 do servidor para a internet** (firewall, ou removendo o mapeamento `80:80` da configuração do proxy no
   Coolify). Aberta, quem souber o IP chama o app direto, com o cabeçalho `Host`, e pula o login. O gateway a alcança pela
   rede `coolify`, sem passar pelo host.

O Averitor e o Coolify seguem nos próprios domínios, normalmente pela 443. Sem o Cloudflare, não há esconder o IP de origem,
WAF nem proteção contra DDoS na borda. As etiquetas usam a sintaxe `HostRegexp` do Traefik v3 e a prioridade alta faz o
gateway vencer a rota do app na 443; confira com um app de teste antes de usar em produção.

## Hosts de ambientes (vários servidores)

Por padrão os ambientes de edição rodam no mesmo Docker da central. Com a spec 005 você pode cadastrar **outros servidores
Docker** (hosts) e deixar o Averitor distribuir os ambientes entre eles, sem a pessoa que edita notar. O painel, os bancos,
o proxy de IA e o gateway continuam na central. Quem **não cadastra nenhum host** não muda nada. Detalhes do desenho:
[specs/005-workspace-hosts/](../specs/005-workspace-hosts/).

**Como funciona:** cada host roda um *agente* (`averitor agent`, o mesmo binário/imagem) que a central chama por **HTTPS**, com
um token por host. O agente só expõe operações de ambiente (ligar, desligar, terminal, arquivos, backups); não há passagem para
o Docker. O ambiente remoto chama a IA pelo mesmo endereço fixo de sempre; o agente encaminha para o proxy de IA da central e
a chave real nunca chega ao host.

**Preparar a central (uma vez):**

1. Publique o proxy de IA num domínio HTTPS (no Coolify: *Domains* do serviço → porta `8090`, por exemplo
   `https://ai.exemplo.com.br`) e defina `AI_PROXY_PUBLIC_URL` com esse endereço (só `https://`). O proxy só aceita a
   credencial de cada ambiente e limita tentativas inválidas.
2. Opcionais (o padrão serve): `HOSTS_HEALTH_INTERVAL` (30s), `HOSTS_FAIL_THRESHOLD` (3), `HOSTS_RECONCILE_INTERVAL` (5m),
   `HOSTS_WORKERS` (8). O limite de segurança de cada host (padrão 90%) vem de `SERVER_PROTECT_PERCENT` e pode ser mudado por host na tela.

**Preparar um host (cada servidor):**

1. Instale Docker (e o Coolify, ou outro proxy reverso com HTTPS).
2. Em **Operação → Servidores → Adicionar servidor** (ou na central, em **Servidores**), informe o nome e a URL HTTPS do agente.
   A tela mostra o **token uma única vez** e as variáveis prontas.
3. No host, suba [compose.agent.yaml](compose.agent.yaml) com `AGENT_TOKEN`, `AGENT_ALLOW_CIDR`, `AI_UPSTREAM` (o `AI_PROXY_PUBLIC_URL` da
   central) e `WORKSPACE_IMAGE` (a mesma da central, publicada no ghcr.io e **pública**, ou construída à mão no host). Aponte o domínio do agente
   (*Domains*, sem precisar informar a porta: o agente escuta na `8080`, como a central). Nunca use `ports:`. O compose **constrói** a imagem do Averitor a partir do repositório (como o da central), então a
   versão do agente é sempre a do código implantado.
   **Com repositório privado (Coolify + deploy key):** (a) no Coolify do host, *Keys & Tokens → Private Keys → Add* (gere uma chave) e copie a
   chave **pública**; (b) no GitHub, repositório → *Settings → Deploy keys → Add deploy key*, cole a pública, **sem** marcar escrita; (c) no
   Coolify, *Project → New Resource → Private Repository (with Deploy Key)*, escolha a chave, informe `git@github.com:DONO/averitor.git`, branch
   `main`, *Build Pack* **Docker Compose** e *Docker Compose Location* `/deploy/compose.agent.yaml`; (d) preencha as variáveis na tela do recurso;
   (e) no serviço `agent`, em *Domains*, informe `https://host1.exemplo.com.br` (com túnel do Cloudflare, `http://`); (f) **Deploy** e confira nos logs "agente ouvindo".
   O DNS do domínio precisa apontar para o servidor antes (o Traefik emite o certificado sozinho).
   **Se o domínio não responde (timeout / "no available server"):** confira no Coolify se o serviço `agent` está *healthy*. O Traefik não roteia
   para contêiner *unhealthy*; o `compose.agent.yaml` já substitui o HEALTHCHECK da imagem (que consulta `/healthz`, rota que o agente não tem) por um que só espera uma resposta HTTP.
   Pelo navegador o agente responde 401/403 (exige token): isso é o esperado e prova que o roteamento funciona.
4. Em **Testar conexão**, confira Docker, arquitetura, memória, disco, imagem e permissões; depois **Ativar**. As imagens são multiarquitetura
   (amd64 e arm64), então um host de arquitetura diferente da central é aceito, com um **aviso**: ele recebe ambientes novos normalmente, mas
   mover ambientes ou tenants **com dados** entre arquiteturas diferentes é recusado (binários nativos em `node_modules`, ambientes Python etc.).
   Se a imagem do ambiente ainda não está no host, o **Testar conexão** inicia o download **em segundo plano** e o item "Imagem do
   ambiente" mostra "baixando…" (pode levar alguns minutos); a janela repete o teste sozinha a cada 4 s e pode ser fechada sem interromper o download. Se falhar, o item "Imagem do ambiente" mostra o motivo; confira também `docker pull <WORKSPACE_IMAGE>` no host.

**Recomendações de segurança:**

- **Origem da central (`AGENT_ALLOW_CIDR`, opcional e recomendado):** ao cadastrar o servidor, informe em *Origem da central* o IP
  (ou CIDR) de onde a central acessa o agente, por exemplo `203.0.113.10, 10.0.0.0/24` (até 16, separados por vírgula). A tela
  mostra o `AGENT_ALLOW_CIDR` pronto nas variáveis de instalação; ponha-o no compose do agente. Fora da lista o agente responde
  `403 origin_forbidden` **antes de olhar o token** (sem gastar a cota de falhas); atrás do Traefik do Coolify vale o último
  endereço do `X-Forwarded-For`, o que o próprio proxy acrescentou. Valor inválido impede o agente de subir. Se o **Testar
  conexão** disser "origem não autorizada", a lista não inclui o endereço de onde a central acessa o servidor. Sem a variável o
  agente aceita qualquer origem com o token certo (e avisa no log).
- **Quem pode informar a origem (`AGENT_TRUSTED_PROXIES`, opcional):** por padrão qualquer par privado, loopback ou *link-local* conta como
  proxy e seu `X-Forwarded-For` vale; isso permite que outra máquina da mesma rede privada, ou um contêiner de ambiente na rede do
  Docker, finja ser a central (o token continua exigido). Se essa rede não é de confiança, defina `AGENT_TRUSTED_PROXIES` com o
  endereço (ou CIDR) do proxy reverso do host (por exemplo a rede do Traefik): só esses pares podem informar a origem.
- No Traefik do host, reforce com um middleware `ipAllowList` para o IP da central; o token já é exigido, mas isso reduz a
  exposição. O agente bloqueia a origem por 1 minuto após 10 tokens errados.
- O Traefik precisa repassar **WebSocket** (terminal, editor) e respostas longas sem *buffering* (gate T004 da spec; confirme num
  Coolify de teste antes de colocar ambientes reais no host).
- Gire o token em **Credenciais** sempre que precisar; o valor antigo deixa de valer na hora.

**Operação:**

- Host fora do ar por ~1–2 min vira *indisponível*: ele deixa de receber ambientes, o painel e os outros hosts seguem, os ambientes
  dele aparecem como indisponíveis e, ao voltar, tudo se reconcilia sozinho. Um alerta é gerado.
- **Esvaziar** um host (não recebe novos; nada é movido sozinho) e **mover** um ambiente desligado para outro host: a cópia é
  conferida por arquivos, bytes e sha256, e a origem só é apagada quando você confirma.
- **Declarar perdido** (nome do host + motivo) quando o servidor não volta: os ambientes passam a *perdido* e **Recriar ambiente
  vazio** os refaz do repositório Git em outro host. O que não estava no Git se perde; por isso o backup de cada host fica no
  próprio host e deve ser copiado por você.
- A versão do agente precisa ser compatível; se não for, o host para de receber ambientes e um alerta é gerado.

**Servidor por tenant, cota e Operação da central (spec 006, multi-tenant):**

- **O servidor é do tenant, não do ambiente.** Ao criar um tenant na central, escolha o **servidor de ambientes** (o formulário só
  pergunta com mais de um servidor ativo e já sugere o de mais folga). Todos os ambientes do tenant ficam nesse servidor; quem usa
  o produto nunca vê nem escolhe servidor. Tenants que já existiam ficam no servidor onde a maioria dos ambientes está (ou no local).
  As regras *permitir/exclusivo* e o mover por ambiente existem só no standalone (no multi-tenant respondem `409 host.per_tenant_only`).
- **Mover o tenant** (página do tenant → *Servidor de ambientes* → **Mover tenant**): a tela mostra o resumo (ambientes, ligados,
  dados e backups, espaço no destino, posição na fila). Uma movimentação por vez em toda a central; os demais ficam na fila.
  Os ambientes ligados são desligados antes da cópia e **continuam desligados** no novo servidor; dados **e backups** são copiados e
  conferidos (arquivos e bytes); a troca é atômica; a cópia antiga só é apagada quando você clicar em **Apagar a cópia antiga**.
  Falha, cancelamento ou reinício da central deixam tudo onde estava. Enquanto houver movimentação (fila ou em andamento), ligar,
  criar, suspender e remover o tenant respondem "em manutenção". O agente de **todos** os servidores envolvidos precisa ser a versão
  nova (`copy-kind`), senão a prévia recusa com "agente desatualizado".
- **Cota do tenant** (página do tenant → *Cota*): memória (MB), CPU (núcleos), disco (MB), ambientes ligados e apps criados, tudo
  somado no tenant e opcional (vazio = sem limite). Memória e CPU contam o **reservado** pelos ambientes ligados; o disco é **medido**
  (a cada 30 s; recusa quando o total medido já atingiu o limite). Reduzir abaixo do uso não desliga nada: só impede novas ligações.
  Alertas ao subir para 80% e 100%; se a soma das cotas de memória dos tenants de um servidor passar da capacidade dele há um aviso
  (sem bloquear).
- **Operação da central** (menu lateral → *Operação*): um card por servidor (memória, CPU, disco, reservado, ligados, histórico de 24 h),
  o consumo de cada tenant, e os ambientes de cada um com **Desligar** (motivo obrigatório, auditado, o admin do tenant é avisado).
  Atualiza a cada 30 s. CPU do servidor aparece como "—" com agente antigo. O alerta de proteção (`server_capacity`) só vai para
  a central, nunca para os tenants.
- **Se o servidor do tenant for dado como perdido**, não há o que copiar: na página do tenant use **Reatribuir servidor** (digite o
  endereço do tenant) e recrie os ambientes vazios a partir do Git.

## Rede por ambiente

Ao ligar um ambiente, o Averitor cria uma rede própria (`averitor-net-{appId}`) e a remove ao desligar; assim nenhum
ambiente alcança outro. Cada rede usa um bloco de endereços do Docker. Com o padrão do Docker, há poucos blocos
disponíveis; amplie o intervalo em `/etc/docker/daemon.json`:

```json
{ "default-address-pools": [{ "base": "10.200.0.0/16", "size": 24 }] }
```

O limite de ambientes ligados ao mesmo tempo (padrão 20, configurável em Configurações) deve caber nesse intervalo.

## Limite de disco por ambiente

O limite da Receita é aplicado por **medição**: o Averitor mede o diretório do ambiente a cada 5 minutos (e ao
parar), gera um alerta e recusa novo início acima do limite, sem derrubar quem está usando. Se quiser um limite duro,
aplique uma quota de projeto do sistema de arquivos (XFS/ext4 `prjquota`) em `/data/workspaces`; isso fica **fora**
do Averitor.

## Memória e disco de um app

A Receita (ou os padrões em **Configurações**) define a memória e o disco dos ambientes, mas um app com necessidade maior pode ter o
**seu próprio limite**, sem mudar a Receita dos outros: em **Apps → Editar** (só o admin, e só no modo standalone, porque no multi-tenant
isso tiraria capacidade dos outros tenants), preencha **Memória deste app** e **Disco deste app** em MB. Em branco ou 0, o app volta a seguir
a Receita. O valor vale na **próxima vez que o ambiente liga** (um ambiente ligado segue com os limites com que subiu: desligue e ligue de novo),
é auditado (`app.resources`) e aparece na tela **Operação**. Limites aceitos: memória de 256 a 262144 MB e disco de 100 a 4194304 MB; a memória
não pode passar da memória física do servidor.

## Imagem do workspace publicada (sem build no servidor)

O fluxo `.github/workflows/workspace-image.yml` constrói as imagens (amd64 e arm64) e as publica em
`ghcr.io/DONO/averitor-workspace`, `averitor-workspace-opencode` e na base comum `averitor-workspace-base` a cada mudança em `workspace-image/` (ou manualmente, em *Actions*). Depois do
primeiro envio, deixe os pacotes **públicos** (GitHub → Packages → averitor-workspace → Package settings → Change visibility),
senão o servidor precisa de login no registro para baixar. Defina `WORKSPACE_IMAGE` com esse nome e reinicie o
Averitor: todo app cujo Receita não define imagem própria passa a usá-la na próxima vez que o ambiente ligar. Receitas que
tinham só o valor padrão antigo foram migradas para "sem imagem própria".

## Atualizar a imagem do workspace

1. Construa a nova imagem com outra etiqueta (a base `averitor-workspace-base:dev` precisa existir): `docker build -t averitor-workspace:2 workspace-image/`.
2. Crie uma nova versão da Receita apontando para a imagem nova (campo **Imagem do ambiente**).
3. Aplique a versão aos apps (troca de Receita). O ambiente usa a imagem nova na próxima vez que for ligado; o
   diretório do app (arquivos, conversa, extensões) não muda.

## Verificação automática das imagens

Com imagens publicadas com a etiqueta `latest`, o Docker não baixa uma versão nova sozinho. O Averitor verifica isso a cada 6 horas e
pelo botão **Verificar agora** em *Configurações > Imagens dos ambientes*: ele baixa de novo só as imagens que já existem no servidor
e, se o conteúdo mudou, mostra um aviso ao admin. Ambientes já ligados continuam com a versão antiga até serem desligados e ligados
de novo. Receitas com imagem própria fixada por etiqueta ou digest não mudam.

## Atrás de um proxy reverso

Só é preciso repassar TCP/HTTP, incluindo WebSocket (`Upgrade`) em `/w/` e `/t/`. Nada de recursos específicos do
proxy. Com HTTPS no proxy, defina `PUBLIC_URL` com `https://`: os cookies passam a ser `Secure`.

## Segurança

- Executa sem privilégios (uid 10001) e sem acesso ao socket do Docker.
- Credenciais (tokens de conexão, chave de IA) ficam criptografadas (AES-256-GCM) e nunca voltam pela API.
- Cada ambiente roda isolado: rede própria, sem socket do Docker, sem `--privileged` e com poucas capacidades. O usuário `averitor` pode virar root dentro do ambiente (`sudo`, sem `no-new-privileges`) para a IA instalar pacotes com `apt`; o que ela instala é descartado quando o ambiente desliga, e só o `apt.txt` do app é reinstalado ao ligar.
- O acesso ao editor exige sessão, pertencimento à área e o bloqueio do editor.
