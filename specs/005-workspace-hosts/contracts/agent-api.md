# Contrato: API do agente (central → host)

HTTPS, certificado do host com impressão digital fixada pela central. Toda chamada leva `Authorization: Bearer <token>`.
Prefixo `/v1`. Erros: JSON `{"code": "...", "message": "..."}` com os mesmos códigos de `docker.StartError` e
`UnavailableError` quando aplicável. Ids validados por `idPattern` (`^[a-z0-9]{8,64}$`); nomes de backup por `backupNameRe`.
O agente **não** tem rota de passagem para o Docker.

| Método e rota | Função | Notas |
|---------------|--------|-------|
| `GET /v1/status` | saúde e capacidade | `apiVersion`, `agentVersion`, Docker, `arch`, memória total/disponível, disco do `/data` (total/livre), imagem presente (ref, digest), uso de memória por ambiente |
| `GET /v1/containers` | reconciliação | lista por rótulo `averitor.app`: appId, orgId, containerId, running |
| `POST /v1/apps/{id}/start` | `Start` | corpo: imagem, env, limites, `files[]` (nome, base64, modo, caminho no contêiner), `caches[]` (tipo, chave), cmd; devolve `{containerId, network}` |
| `POST /v1/apps/{id}/stop` | `Stop` | idempotente; apaga `run/{id}` |
| `POST /v1/apps/{id}/prepare` | `EnsureDataDir` + `PrepareWorkdir` | corpo: `name` |
| `POST /v1/apps/{id}/exec` | `ExecOutput` | corpo: user, cmd, stdin; devolve stdout/código |
| `GET /v1/apps/{id}/tty` | terminal | *upgrade* para fluxo bruto; `resize` por `POST /v1/apps/{id}/tty/resize` |
| `GET /v1/apps/{id}/stats` | `Stats` | memória e CPU |
| `GET /v1/apps/{id}/disk` | `DiskUsage` | bytes |
| `CONNECT averitor-ws-{id}:{porta}` | túnel TCP | só nomes `averitor-ws-*` e portas: do editor e as de prévia permitidas pela central na chamada anterior de `start` |
| `POST /v1/apps/{id}/attach` | reconecta o agente à rede do ambiente | usado após reiniciar o agente |
| `POST /v1/images/refresh` | `RefreshImage` | corpo: ref; devolve `{updated, present}` |
| `GET /v1/apps/{id}/backups` | lista | nome, bytes, data |
| `POST /v1/apps/{id}/backups` | cria | corpo: nome; usa o mesmo script do `BackupDataDir` |
| `POST /v1/apps/{id}/backups/{name}/restore` | restaura | ambiente desligado |
| `DELETE /v1/apps/{id}/backups/{name}` e `DELETE /v1/apps/{id}/backups` | remove | o segundo apaga todos |
| `GET /v1/apps/{id}/export` | tar do diretório + manifesto (trailer) | para mover |
| `PUT /v1/apps/{id}/import?files=&bytes=&sha256=` | recebe, confere e renomeia | recusa se o destino existe e não está vazio |
| `DELETE /v1/apps/{id}/data` | `RemoveDataDir` | |

Limites: corpo máx. 1 MiB (exceto `import`), prazo por rota; `import`/`export` em *streaming*, sem armazenar na memória.
Rotação de credenciais: o agente aceita o novo token/certificado por reinício com as novas variáveis (a central gera o
comando).

## Interface Go

`wshosts.HostRuntime` agrupa os métodos acima (ver R3). `docker.Client` (local) e `agentclient.Client` (remoto) a
implementam; o teste de contrato roda a mesma suíte nos dois com um `docker` falso.
