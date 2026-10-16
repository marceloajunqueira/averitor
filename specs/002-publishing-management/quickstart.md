# Quickstart: validar a gestão da publicação

Roteiro para provar, de ponta a ponta, que a feature funciona. Detalhes dos contratos em [contracts/](contracts/) e das tabelas em
[data-model.md](data-model.md). Estes passos não substituem os testes automatizados (`tests/contract`, `tests/integration`, `tests/e2e`).

## Pré-requisitos

- Averitor da 001 funcionando, com uma conexão de repositório (GitHub ou Gitea) e um destino de publicação (Coolify).
- Um provedor de login dos apps: no Google Cloud ou no Entra ID, crie um cliente OIDC e registre o endereço de retorno
  `{AVERITOR_PUBLIC_URL}/apps-auth/callback`. No Averitor, cadastre-o como conexão de identidade (`oidc`) com os domínios de e-mail
  autorizados e escolha-o em **Configurações → Login dos apps**.
- Topologia de rede (ver `deploy/README.md`):
  1. O serviço `gateway` do `deploy/compose.coolify.yaml` está de pé, com `AVERITOR_GATEWAY_TOKEN` e `AVERITOR_GATEWAY_KEY` iguais nos
     dois serviços e `AVERITOR_GATEWAY_CONTROL_URL` apontando para o Averitor.
  2. O túnel (ou balanceador) encaminha `*.{sufixo-dos-apps}` ao gateway, não ao Traefik do Coolify.
  3. O Traefik do Coolify só é alcançável a partir do gateway.
  4. Na conexão do Coolify, `gatewayUpstream` aponta para o Traefik (por exemplo, `http://coolify-proxy:80`).
- Duas contas de teste no domínio autorizado: uma admin, outra membro de uma área; e uma terceira fora da área.

## Cenário 1 — Variáveis e segredos sem abrir o Coolify (US1, FR-005 a FR-009)

1. Crie um app com uma Receita cujo `compose.yaml` referencia `${API_URL}` e `${API_TOKEN:?obrigatória}`.
2. Abra o app → **Publicação → Variáveis**: as duas aparecem como "sem valor"; `API_TOKEN` marcada como segredo.
3. Preencha as duas, clique em **Aplicar**. Esperado: publicação do tipo "aplicar variáveis", app reiniciado, `API_URL` visível e
   `API_TOKEN` mascarada ("definida").
4. Confira na auditoria `env.set` e `env.apply` com os nomes e sem os valores.
5. Adicione `DEBUG_LEVEL` pelo portal e exclua-a; tente excluir `API_URL`: `env.declared_in_use`.

## Cenário 2 — Progresso e log de erro (US2, FR-010 a FR-016)

1. Envie ao repositório um commit com erro de construção.
2. Em até 10 s o portal mostra a publicação "na fila → construindo"; ao falhar, mostra a etapa e abre o log completo com o erro;
   a versão anterior continua no ar; surge o alerta no painel.
3. Corrija e envie de novo: a publicação chega a "no ar".
4. Procure no log o valor de `API_TOKEN`: aparece como `***`.

## Cenário 3 — Auditoria de envios (US3, FR-017 a FR-021)

1. Faça um envio pelo editor e outro direto no repositório com outra conta.
2. Em **Auditoria**, filtre por `repo.push` e pelo app: dois eventos, com ramo, SHA curto, mensagem e autor; o direto marcado
   "fora do ambiente de edição" e, se a conta não corresponde a ninguém do Averitor, "fora do Averitor".
3. Envie a um ramo que não é o publicado: registrado, sem publicação. Reenvie a mesma entrega do webhook: não duplica.
4. Cada evento aponta para a publicação resultante e para o registro da build.

## Cenário 4 — Acesso por login dos apps (US4, FR-025 a FR-032)

1. Sem sessão, abra `https://{app}.{sufixo}`: redireciona ao login do provedor dos apps e, após entrar com a conta membro, volta à
   página pedida.
