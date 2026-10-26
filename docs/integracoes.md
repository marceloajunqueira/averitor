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
| Gateway (opcional) | Acesso aos apps publicados | Token e chave compartilhados | `GATEWAY_TOKEN`, `GATEWAY_KEY`, `GATEWAY_TRAEFIK`, `APPS_DOMAIN`, `CERT_RESOLVER`, `INSTANCE`, `GATEWAY_*` |

Segredos das integrações ficam criptografados em repouso com `SECRET_KEY`.

## Limites conhecidos

- Ligar e criar apps passam por fila (`START_CONCURRENCY`, `PROVISION_CONCURRENCY`, `STOP_CONCURRENCY`).
- OpenCode: cerca de 370 MB ocioso e 580 MB após uma sessão; o padrão de 2048 MB da Receita comporta o agente e o editor com o
  Copilot. Receitas antigas que gravaram 1024 MB explicitamente continuam com esse limite: com o editor e o Copilot
  abertos ele estoura, o kernel mata o maior processo (SIGKILL, código 137) e aparece "Remote Extension host
  terminated unexpectedly". Aumente a memória da Receita ou o padrão em **Configurações**.
- O Averitor deve ficar abaixo de 512 MB; Docker só pelo proxy.

## Falhas comuns

| Sintoma | Causa provável | O que fazer |
|---|---|---|
| `provider.credentials_invalid` | Token expirado ou sem permissão | Atualize a credencial em **Integrações** e use **Testar conexão** |
| `provider.unreachable` | Rede ou 5xx do provedor | Verifique o endereço (no Coolify, o interno `http://coolify:8080`) e tente de novo |
| "sem credencial do Gitea para enviar alterações" / `could not read Username` | O token da pessoa ainda não foi gravado no ambiente | Sair e entrar de novo no Averitor e reabrir o editor |
| "o ambiente encerrou logo ao iniciar (código 137)" | Contêiner morto por SIGKILL, em geral por memória | Aumente a memória da Receita (ou o padrão em **Configurações**); a próxima abertura religa sozinha |
| Credenciais não abrem após migrar | `SECRET_KEY` diferente da original | Restaure a chave original |
| Ambientes não montam a pasta dos apps | `DATA_HOST_PATH` incorreto | Deixe em branco (autodetecção) ou aponte o caminho do host |
