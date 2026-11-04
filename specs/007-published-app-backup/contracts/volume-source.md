# Contrato: capacidade opcional `VolumeSource` do destino de publicação

Princípio IV: o serviço `pubbackup` não conhece o Coolify. Quem sabe onde ficam os dados de um app é o adaptador do destino, que implementa
esta interface **opcional** (checada por `p.(providers.VolumeSource)`); sem ela, o app fica `only_env` com motivo `publisher_unsupported`.

```go
// Mount é uma montagem persistente do app publicado.
type Mount struct {
	Destination string // caminho dentro do contêiner (chave estável entre recriações)
	Type        string // "volume" (nomeado) ou "bind"
	Name        string // nome do volume, quando Type == "volume"
	Source      string // caminho no servidor, quando Type == "bind"
	ReadOnly    bool
}

// VolumeSource diz onde ficam os dados persistentes de um app no servidor onde o Averitor roda.
type VolumeSource interface {
	// Mounts devolve as montagens persistentes do app visíveis a este Averitor.
	// Devolve ErrNotLocal quando o app não está neste servidor (destino remoto ou ainda não publicado).
	Mounts(ctx context.Context, app RemoteApp) ([]Mount, error)
}

var ErrNotLocal = errors.New("o app não está neste servidor")
```

## Implementação Coolify (`providers/publisher/coolify/volumes.go`)

1. Lista contêineres do daemon local com filtro de rótulo `coolify.managed=true`; seleciona os do app por `coolify.applicationId` ou, para
   compose, pelo UUID do recurso no nome do contêiner/projeto (`app.UUID`). **[validar]** rótulos na versão em uso.
2. Inspeciona cada um (`GET /containers/{id}/json`) e junta os `Mounts` por `Destination`, descartando:
   - `/var/run/docker.sock` e qualquer bind sob `/var/run`, `/proc`, `/sys`, `/dev` (nunca copiados);
   - montagens `tmpfs`;
   - binds de arquivo único (File Mount do Coolify: cobertos pelo repositório/variáveis; fora do escopo desta versão).
3. Sem contêiner encontrado: `ErrNotLocal`.
4. O cliente Docker é o do `internal/runtime/docker` (pelo `docker-socket-proxy`); o adaptador recebe um `ContainerInspector` mínimo para os testes usarem fake.

## Capacidade opcional `UsageSource` (monitoramento, FR-028/029)

```go
// UsageSource diz o consumo atual do app publicado neste servidor.
type UsageSource interface {
	// Usage soma os contêineres do app: state é running, stopped ou unknown; ErrNotLocal quando o app não está neste servidor.
	Usage(ctx context.Context, app RemoteApp) (state string, memBytes, cpuNanos uint64, err error)
}
```

O adaptador Coolify usa a mesma seleção de contêineres de `Mounts` e `GET /containers/{id}/stats?stream=false` (mesma chamada de
`docker.Client.Stats`). `memBytes` desconta cache (como nos workspaces) e `cpuNanos` é acumulado; quem calcula milésimos de núcleo é o `Collector`.

## Auxiliar de leitura/escrita (`runtime/docker/published.go`)

| Operação | Auxiliar | Detalhes |
|---|---|---|
| `MeasureMount(m)` | `du -sk -x /v` | `:ro`, sem rede, prazo 30 s |
| `DumpMount(m, dst)` | `nice -n 19 tar -cf /out/<n>.tar -C /v .` | `:ro`; códigos de saída 0 e 1 aceitos (arquivo mudou durante a leitura); `/out` é a pasta temporária do backup |
| `LoadMount(m, src)` | extrai para `/v/.avrestore-<id>` e troca o conteúdo | `:rw`, `--numeric-owner`, só depois de extrair com sucesso; `rm` do temporário no fim |

Todos: `CapDrop ALL` + só as capacidades necessárias (`CHOWN`, `DAC_OVERRIDE`, `FOWNER`), `NetworkMode none`, imagem do auxiliar atual
(`runHelperWith`), nome com prefixo `averitor-pubbackup-` para a limpeza de órfãos na subida (como os auxiliares atuais).
