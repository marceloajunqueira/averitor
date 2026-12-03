# Integrações

Manual das integrações do Averitor. Instalação e a tabela completa de variáveis estão em
[deploy/README.md](../deploy/README.md); como criar um provedor novo, em [providers.md](providers.md).
Nunca grave valores de segredo no código nem neste arquivo: só os nomes das variáveis.

| Integração | Para que serve | Autenticação | Variáveis / onde configurar |
|---|---|---|---|
| Gitea | Origem do repositório e login (OIDC) | App OAuth2 (callback `https://SEU_AVERITOR/auth/callback`); no ambiente, token da pessoa em `~/.averitor/git-token` | **Integrações** (UI); `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` para o login inicial |
| GitHub | Origem do repositório alternativa | GitHub App (preferido) ou token pessoal | **Integrações** (UI) |
| Coolify | Publicação dos apps | Token da API; webhook com cabeçalho `Authorization` | **Integrações** (UI); sufixo de domínio dos apps informado no destino |
| Provedores de login (OIDC) | Login único | OpenID Connect (Google, Entra ID, Keycloak, Okta, Gitea…) | **Provedores de login**; `BOOTSTRAP_TOKEN` para o primeiro acesso |
| Modelo de IA | Agente nos ambientes | API compatível com OpenAI (endereço, modelo, chave) | **Chaves de IA** (UI) |
| Docker | Ambientes de edição | `docker-socket-proxy` (sem o socket direto) | `DOCKER_HOST`, `DATA_HOST_PATH`, `WORKSPACE_IMAGE`, `WORKSPACE_IMAGE_OPENCODE`, `WORKSPACE_UID` |
| Cloudflare Access (opcional) | Acesso aos apps publicados, no lugar do gateway | Token de API (*Access: Apps and Policies → Edit*) e ID da conta; opcionalmente a lista de domínios de e-mail da opção "Aberto para o domínio" | **Integrações → Acesso aos apps** (UI) |
| Google Drive (opcional) | Backup externo: cópia dos backups dos apps fora do servidor | Chave JSON de uma conta de serviço (recomendado, com a pasta num Drive compartilhado) ou JSON com `client_id`, `client_secret` e `refresh_token`; escopo `drive`; pasta opcional | **Integrações → Backup externo** (UI); o destino é escolhido em **Configurações → Backups** |
| S3 e compatíveis (opcional) | Backup externo: Backblaze B2, Cloudflare R2, Wasabi, MinIO, AWS S3 | Chave de acesso fixa (ID + chave secreta), sem expirar | **Integrações → Backup externo → S3 compatível** (UI); o destino é escolhido em **Configurações → Backups** |
| Hosts de ambientes (opcional) | Rodar ambientes em outros servidores Docker | Agente `averitor agent` por HTTPS, com token por host (cifrado na central com `SECRET_KEY`); o agente encaminha a IA ao proxy da central com a credencial do ambiente | Central: `AI_PROXY_PUBLIC_URL`, `HOSTS_HEALTH_INTERVAL`, `HOSTS_FAIL_THRESHOLD`, `HOSTS_RECONCILE_INTERVAL`, `HOSTS_WORKERS`, `SERVER_PROTECT_PERCENT`; agente: `AGENT_TOKEN`, `AI_UPSTREAM`, `AGENT_LISTEN`, `AI_FORWARD_ADDR`, `DOCKER_HOST`, `WORKSPACE_IMAGE` |
| Gateway (opcional) | Acesso aos apps publicados | Token e chave compartilhados | `GATEWAY_TOKEN`, `GATEWAY_KEY`, `GATEWAY_TRAEFIK`, `APPS_DOMAIN`, `CERT_RESOLVER`, `INSTANCE`, `GATEWAY_*` |

Segredos das integrações ficam criptografados em repouso com `SECRET_KEY`.

## Google Drive (backup externo)

Escolha **uma** das duas formas de conectar. Os nomes dos menus do Google podem variar um pouco com o tempo.

> **Pasta do seu "Meu Drive" (conta pessoal ou de trabalho): use a opção B (Entrar com o Google).** O Google não deixa uma conta de serviço guardar arquivos no Meu Drive de ninguém,
> mesmo com a pasta compartilhada com ela: criar pastas funciona, mas o envio falha com "Service Accounts do not have storage quota". Conta de serviço só
> serve com pasta de um **Drive compartilhado** (Workspace). O botão **Testar** envia e apaga um arquivo minúsculo justamente para apontar isso na hora.

