# Contrato: delta da API do agente (spec 006)

Complementa [../../005-workspace-hosts/contracts/agent-api.md](../../005-workspace-hosts/contracts/agent-api.md). A versão da API continua **1**: todas as
mudanças são aditivas e um agente antigo continua compatível (a central trata a ausência dos campos).

## Origem autorizada

Variável do agente: `AGENT_ALLOW_CIDR` — lista separada por vírgula de IPs e CIDRs (`203.0.113.10,10.0.0.0/24`). **Vazia = desligado** (comportamento atual).

**Origem de um pedido**
1. Endereço do socket (`RemoteAddr`). Se for público, é a origem.
2. Se for loopback, privado (RFC 1918/ULA) ou *link-local* — o proxy reverso do host na rede do Docker —, a origem é o **último** item de `X-Forwarded-For`
   (o que o proxy acrescentou; os anteriores vêm do cliente e podem ser forjados). Sem o cabeçalho, vale o socket.

**Ordem de verificação** (antes de qualquer outra): origem → (se autorizada) token.

| Situação | Resposta |
|----------|----------|
| Origem fora da lista | `403 { "code": "origin_forbidden", "message": "origem não autorizada" }`; **não** conta como falha de token; nenhum corpo ou cabeçalho depende de o token estar certo |
| Origem autorizada, token errado | `401` como hoje (e conta para o limite de 10 falhas por origem) |
| Lista vazia | só o token, como hoje |

`GET /v1/status` de um agente com a lista ligada só responde a origens autorizadas. O cliente da central traduz `origin_forbidden` para `ErrOriginForbidden`; "Testar
conexão" mostra "origem não autorizada" (distinto de "token inválido") e orienta a conferir `AGENT_ALLOW_CIDR`. O agente registra (sem token) a origem recusada, no máximo uma vez por minuto por origem.

## `kind` nas rotas de cópia

`GET /v1/apps/{id}/export`, `PUT /v1/apps/{id}/import`, `POST /v1/apps/{id}/import/commit` e `DELETE /v1/apps/{id}/import` aceitam `?kind=data|backups`:

| `kind` | Pasta exportada/importada | Pasta de preparo |
|--------|---------------------------|------------------|
| `data` (padrão, ausente) | `workspaces/{id}` | `workspaces/.import-{id}` |
| `backups` | `backups/{id}` | `backups/.import-{id}` |

O manifesto (arquivos, bytes, sha256) e a conferência são por `kind`. `kind` desconhecido → `400`. Um agente antigo ignora o parâmetro e exportaria sempre `data`: a central
**exige** `features` com `copy-kind` (abaixo) para mover um tenant e recusa o destino ou a origem sem ele (`409 tenant.move_refused` com `reason=agent_outdated`).

## Status (campos novos)

`GET /v1/status` ganha, aditivos:

```jsonc
{ "…": "campos atuais", "cpus": 4, "cpuPercent": 12.5, "features": ["copy-kind", "allow-origins"] }
```
- `cpus` e `cpuPercent`: núcleos e uso da máquina (diferença de leituras de `/proc/stat` guardada no processo do agente; o primeiro valor após subir é 0).
- `features`: capacidades opcionais; a central usa `copy-kind` para mover tenants e mostra `allow-origins` na tela do servidor.

## Compatibilidade

- Agente antigo → central nova: sem `cpus` a Operação mostra "—"; sem `features` a movimentação de tenant é recusada para esse servidor com a explicação.
- Agente novo → central antiga: campos ignorados; `AGENT_ALLOW_CIDR` funciona sozinho.
