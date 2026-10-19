# Manual de uso

Passo a passo para quem usa o Averitor. Os nomes entre **negrito** são os da interface.

## Primeiro acesso (admin)

1. Abra o endereço do Averitor e entre com o login configurado. Se ainda não há login, clique em "Não consigo
   entrar" (ou abra `/?setup=1`) e informe o `BOOTSTRAP_TOKEN`; a sessão abre como o admin definido em
   `BOOTSTRAP_ADMIN_EMAIL`.
2. Em **Integrações**, escolha a origem do código (Gitea ou GitHub) e o destino de publicação (Coolify) e use
   **Testar conexão**. A aba **Provedores de login** define os domínios de e-mail autorizados.
3. Em **Chaves de IA**, cadastre o modelo de IA. Em **Configurações**, ajuste tempos, limites e idioma;
   em **Personalização**, logotipo e cor.
4. Crie uma **área**, adicione as pessoas, libere a **Receita** para ela e crie o primeiro app (Receita + nome + área).

## Criar um app (admin)

1. Escolha a Receita, informe o nome do app e a área.
2. Acompanhe as etapas. Se uma falhar, corrija a causa e use **Tentar de novo**: nada é duplicado.

## Trabalhar em um app (usuário)

1. Na lista de apps da sua área, clique para abrir o ambiente. Se estiver desligado, ele liga (pode haver fila; a
   posição aparece na tela).
2. Edite conversando com a IA no navegador. Só uma pessoa por vez detém o ambiente; as alterações vão ao repositório
   em nome dela.
3. Ao fechar, o ambiente continua ligado por um tempo de carência e depois desliga. O trabalho fica guardado e ele
   religa ao abrir de novo.

## Publicar e gerir a publicação

- Publique pelo painel do app. A IA registra o trabalho em commits locais, com mensagens que explicam cada
  mudança; ao publicar, o Averitor envia todos eles e salva num último commit o que ainda estava solto (com a lista
  de arquivos novos `A`, alterados `M` e removidos `D`). A **Auditoria** mostra quantos commits foram enviados e os
  assuntos deles. A IA nunca envia ao repositório: só o botão faz isso. Em caso de erro, o painel mostra a causa.
- Gerencie variáveis de ambiente e segredos do app publicado pelo portal.
- Defina quem pode acessar o app publicado e, se permitido, libere a gestão aos membros da área.
- É possível republicar, reiniciar ou voltar à versão anterior; a **Auditoria** lista envios e publicações.

## Dúvidas comuns

**O ambiente não abre / mostra "o ambiente encerrou logo ao iniciar".** O contêiner morreu. Tente abrir de novo
(o Averitor religa sozinho); se se repetir, avise o admin: pode ser falta de memória na Receita (aumente a memória) ou
falha na imagem do ambiente.

**Aparece "sem credencial do Gitea para enviar alterações".** Saia e entre de novo no Averitor e reabra o editor: o
token da sua conta é regravado ao abrir.

**Aparece "Remote Extension host terminated unexpectedly".** O editor ficou sem memória e o sistema matou o processo.
Feche a janela e abra de novo; o admin deve aumentar a memória da Receita (2048 MB ou mais). No painel **Operação**,
a barra de memória do app mostra se ele está perto do limite.

**Fiquei na fila para abrir.** O Averitor limita quantos ambientes ligam ao mesmo tempo; aguarde a sua vez. O admin vê
as filas e o consumo de memória, CPU e disco de cada app (com barras) no painel **Operação**.

**Não consigo abrir um app.** Confira se você pertence à área do app e se outra pessoa já não está com o ambiente.

**Perdi o acesso ao login.** Use o `BOOTSTRAP_TOKEN` (veja "Primeiro acesso").