### Opção A: conta de serviço + Drive compartilhado (recomendada, exige Google Workspace)

Drive compartilhado só existe no Google Workspace. Com Gmail pessoal, use a opção B.

1. No [Google Cloud Console](https://console.cloud.google.com/), crie (ou escolha) um projeto.
2. **APIs e serviços → Biblioteca**: procure **Google Drive API** e clique em **Ativar**.
3. **IAM e administrador → Contas de serviço → Criar conta de serviço** (por exemplo, `averitor-backup`). Não precisa dar papéis.
4. Abra a conta criada, aba **Chaves → Adicionar chave → Criar nova chave → JSON**. O arquivo baixado é a credencial: cole o **conteúdo inteiro** em
   *Credenciais do Google*. Guarde o arquivo em local seguro ou apague-o depois (a chave fica cifrada no Averitor). Se a opção de criar chave não aparecer,
   a política da organização `iam.disableServiceAccountKeyCreation` está bloqueando.
5. No Google Drive, crie um **Drive compartilhado** (ou use um existente) e, em **Gerenciar membros**, adicione o e-mail da conta de serviço (o campo
   `client_email` do JSON, algo como `averitor-backup@projeto.iam.gserviceaccount.com`) com o papel **Gerenciador de conteúdo** (ou superior).
6. Informe a **pasta** (veja abaixo): com conta de serviço ela é **obrigatória**, porque a conta não tem espaço próprio e, sem pasta, o envio falha com
   "Service Accounts do not have storage quota". Pode ser a raiz do Drive compartilhado ou uma pasta dentro dele.

### Opção B: entrar com o Google (conta pessoal ou de trabalho; recomendada para "Meu Drive")

Os backups usam o espaço da conta que autorizar. Use, de preferência, uma conta só para isso: o escopo `drive` dá acesso a todo o Drive dela.

1. No [Google Cloud Console](https://console.cloud.google.com/), crie (ou escolha) um projeto e ative a **Google Drive API** (passos 1 e 2 da opção A).
2. **Google Auth Platform** (ou **APIs e serviços → Tela de consentimento OAuth**):
   - **Conta Google Workspace (recomendado):** crie o projeto **logado com a conta do Workspace**, para ele ficar dentro da organização, e escolha o tipo de usuário
     **Interno**. Não precisa publicar, verificar nem ter política de privacidade, e o acesso **não expira em 7 dias**. Só contas da sua organização podem autorizar.
   - **Gmail pessoal:** tipo **Externo**, adicione sua conta como usuário de teste e mude o status para **Em produção** (em **Teste**, o Google revoga o acesso em
     7 dias). Sem verificação, o Google mostra "app não verificado" na hora de autorizar: é seu próprio app, continue em *Avançado*.
3. **Credenciais → Criar credenciais → ID do cliente OAuth**, tipo **Aplicativo da Web**. Em *URIs de redirecionamento autorizados*, cadastre o endereço que o
   Averitor mostra no formulário da integração (`https://SEU_AVERITOR/api/v1/google-drive/callback`). Anote o **ID do cliente** e a **chave secreta**.
4. No Averitor, **Integrações → Backup externo → Google Drive**, deixe **Como conectar = Entrar com o Google**, preencha o ID do cliente, a chave secreta e
   (opcional) a pasta, e clique em **Salvar e entrar com o Google**. Autorize na tela do Google: o Averitor volta sozinho, guarda o acesso e mostra
   "Conectado: seu@email".
5. Clique em **Testar**. Para trocar de conta ou renovar o acesso, use **Entrar de novo com o Google** no cartão da conexão.

**O acesso expira?** Não por tempo. O Averitor guarda um token de renovação e pede um token de acesso novo (vale 1 hora) sozinho, a cada uso. Ele só deixa de
valer se: o app OAuth ficou em modo **Teste** (7 dias), você **revogou** o acesso em *Conta Google → Segurança → Acesso de terceiros*, ficou **6 meses sem uso**
ou você autorizou mais de 100 vezes o mesmo cliente. Nesses casos, o backup falha com "credenciais recusadas" e basta **Entrar de novo com o Google**.

Alternativa sem o botão: escolha **Colar as credenciais em JSON** e informe `{"client_id": "...", "client_secret": "...", "refresh_token": "..."}`,
obtendo o `refresh_token` no [OAuth 2.0 Playground](https://developers.google.com/oauthplayground) com o escopo `https://www.googleapis.com/auth/drive`.

### Como pegar o identificador da pasta

1. No Google Drive, abra a pasta (ou crie uma, por exemplo `Backups`; no Drive compartilhado, pode ser a raiz dele).
2. O endereço fica assim: `https://drive.google.com/drive/folders/1AbC_dEf-GhIjKlMnOpQrStUvWxYz`. O identificador é o trecho **depois de `/folders/`**
   (sem `?` nem o que vem depois): `1AbC_dEf-GhIjKlMnOpQrStUvWxYz`.
3. Os backups ficam **dentro da pasta indicada**, numa subpasta por app (com o nome do app). Com OAuth o campo é **opcional**: vazio, o Averitor cria a
   pasta **Averitor backups** na raiz do seu Drive e as subpastas dentro dela.
4. Com conta de serviço, a pasta precisa estar no Drive compartilhado em que a conta é membro (ou compartilhada diretamente com o e-mail dela, com permissão de edição).

### Depois de preencher

- Clique em **Salvar** e em **Testar**: o teste envia e apaga um arquivo minúsculo na pasta. Em seguida, marque **Backup externo** em **Configurações → Backups**.
- Falhas comuns: "credenciais recusadas" (JSON errado, chave apagada ou `refresh_token` revogado/expirado) e "Confira o campo Pasta do Drive" (identificador errado
  ou pasta não compartilhada com a conta).

### Como os arquivos ficam

- `{pasta indicada}/workspaces/{nome do app}/AAAAMMDDTHHMMSSZ-{auto|manual}.tar.gz` (ambientes) e `{pasta indicada}/apps/{nome do app}/AAAAMMDDTHHMMSSZ-{auto|manual|pre-restore}.avpub` (apps publicados, cifrados); o backup do Averitor fica na raiz (`averitor-instance`). Os backups que estavam em `{pasta}/{nome do app}/` são movidos para `workspaces/` automaticamente (a tela continua listando os dois lugares até terminar). Cada subpasta e cada arquivo guardam propriedades que identificam app e backup:
  não renomeie nem mova esses itens pelo Drive (renomear a pasta do app é seguro, mover o arquivo para outra pasta não). Renomear o app no Averitor não
- Para compatibilidade, o Averitor também reconhece e expurga arquivos antigos no formato de raiz `appID--arquivo` (sem propriedades), caso ainda existam no Drive.
  cria outra pasta.
- O envio é um fluxo único (sem reenvio parcial): se cair no meio, o backup do servidor permanece e o próximo backup tenta de novo.
- Não há variável de ambiente: tudo fica na integração (credenciais cifradas com `SECRET_KEY`).

> **Backup do próprio Averitor:** usa o mesmo mecanismo das integrações de backup abaixo (pasta/prefixo `averitor-instance`). No standalone reaproveita a integração escolhida em Configurações → Backups; no multi-tenant a central cadastra as dela no menu **Backup** (guardadas em `platform.db`, cifradas com a chave da plataforma). Para o Google (login), o URI de redirecionamento da central é `<endereço da central>/api/v1/central/backup/google-callback`. Os arquivos enviados já vão cifrados.

> **Averitor Padrão (multi-tenant):** a integração escolhida em Backup → Averitor Padrão da central recebe também os backups dos apps de todos os tenants que usam o Padrão. Cada tenant fica numa subpasta (Drive, com o nome do tenant) ou prefixo (S3, `<prefixo>/<id do tenant>/<app>/`). O tenant não vê nem altera essa integração. Falha ao montar o destino padrão faz o backup falhar com alerta, sem gravar na metade.

## S3 e compatíveis (backup externo)

Guarda os backups em `{pasta}/workspaces/{idDoApp}/` (ambientes) e `{pasta}/apps/{idDoApp}/` (apps publicados), com o backup do Averitor em `{pasta}/averitor-instance/` (no multi-tenant, tudo dentro da pasta do slug do tenant), de um bucket. Usa chaves fixas (sem login, sem expirar) e funciona com qualquer
serviço que fale a API do S3. O Averitor assina as requisições (SigV4) e envia o arquivo em fluxo, sem biblioteca externa. Arquivos de até 2 GiB vão num envio simples; acima disso, em **partes de 128 MiB** (multipart, também em fluxo; uma parte que falha cancela o envio no bucket e o backup do servidor permanece). O bucket precisa ser **privado**.

Campos: **endereço** (em branco = AWS), **região**, **bucket**, **pasta** (opcional), **ID da chave** e **chave secreta**. O botão **Testar** envia e apaga um
arquivo minúsculo (confere endereço, bucket, chaves e permissão de gravar). Erros de chave aparecem como "credenciais recusadas" e de bucket como "Confira o campo Bucket".

- **Backblaze B2** (10 GB grátis): crie um bucket privado; em *Application Keys*, crie uma chave **restrita a esse bucket** com leitura e escrita (o `keyID` e a
  `applicationKey` aparecem uma só vez). O endereço está nos detalhes do bucket (`s3.REGIÃO.backblazeb2.com`, use com `https://`); a região é tirada dele.
- **Cloudflare R2** (10 GB grátis): crie o bucket; em *R2 → Manage API tokens*, crie um token com **Object Read & Write** para o bucket. Endereço
  `https://ID_DA_CONTA.r2.cloudflarestorage.com`, região `auto`.
- **Wasabi / MinIO**: endereço do serviço e a chave de um usuário com acesso ao bucket.
- **AWS S3**: deixe o endereço em branco, informe a região do bucket e use um usuário IAM com `s3:PutObject`, `s3:GetObject`, `s3:DeleteObject` e `s3:ListBucket`
  só nesse bucket.

Retenção, listagem, restauração e exclusão funcionam como no Google Drive. Excluir um app não apaga os backups dele no bucket.

## Coolify: backup dos dados e das variáveis dos apps (spec 007)

- **Para que serve:** o Averitor guarda, cifrados, os **volumes persistentes** e as **variáveis** dos apps que ele publica no Coolify (o backup do próprio Coolify salva a imagem, não os volumes, e não envia ao Google Drive).
- **Autenticação:** a mesma da integração de publicação (URL e token da API do Coolify, já configurados); nada novo a preencher. Os backups usam o mesmo destino (Averitor Padrão e/ou integração de backup Drive/S3); veja as seções acima.
- **Como acha os dados:** o Averitor procura, no Docker **do próprio servidor**, os contêineres do app pelo rótulo `coolify.managed=true` e pelo UUID do app no nome (ou no projeto do compose) e lê as montagens deles. Um contêiner auxiliar efêmero (sem rede) copia os dados; o app não é parado. **Não é preciso liberar pasta nenhuma** quando o Coolify está no mesmo servidor.
- **Coolify em outro servidor:** os dados não são acessíveis (por enquanto). O app aparece como **Só variáveis** (motivo: o app não está neste servidor) e as variáveis continuam guardadas.
- **Variáveis:** o Averitor lê e grava as variáveis pela API do Coolify (valores de segredo incluídos, só dentro do arquivo cifrado). Restaurar espelha a lista: as que não estavam no backup são removidas.
- **Variável de ambiente:** nenhuma obrigatória. `PUBLISHED_BACKUP_CONCURRENCY` (opcional, 1 a 4) só limita quantos apps de tenants diferentes são copiados ao mesmo tempo.
- **Limites conhecidos:** o backup é consistente a falhas (como cortar a energia), não a transações abertas, porque o app não é parado; o limite de volumes vale para ações feitas **pelo Averitor** (o deploy que o próprio Coolify faz ao receber o push do Gitea não é bloqueado); sockets e montagens somente leitura não entram; os rótulos do Coolify foram confirmados só contra simulação (veja o `MEMORY.md`, pendências).
- **Falhas comuns:** *"o app não está neste servidor"* (Coolify em outro servidor, ou nome/rótulo diferente: confira o UUID no Coolify); *"sem acesso aos dados"* (o Docker do servidor não lista os contêineres: confira o `docker-socket-proxy`, que precisa de `CONTAINERS` e `POST`); *"sem espaço"* (o backup precisa de cerca de 2,2× o tamanho dos dados em `/data/backups`); *"acima do limite"* (reduza os dados ou peça aumento do limite).

## Agente: variáveis e capacidades (spec 006)

- `AGENT_ALLOW_CIDR` (opcional, só no agente): origens autorizadas (IPs ou CIDRs, até 16, separados por vírgula). Fora da lista:
  `403 origin_forbidden` antes do token. O valor pronto aparece ao cadastrar o servidor (campo *Origem da central*).
- `AGENT_TRUSTED_PROXIES` (opcional, só no agente): proxies cujo `X-Forwarded-For` vale para a origem; sem ele, qualquer par privado/loopback.
- `features` do `/v1/status` do agente: `web`, `tty`, `backups`, `files` e `copy-kind` (cópia da pasta de backups, exigida para mover
  um tenant). O status também informa `cpus` e `cpuPercent` (o histórico de 24 h da Operação da central); agente antigo informa 0
  e a tela mostra "—".

## Limites conhecidos

- Ligar e criar apps passam por fila (`START_CONCURRENCY`, `PROVISION_CONCURRENCY`, `STOP_CONCURRENCY`).
- OpenCode: cerca de 370 MB ocioso e 580 MB após uma sessão; o padrão de 2048 MB da Receita comporta o agente e o editor com o
  Copilot. Receitas antigas que gravaram 1024 MB explicitamente continuam com esse limite: com o editor e o Copilot
  abertos ele estoura, o kernel mata o maior processo (SIGKILL, código 137) e aparece "Remote Extension host
  terminated unexpectedly". Aumente a memória da Receita ou o padrão em **Configurações**.
- O Averitor deve ficar abaixo de 512 MB; Docker só pelo proxy.

## Falhas comuns

- **Host "indisponível" logo após cadastrar**: confira o domínio do agente (HTTPS válido, sem porta no endereço; o agente escuta na 8080), o `AGENT_TOKEN` igual ao
  mostrado e o proxy do host repassando WebSocket. **Testar conexão** mostra qual verificação falhou.
- **Host recusa novos ambientes ("versão incompatível")**: atualize a imagem do agente para a versão da central.
- **Ambiente remoto sem IA**: `AI_UPSTREAM` do agente deve ser o `AI_PROXY_PUBLIC_URL` da central (domínio no Coolify, porta 8090).
- **"origem não autorizada" no Testar conexão**: o agente tem `AGENT_ALLOW_CIDR` e a lista não inclui o endereço de onde a central
  o acessa. Corrija o valor (IPs ou CIDRs separados por vírgula, até 16) e reinicie o agente; é diferente de "token inválido".
- **"agente desatualizado" ao mover um tenant**: o agente de algum servidor envolvido ainda não anuncia a capacidade `copy-kind`
  (cópia de backups). Atualize a imagem do agente para a mesma versão da central.
- **Muitos "token inválido"**: o agente bloqueia a origem por 1 minuto após 10 erros; corrija o token em **Credenciais**.

| Sintoma | Causa provável | O que fazer |
|---|---|---|
| `provider.credentials_invalid` | Token expirado ou sem permissão | Atualize a credencial em **Integrações** e use **Testar conexão** |
| `provider.unreachable` | Rede ou 5xx do provedor | Verifique o endereço (no Coolify, o interno `http://coolify:8080`) e tente de novo |
| "sem credencial do Gitea para enviar alterações" / `could not read Username` | O token da pessoa ainda não foi gravado no ambiente | Sair e entrar de novo no Averitor e reabrir o editor |
| "o ambiente encerrou logo ao iniciar (código 137)" | Contêiner morto por SIGKILL, em geral por memória | Aumente a memória da Receita (ou o padrão em **Configurações**); a próxima abertura religa sozinha |
| Credenciais não abrem após migrar | `SECRET_KEY` diferente da original | Restaure a chave original |
| Ambientes não montam a pasta dos apps | `DATA_HOST_PATH` incorreto | Deixe em branco (autodetecção) ou aponte o caminho do host |

### Google Drive: apagar × lixeira

Em Drive compartilhado, só o papel **Gerenciador** apaga em definitivo. Com Colaborador/Editor o Google responde 404 ao `DELETE`, e o Averitor passa a mandar as cópias vencidas para a **lixeira** (log `Drive: a conta não pode apagar em definitivo`). O espaço só volta quando a lixeira é esvaziada (por um Gerenciador, ou automaticamente após 30 dias). Para apagar direto, dê à conta de serviço o papel Gerenciador.
