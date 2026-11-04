# Quickstart: validação do backup dos apps publicados

Guia de validação, não de implementação. Contratos: [api.md](contracts/api.md), [volume-source.md](contracts/volume-source.md); dados:
[data-model.md](data-model.md). Go de teste: `export PATH=$PATH:/home/averitor/.local/go/bin GOPATH=/home/averitor/.local/gopath` (sem `-race`).

## 1. Automatizado (contra fakes — Coolify, Docker, Drive e S3 simulados)

```sh
go test ./internal/pubbackup/... ./internal/providers/publisher/coolify/... ./internal/offsite/... ./internal/backups/... ./internal/instancebackup/... ./internal/runtime/docker/...
GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=safe.bareRepository GIT_CONFIG_VALUE_0=all go test ./tests/integration/... -run PublishedBackup
(cd web && npx tsc --noEmit && npx vitest run && node scripts/i18n-lint.mjs)
(cd tests/e2e && npx playwright test published-backup.spec.ts --workers=1)
```

Esperado (cada cenário do spec):

| Cenário | Resultado esperado | Spec |
|---|---|---|
| App com 2 volumes + variáveis (uma secreta, uma multilinha, uma vazia) → backup → arquivo no destino | arquivo `.avpub` em `apps/<app>/`; nenhum valor secreto legível no arquivo (`strings`) | US1, FR-006, SC-003 |
| Mesmo cenário em destino `both` (Padrão + S3) | arquivo nos dois, mesma hierarquia | FR-005, FR-025 |
| Contêiner do app ausente do daemon local | `coverage=only_env`, motivo `not_found_here`; variáveis copiadas | US1.3, FR-004 |
| App sem volumes | backup só com variáveis, sem erro | US1.5 |
| Restaurar após apagar o volume e alterar variáveis | arquivos idênticos (sha256), variáveis iguais ao backup, extras removidas, app reiniciado | US2, FR-007, SC-001 |
| `dryRun` da restauração | lista adições/alterações/remoções **sem valores** e não altera nada | FR-008 |
| Falha no meio da restauração | volume anterior intacto; `pre-restore` presente | VI, FR-008 |
| Backup desligado por app | nada é copiado | US3.3 |
| Volume 6 GB, limite 5 GB | `deploy/restart/rollback` → `422 volume_limit_exceeded` em ≤ 5 s; app no ar; backup do volume pulado; alerta | US3.4, FR-022, SC-008 |
| Limite sobe (ou volume diminui) | ligar volta a funcionar | FR-024 |
| Admin do tenant tenta subir o próprio limite (multi) | `403 volume_limit.central_only` | FR-023 |
| Membro (não admin) chama as rotas | `403` | FR-016 |
| Layout: Drive, S3 e local | `workspaces/`, `apps/`, `averitor-instance/` na raiz; multi, nos destinos externos: `<slug>/{apps,workspaces}`; pasta local: `backups/{apps,workspaces}/<app>` sem pasta de tenant | FR-025/026, SC-009 |
| Migração com backups antigos de workspace | continuam listados e restauráveis durante e depois; segunda execução não altera nada | FR-027 |
| Renomear slug do tenant | backups acessíveis; Drive renomeado; S3/local mantêm `backup_folder` | edge case |
| App publicado rodando no mesmo servidor | Operações mostra estado, memória, CPU e armazenamento; valores mudam sob carga em ≤ 2 min | US5, FR-028, SC-010 |
| App parado / em outro servidor | parado: 0 de memória e CPU; outro servidor: "sem monitoramento" com motivo, sem valores | US5.2/3, FR-030 |
| Armazenamento a 80% e 100% do limite | faixa destacada e alerta ao cruzar 100% | US5.4, FR-031 |
| Histórico `?scope=published` | série de 7 dias; poda após a retenção; amostras antigas de workspaces preservadas pela migração da tabela | FR-029 |
| Disco sem espaço livre (< 2,2× o tamanho medido) | backup recusado antes de começar com `published_backup.no_space` e alerta; app intacto | edge case, F12 |
| Histórico e `pre-restore` | `runs` de 90 dias na API e na tela; no máximo 3 `pre-restore` locais por app | FR-010, FR-015 |
| Tenant A tenta abrir o backup do tenant B | falha (chaves por tenant) | FR-006, Princípio VII |
| Agente de servidor antigo com central nova | continua funcionando no layout `backups/<app>` | FR-019 |
| Push no Git com o app acima do limite (Coolify direto) | **não** é bloqueado (limitação documentada); ações pelo Averitor são | FR-022 |
| Backup de 5 GB | memória do Averitor estável (< 512 MB total) — `tests/memory` | Princípio I |

## 2. Manual com servidor real **[validar — não coberto por fakes]**

Pré-requisito: Averitor e Coolify no **mesmo servidor** (`deploy/compose.coolify.yaml`), `docker-socket-proxy` com `CONTAINERS` e `POST`.

1. Publicar um app de teste com volume (ex.: SQLite ou uploads) e 3 variáveis (1 secreta); gravar arquivos conhecidos no volume.
2. Governança → Backups → "Apps publicados": app aparece com cobertura **completa**; clicar "Fazer backup agora"; conferir o arquivo no destino.
3. Apagar os arquivos do volume, mudar uma variável e criar outra; "Restaurar"; confirmar a tela de diferenças; o app volta com os arquivos e as variáveis do backup.
4. Confirmar nos rótulos reais do Coolify (R1) que o app foi achado para: app de Dockerfile e app de compose.
5. Encher o volume acima do limite → recusar reiniciar pelo Averitor; fazer push no Git e **observar** se o Coolify ainda publica (limitação R7).
6. Apontar o Averitor para um Coolify de **outro servidor** → app `only_env`, motivo "não encontrado neste servidor".
7. Drive e S3 reais: backup, listagem, restauração e a migração do layout antigo (R6); agente real (spec 005) para o `workspaces/`.

Registrar o resultado no `MEMORY.md`; o que não foi possível validar fica listado como pendência (como nas specs 005 e 006).

## 3. Variáveis de ambiente (só nomes)

`PUBLISHED_BACKUP_CONCURRENCY` (opcional, padrão 1). Demais ajustes ficam nas configurações já existentes (destino, hora, retenção) e nos limites da central.
