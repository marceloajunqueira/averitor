# Contrato: proxy de IA

O proxy é a única passagem do tráfego de IA dos ambientes de edição (FR-031). Ele roda no processo do Averitor, em um
listener próprio, fora do ingresso. As decisões estão em [research.md](../research.md) (R8 e R9).

## Endereço e acesso

| Item | Valor |
|---|---|
| Listener | `AI_PROXY_ADDR` (padrão `:8090`), HTTP, sem TLS (tráfego só dentro das redes do Docker) |
| Endereço visto pelo ambiente | `http://averitor-ai:8090/v1` (apelido do Averitor na rede `averitor-net-{appId}`) |
| Exposição | **não** é publicado nem roteado pelo ingresso; o `compose` usa `expose`, nunca `ports` |
| Autenticação | `Authorization: Bearer avt_<tenant>_<segredo>` (ou `api-key: …` em clientes do Azure) |
| Credencial | criada ao ligar o ambiente, vale enquanto ele roda; revogada ao desligar, ao revogar a chave ou o modelo da plataforma |

Forma da credencial: `avt_` + id curto do tenant (12 hex) + `_` + 32 bytes aleatórios em base64url. O servidor guarda só o
hash SHA-256 em `ai_credentials`. O prefixo permite abrir o banco do tenant certo sem consultar a plataforma.

## Rotas aceitas

| Rota | Comportamento |
|---|---|
| `POST /v1/chat/completions` | encaminha; em `stream:true` injeta `stream_options.include_usage=true` |
| `POST /v1/responses` | encaminha; lê o uso do evento `response.completed` |
| `POST /v1/embeddings` | encaminha |
| `GET /v1/models` | responde com o modelo da chave do app, sem consultar o provedor |
| Caminhos do Azure (`/openai/deployments/…`, `/openai/v1/…`) | mapeados para o mesmo tratamento |
| qualquer outra | `404` no formato de erro da OpenAI |

A lista final de rotas vem do registro de chamadas do agente OpenCode (pendente em [research.md](../research.md)).

## Cabeçalhos

- **Para o provedor**: `Authorization: Bearer <chave real>` (ou `api-key` quando a chave é do Azure, como o cadastro já
  distingue); o endereço vem só do cadastro da chave; cabeçalhos do ambiente (cookies, `X-Forwarded-*`, autorização
  original) são descartados.
- **Para o ambiente**: o corpo e os códigos do provedor são devolvidos sem alteração, exceto os erros do próprio proxy.

## Medição

| Caso | Como mede | `estimated` |
|---|---|---|
| Resposta JSON com `usage` | lê `prompt_tokens`/`completion_tokens` (e `input_tokens`/`output_tokens` na Responses) | 0 |
| Streaming de `chat/completions` | bloco final com `usage` (graças ao `include_usage`) | 0 |
| Streaming da Responses | evento `response.completed` | 0 |
| Provedor sem `usage` | caracteres enviados e recebidos ÷ 4 | 1 |
| Erro do provedor (4xx/5xx) | nada é cobrado; registra `status` | — |

Custo estimado = `tokens_in × input + tokens_out × output (+ cache)` pelos preços da chave, por milhão de tokens, em
micro-unidades. O evento vai para `ai_usage_events` (lote a cada 2 s) e o contador do mês (`aiproxy.Meter`) é atualizado
na mesma chamada.

## Decisão antes de encaminhar

Ordem das verificações (a primeira que falhar responde e **não** chama o provedor):

1. credencial válida, não revogada, não vencida → senão `401 ai.credential_invalid`;
2. tenant `active` → senão `403 tenant.suspended`;
3. chave de IA do app existe e está habilitada → senão `409 ai.key_unavailable`;
4. teto do tenant (`ai_caps`) → `429 ai.cap_exceeded`;
5. cota do plano, **só** para chave da plataforma → `429 ai.quota_exceeded`.

Os erros usam o corpo da OpenAI:

```json
{ "error": { "message": "O limite mensal de uso de IA do plano foi atingido. Avise o administrador.",
             "type": "insufficient_quota", "code": "ai.quota_exceeded" } }
```

A mensagem vem do catálogo de idiomas do tenant. Alertas: 80% e 100% por faixa, ao tenant (`ai_cap`, `ai_platform_quota`) e à
central, uma vez por mês e faixa.

## Atribuição

| Campo | Origem |
|---|---|
| tenant | prefixo da credencial |
| app e ambiente | `ai_credentials` |
| chave e modelo | `apps.ai_key_id` e `ai_keys.model` |
| pessoa | detentor do ambiente no instante (`workspaces.Lock.Current`), vazio se não houver |

## Falhas e limites

- Sem teto próprio de duração para streaming; corte por inatividade de 120 s.
- Concorrência por ambiente: 8 chamadas simultâneas (evita que um ambiente esgote o proxy); acima, `429`.
- Corpo máximo de requisição: 20 MB.
- Proxy fora do ar: o ambiente recebe erro de conexão; a sonda de saúde do Averitor gera o alerta `ai_proxy_down` e a
  mensagem de IA indisponível no ambiente (FR-039).
- Nenhum corpo de requisição ou resposta é gravado em log ou no banco; só os totais.

## Contrato de teste

`tests/contract/aiproxy_test.go`, com um provedor falso em memória, cobre: chave real ausente no arquivo do ambiente e na
configuração do agente; streaming com e sem `usage`; atribuição por app e pessoa; cota a 80% e 100%; teto do tenant;
credencial revogada; tenant suspenso; chave da plataforma sem segredo visível; provedor fora do ar; e o SC-007 (soma dos
eventos igual aos totais do provedor falso).
