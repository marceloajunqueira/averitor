# Testes contra uma instância instalada

Esta suíte conversa com um Averitor **de verdade** (por exemplo, a VPS de testes) pela API HTTP. Ela cobre o que os
testes com API simulada não cobrem: o login, as rotas reais, as validações do servidor e, opcionalmente, o ciclo do
ambiente de edição (abrir, limites, "Publicar alterações", variáveis com reinício da prévia, desligar).

Sem `AVERITOR_TEST_URL`, todos os testes são ignorados, então `go test ./...` continua verde.

## Variáveis (só os nomes; os valores ficam fora do Git)

| Variável | Obrigatória | Para que serve |
|---|---|---|
| `AVERITOR_TEST_URL` | sim | Endereço da instância (por exemplo, `https://averitor-teste.exemplo.com`), com o prefixo se houver. |
| `AVERITOR_TEST_BOOTSTRAP_TOKEN` | sim, ou o cookie | Token do primeiro acesso (`BOOTSTRAP_TOKEN` da instância): abre uma sessão do admin. |
| `AVERITOR_TEST_SESSION_COOKIE` | alternativa | Valor do cookie `averitor_session` de um admin. Use quando o token já não vale. |
| `AVERITOR_TEST_MUTATE` | para os cenários que alteram dados | `1` libera criar/apagar área, trocar configurações e ligar o ambiente. |
| `AVERITOR_TEST_APP_ID` | para o ciclo do ambiente | Id de um app de teste que já existe na instância. |

## Como rodar

```bash
set -a; . ./.env; set +a      # carrega as variáveis acima (o .env fica fora do Git)
make test-remote              # ou: go test -count=1 -v ./tests/remote/...
```

Somente leitura (sem `AVERITOR_TEST_MUTATE`): saúde, API exige sessão, sessão de admin, rotas de leitura do painel,
escrita de outra origem recusada, recursos padrão nas Configurações e limites de cada ambiente no painel Operação.

Com `AVERITOR_TEST_MUTATE=1`: ida e volta das Configurações (com validação dos limites mínimos; o valor original é
restaurado no final), ciclo de uma área de teste (`zz-area-…`, apagada no final) e, com `AVERITOR_TEST_APP_ID`, o
ciclo do ambiente (liga, confere, salva uma variável `ZZ_REMOTE_TEST`, reinicia a prévia e **desliga o ambiente**).

## Cuidados

- Use só uma instância **descartável**, sem dados reais: os cenários alteram configurações e ligam ambientes.
- O token do primeiro acesso **deixa de funcionar** depois que alguém entra por um provedor de login. Se for o caso,
  use `AVERITOR_TEST_SESSION_COOKIE`. Não há teste com token errado, para não acionar o limite de tentativas.
- Trate o token e o cookie como senha de admin: não os coloque em commits, em logs nem em chats; troque o token ao
  terminar uma rodada.
- A suíte tem um teste de si mesma (`harness_test.go`) contra um servidor imitado: ele roda sempre e garante que o
  login, as validações e a limpeza funcionam. Ele **não** prova que a instância real responde como o imitado: a
  primeira rodada contra uma instância pode revelar rotas ou formatos diferentes.
