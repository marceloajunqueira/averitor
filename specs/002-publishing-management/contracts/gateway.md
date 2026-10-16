# Contrato: Gateway de acesso aos apps

Protocolo entre o navegador, o gateway (`averitor gateway`) e o plano de controle do Averitor. O gateway é um processo separado
(mesmo binário), sem banco; só guarda o snapshot em `/data/gateway/snapshot.json`.

## Topologia

```text
navegador ──TLS──> ingresso (túnel ou balanceador, termina TLS)
                       │ HTTP
                       ▼
                   gateway (Host = app) ──HTTP──> Traefik do Coolify ──> contêiner do app
                       │ ▲
        snapshot/heartbeat│ │ ticket (via navegador)
                       ▼ │
                   Averitor (plano de controle)  ──── provedor de login dos apps (Google, Microsoft…)
```

Requisitos de rede (documentados em `deploy/README.md`): os hosts dos apps resolvem para o ingresso, que encaminha ao gateway;
o Traefik do Coolify só aceita conexões do gateway; `/internal/gateway/*` não é roteado no ingresso.

## Configuração do gateway (variáveis de ambiente)

| Variável | Obrigatória | Descrição |
|---|---|---|
| `AVERITOR_GATEWAY_LISTEN` | não | Padrão `:8081` |
| `AVERITOR_GATEWAY_CONTROL_URL` | sim | Endereço interno do Averitor (para `/internal/gateway/*`) |
| `AVERITOR_GATEWAY_CONSOLE_URL` | sim | Endereço público do Averitor (destino do redirecionamento de login) |
| `AVERITOR_GATEWAY_TOKEN` | sim | Bearer das rotas internas (o mesmo no Averitor) |
| `AVERITOR_GATEWAY_KEY` | sim | Segredo (≥ 32 bytes) das assinaturas de ticket e cookie (o mesmo no Averitor) |
| `AVERITOR_GATEWAY_SECURE_COOKIES` | não | Padrão `true`; `false` só para testes sem TLS |
| `AVERITOR_GATEWAY_DATA_DIR` | não | Padrão `/data/gateway` |

O upstream de cada app vem do snapshot (`config.gatewayUpstream` do destino); o gateway não tem valor fixo de destino.

## Snapshot

`GET /internal/gateway/snapshot` (bearer). Corpo:

```json
{
  "version": 42,
  "generatedAt": "2026-10-07T12:00:00Z",
  "sessionHours": 8,
  "revocationMinutes": 5,
  "routes": {
    "orcamento.apps.acme.com": {
      "appId": "…",
      "visibility": "protected",
      "upstream": "http://coolify-proxy:80",
      "emails": ["ana@acme.com", "bruno@acme.com"]
    }
  }
}
```

- `visibility = unmanaged` não aparece em `routes` (o gateway responde 404 ao host; o ingresso do app ainda é outro).
- `emails` = admins + membros da área + concessões do app (minúsculas). Apps `public` não têm `emails`.
- `ETag` = hash do corpo; `?wait=30` espera até 30 s por mudança; `304` quando igual.
- Falha ao buscar: o gateway mantém o último snapshot (memória e arquivo) e tenta de novo com recuo (1 s a 30 s). Sem
  snapshot nenhum (primeira subida com o Averitor fora do ar), o gateway responde `503` a todos os hosts.

## Requisição a um app

1. Resolve o host (cabeçalho `Host`, sem porta). Host desconhecido: `404` sem corpo do app.
2. `public`: encaminha sem cookie e **remove** `X-Averitor-User-*`.
3. `protected`:
   - Sem cookie válido (assinatura, host, `exp`): redireciona (`302`) ao login. Requisições que não são `GET`/`HEAD` ou que
     pedem JSON (`Accept: application/json`, `X-Requested-With`) recebem `401` com `{"loginUrl": "..."}` para não perder o corpo.
   - Com cookie válido, mas e-mail **fora** do snapshot atual: `403` com a página de acesso negado do gateway.
   - E-mail permitido: encaminha, **removendo** os cabeçalhos de identidade recebidos e injetando
     `X-Averitor-User-Email` e `X-Averitor-User-Name`; acrescenta `X-Averitor-Gateway: 1`.
4. WebSocket (`Upgrade`) segue a mesma verificação no momento do upgrade.
5. O gateway passa `X-Forwarded-For`, `X-Forwarded-Proto` e `X-Forwarded-Host` de acordo com o ingresso confiável.

## Rotas reservadas no host do app (tratadas pelo gateway, não chegam ao app)

| Caminho | Descrição |
|---|---|
| `/_averitor/callback?ticket=&rd=` | Valida o ticket; emite o cookie; redireciona a `rd` (somente caminho relativo, sem `//`) |
| `/_averitor/logout` | Limpa o cookie do host e responde `204` |
| `/_averitor/health` | `200 ok` com o `version` do snapshot (usado pelo heartbeat e por testes) |

Apps não podem usar o prefixo `/_averitor/`; a documentação de Receita avisa.

## Ticket (Averitor → gateway, via navegador)

JWS compacto (HS256, `go-jose`), campos: `aud` = host, `sub` = e-mail, `name`, `exp` (agora + 60 s), `jti` (nonce de uso único).
O gateway aceita o `jti` uma só vez em 2 min (cache em memória). Assinatura com subchave HKDF de `AVERITOR_GATEWAY_KEY`
(`"averitor/gateway/ticket"`).

## Cookie (gateway → navegador)

Nome `__Host-averitor_app`; `Path=/`; `HttpOnly`; `Secure`; `SameSite=Lax`; sem `Domain`. Valor: `base64url(payload).base64url(HMAC)`
com `payload = {h: host, e: email, n: name, i: iat, x: exp}` e subchave HKDF `"averitor/gateway/cookie"`.
`exp = iat + sessionHours`. A autorização é reavaliada no snapshot a cada requisição; o cookie só prova identidade.

## Heartbeat

A cada 30 s o gateway envia `POST /internal/gateway/heartbeat` com a versão do snapshot e os hosts atendidos nos últimos 10 min.
O Averitor usa isso para `receivingTraffic` (FR-031) e para ver se o gateway está de pé. A falta de heartbeat por 3 min gera o
alerta `app_login_unavailable` quando há apps `protected`.

## Propriedades de segurança verificadas em teste (`tests/contract/gateway_test.go`)

- Cabeçalhos `X-Averitor-User-*` e `X-Forwarded-User` enviados pelo cliente são descartados (FR-031).
- Ticket de outro host, expirado, adulterado ou reutilizado é recusado.
- `rd` externo ou com `//` é recusado (sem redirecionamento aberto).
- Cookie de um host não vale em outro host.
- Remoção do e-mail do snapshot nega o acesso na próxima requisição, mesmo com cookie válido (FR-016/FR-028).
- Com o Averitor parado e snapshot em cache, quem já tem cookie continua acessando (FR-032); novo login não é possível.
- Reinício do gateway com o Averitor fora do ar restaura o snapshot do arquivo.