2. Com a conta fora da área: tela de acesso negado, sem conteúdo do app.
3. Como admin, **Acesso → Conceder** para o e-mail da conta de fora: ela entra; sem criar conta no Averitor.
4. **Retirar**: em até `revocationMinutes` a próxima requisição dela recebe acesso negado, mesmo com cookie válido.
5. Envie `X-Averitor-User-Email: outra@acme.com` na requisição: o app recebe o e-mail verificado, não o enviado.
6. Tente acessar o app pelo endereço do Traefik fora do gateway: deve falhar (regra de rede do pré-requisito).
7. Em **Acesso**, o indicador mostra "Protegido e recebendo tráfego".

## Cenário 5 — App público (US4, FR-029)

1. Em **Acesso**, escolha **Tornar público**: o aviso exige confirmação; sem `confirm`, a API responde
   `access.public_requires_confirm`.
2. Abra sem login: o app responde, e a lista mostra o selo "Público" (sem prazo de expiração). Volte a protegido: o próximo acesso
   exige login. Ambos os passos aparecem na auditoria.

## Cenário 6 — Liberação para a área (US5, FR-033 a FR-035)

1. Com a liberação desligada, a conta membro vê só o estado simples do app; chamar `GET /apps/{id}/publication` responde `forbidden`.
2. Ligue **Gestão da publicação** no app. A conta membro vê a seção, altera uma variável, pede republicação e vê os logs;
   o valor do segredo nunca aparece; a ação consta na auditoria com o nome dela.
3. A conta membro não vê Acesso nem Excluir; `PUT .../access` responde `forbidden`.
4. Desligue a liberação: a seção some no próximo carregamento.

## Cenário 7 — Republicar, reiniciar e voltar versão (US6, FR-036)

1. Publique duas versões. Em **Histórico**, escolha a primeira → **Voltar para esta versão**: o app serve a versão antiga em
   menos de 1 min após a publicação; aparece "Versão fixada".
2. Envie um commit novo: o portal informa que não foi publicado por haver versão fixada. **Voltar a seguir o código mais recente**
   publica o último commit.
3. **Reiniciar** e **Republicar** funcionam e consta o histórico.

## Cenário 8 — Averitor parado (FR-032, desacoplamento)

1. Com um cookie de app válido no navegador, execute `scripts/decoupling-check.sh <contêiner-averitor> <url-do-app>`
   (o script para o Averitor, mantém o gateway e confere os apps).
2. Esperado: o app protegido continua respondendo a quem já tem sessão; o app público continua no ar; um login novo mostra a
   mensagem de indisponibilidade; ao religar o Averitor, tudo normaliza e o heartbeat reaparece.

## Cenário 9 — Apps existentes (casos de borda)

1. Após a migração, um app anterior aparece como "Protegido fora do Averitor" (visibilidade `unmanaged`), sem interrupção.
2. Troque a rota do túnel desse app para o gateway e escolha **Protegido** em Acesso.

## Verificações automáticas esperadas

| Verificação | Onde |
|---|---|
| Métodos novos do `Publisher` contra servidor HTTP falso (cria, repete, falha e retoma) | `tests/contract/coolify_test.go` |
| Propriedades de segurança do gateway (lista em `contracts/gateway.md`) | `tests/contract/gateway_test.go` |
| Revogação em até 5 min, ticket de uso único, redirecionamento seguro | `tests/integration/appaccess_test.go` |
| `repo.push` na auditoria, duplicata e ramo não publicado | `tests/integration/pushes_audit_test.go` |
| Máscara de segredos em log, tela e auditoria (SC-006) | `tests/integration/publication_env_test.go` |
| Apps respondem com o Averitor parado | `tests/integration/decoupling_test.go` ajustado e `scripts/decoupling-check.sh` |
| WCAG 2.1 AA das telas novas e textos só por i18n | `tests/e2e/publication_panel.spec.ts`, `app_access.spec.ts`, `i18n_lint.spec.ts` |
| Memória: Averitor < 512 MB; gateway < 64 MB com 500 hosts | `tests/memory/rss_test.go` e teste novo do gateway |
