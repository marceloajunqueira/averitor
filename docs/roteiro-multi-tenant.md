# Roteiro de teste do multi-tenant (ambiente de teste)

Para validar o modo multi-tenant numa instalação de teste **antes** de tocar nas outras. Marque cada item; se algo falhar, pare e
anote o que viu (tela, mensagem, log). Os detalhes de instalação estão em `deploy/README.md` ("Instalar em multi-tenant" e "Converter
uma instalação standalone em multi-tenant").

O que já foi testado de forma automática (servidor real, Docker imitado): isolamento entre subdomínios, convite, sessão de suporte,
suspensão, conversão de uma instalação antiga, tarefas por tenant. **Não foi testado** contra Docker, Coolify, provedor de login,
DNS e certificados de verdade: é isso que este roteiro valida.

## Antes de começar

- [ ] Cópia do `/data` da instalação de teste (`cp -a`), guardada fora do servidor.
- [ ] DNS: `central.<domínio>` e `*.<domínio>` apontam para o servidor; o proxy tem certificado que cobre o curinga.
- [ ] No provedor de login (Gitea/OIDC), crie dois endereços de retorno: `https://central.<domínio>/central/auth/callback` e, para o
      primeiro tenant, `https://<slug>.<domínio>/auth/callback`.
- [ ] Anote as variáveis: `PUBLIC_URL=https://central.<domínio>`, `TENANT_DOMAIN=<domínio>`, `BOOTSTRAP_ADMIN_EMAIL`, `SECRET_KEY`
      (a mesma da instalação, no caso de conversão) e `BOOTSTRAP_TOKEN`.

## A. Caminho 1: converter a instalação de teste (é o que as outras vão fazer)

1. [ ] **Ensaio:** pare o Averitor e rode, no contêiner, `averitor convert-to-multi-tenant --dry-run --central-url https://central.<domínio>
      --slug <slug> --by <seu-email> --login-provider /caminho/login.json` (o arquivo tem `issuer`, `clientId` e `clientSecret` do login
      da central). Leia os avisos do relatório.
2. [ ] Rode **sem** `--dry-run`. Esperado: relatório com `newHost`, `oldHost`, `centralHost` e o caminho da cópia (`tenant.db.pre-convert-…`).
3. [ ] Troque `PUBLIC_URL` para a central e defina `TENANT_DOMAIN`; ajuste o proxy para mandar a central e o curinga ao Averitor; suba.
4. [ ] `https://central.<domínio>/healthz` responde `ok`; `https://<slug>.<domínio>` mostra a tela de entrada do tenant.
5. [ ] Entre no tenant com a **mesma conta de antes** (as sessões foram encerradas de propósito). Confira: apps, áreas, pessoas,
      receitas, chaves de IA e conexões iguais às de antes.
6. [ ] Abra o editor de um app existente, escreva um arquivo, faça um push e veja a publicação acontecer.
7. [ ] O endereço antigo (`GET`) redireciona para o novo. Recrie os webhooks: `averitor tenant resync-webhooks --slug <slug>`.
8. [ ] Entre na central (`https://central.<domínio>`): o login da central funciona com a conta de quem converteu.

## B. Caminho 2: instalação nova e vazia (para ver a central e criar tenants)

1. [ ] Suba o compose com `AVERITOR_MODE=multi-tenant`, `PUBLIC_URL`, `TENANT_DOMAIN`, `BOOTSTRAP_ADMIN_EMAIL`, `BOOTSTRAP_TOKEN`, `SECRET_KEY`.
2. [ ] Abra a central, entre com o `BOOTSTRAP_TOKEN` e cadastre o **login da central** (testar conexão). Saia e entre pelo login.
3. [ ] Depois do login ativo, o token **não** abre mais a central.
4. [ ] **Tenants → Novo:** crie `alfa` e `beta` (cada um com um e-mail de admin). Copie os links de convite.
5. [ ] Abra o convite de `alfa` no navegador: entra na tela restrita para cadastrar o login do tenant. Cadastre o login (OIDC) e
      saia; entre pelo login normal. O mesmo convite não abre de novo.
6. [ ] O convite de `alfa` aberto no subdomínio de `beta` é recusado.

## C. Isolamento e segurança (nos dois caminhos)

1. [ ] Entre em `alfa` e em `beta` (navegadores ou janelas diferentes). Cada um vê só as próprias áreas, apps e pessoas.
2. [ ] Copie o cookie `averitor_session` de `alfa` para `beta` (DevTools): `beta` te trata como não logado.
3. [ ] Um endereço que não é de ninguém (`https://qualquer.<domínio>`) mostra a página neutra "Endereço não encontrado", igual para
      qualquer nome.
4. [ ] **Suspender `alfa`** na central (com motivo): o portal de `alfa` mostra "Ambiente suspenso", os editores de `alfa` desligam, os
      apps publicados de `alfa` ficam indisponíveis; `beta` segue normal. **Reativar**: tudo volta.
5. [ ] **Suporte:** na central, em `beta`, **Entrar como suporte** (com motivo). O link abre o portal de `beta` como "Suporte da
      plataforma"; o link não abre uma segunda vez. Faça uma ação (criar uma área). Em `beta`, **Governança → Auditoria** mostra a
      ação como "Suporte da plataforma" (sem o seu e-mail); a auditoria da central mostra o motivo. O suporte não aparece em
      **Pessoas**. A sessão cai em 30 min sem uso.
6. [ ] `GET https://central.<domínio>/api/v1/central/jobs?failing=1` (logado na central): lista vazia, ou só falhas que você entende.

## D. Ambientes, publicação e acesso (só dá para ver com Docker e Coolify de verdade)

1. [ ] Ligue um editor em `alfa` e outro em `beta` ao mesmo tempo; um não enxerga a pasta do outro.
2. [ ] Publique um app em cada tenant; os webhooks de push de cada um acionam só o tenant certo.
3. [ ] **Com o gateway:** o snapshot lista os apps dos dois tenants; abrir um app protegido leva ao login do **tenant dono do app**
      (não da central) e, depois, ao app. Suspender o tenant torna o app "indisponível" também para app público.
4. [ ] **Proxy de IA** (se `AI_PROXY=1`): uma conversa em cada tenant; o consumo (**Governança → Consumo de IA**) de cada um mostra só
      as chamadas dele.
5. [ ] Reinicie o Averitor com os dois editores ligados: ao subir, cada tenant reconcilia os seus ambientes e nada é desligado.

## E. Se algo der errado

- **Voltar atrás** de uma conversão: pare o Averitor, restaure a cópia do `/data` e suba a imagem anterior (a conversão inversa não existe).
- **Um tenant ficou `migration_failed`:** ele sai do ar sozinho e os outros seguem; veja o log (`a migração do banco do tenant falhou`)
  e a central (estado do tenant).
- Antes de abrir problema, junte: o log do contêiner no horário, o tenant (slug), o host acessado e o passo deste roteiro.

## Resultado

Preencha ao terminar: data, versão (tag/commit), instalação testada, itens que falharam e o que foi decidido.
