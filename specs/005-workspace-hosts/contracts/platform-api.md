# Contrato: rotas de hosts (operação global / central)

Todas protegidas por `g.Platform` (super admin no multi-tenant; admin da instalação no standalone), auditadas
(`host.*`) sem credenciais. Prefixo `/api/v1/platform`. Nenhuma é acessível a admins de tenant (FR-010).

| Rota | Função |
|------|--------|
| `GET /hosts` | lista: estado, motivo e desde quando, versões, memória/disco (total, reservado, usado, limite), imagem, ambientes (tenant, app, ligado) com os filtros/ordenações de `/platform/environments` |
| `POST /hosts` | cadastra `{name, address (URL HTTPS do agente), memLimitPct?, diskLimitPct?}`; devolve **uma vez** o token e o comando de instalação (com `AI_UPSTREAM` da central); host nasce `desativado` |
| `GET /hosts/{id}` / `PATCH /hosts/{id}` | detalhe / edita nome, endereço, limites (`local` aceita só limites e ativação) |
| `POST /hosts/{id}/test` | teste de conexão (FR-002): Docker, arquitetura, memória, disco, imagem, permissões; só com sucesso permite ativar |
| `PUT /hosts/{id}/state` | `{state: available\|disabled\|draining}`; o servidor local (`id=local`) aceita só `available` e `disabled` |
| `POST /hosts/{id}/lost` | `{reason, confirm: <nome do host>}` |
| `DELETE /hosts/{id}` | só sem ambientes e não-local |
| `POST /hosts/{id}/credentials` | gera novo token; devolve o novo comando uma vez |
| `POST /hosts/{id}/image/update` | atualiza a imagem do ambiente no host |
| `GET /tenants/{tenantId}/hosts` / `PUT /tenants/{tenantId}/hosts` | regras `allow`/`exclusive` do tenant (FR-009), com a lista de ambientes fora da regra |
| `POST /environments/{tenantId}/{appId}/move` | `{toHost}`; cria o movimento (FR-020/021) |
| `POST /environments/{tenantId}/{appId}/move/confirm-cleanup` | apaga a cópia antiga |
| `POST /environments/{tenantId}/{appId}/move/cancel` | cancela movimento em curso |

Erros novos (códigos): `host.unavailable`, `host.lost`, `host.no_capacity`, `host.not_ready`, `host.incompatible`,
`host.has_environments`, `host.move_refused`, `host.credentials_invalid`. Mensagens para pessoas comuns (start sem
capacidade) usam o texto atual de "limite de ambientes", sem nome de host (FR-010).

Rota para o **admin do tenant** (não é de plataforma; sem nomes de host, FR-010): `POST /api/v1/apps/{id}/recreate` recria vazio, a partir do repositório da empresa, o ambiente de um app em host **perdido**, em outro host escolhido pela colocação; devolve o aviso do que se perde; erro `host.not_lost` se o ambiente não está perdido.

`GET /platform/alerts` e `POST /platform/alerts/{id}/read` listam e marcam os alertas da central (`host_unavailable`, `host_capacity`, `host_no_capacity`, `host_image`, `host_incompatible`).

`GET /platform/environments` ganha `hostId`/`hostName` (só nesta rota) e `GET /platform/server` passa a descrever o
servidor local como um host da lista.
