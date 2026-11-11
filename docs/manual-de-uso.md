# Manual de uso

Passo a passo para quem usa o Averitor. Os nomes entre **negrito** são os da interface.

## Primeiro acesso (admin)

1. Abra o endereço do Averitor e entre com o login configurado. Se ainda não há login, clique em "Não consigo
   entrar" (ou abra `/?setup=1`) e informe o `BOOTSTRAP_TOKEN`; a sessão abre como o admin definido em
   `BOOTSTRAP_ADMIN_EMAIL`.
2. Em **Integrações**, escolha a origem do código (Gitea ou GitHub) e o destino de publicação (Coolify) e use
   **Testar conexão**. A aba **Provedores de login** define os domínios de e-mail autorizados.
3. Em **Chaves de IA**, cadastre o modelo de IA. Em **Configurações**, ajuste tempos, limites, idioma e os
   **Recursos padrão dos ambientes** (memória, CPU e disco das Receitas que os deixam em branco);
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

## Backups dos apps (admin)

- **Governança → Backups** lista todos os apps com a quantidade de backups, o espaço ocupado (no servidor e, se houver, no backup externo) e a data do
  último. Clique num app para ver os backups dele, com os cartões de espaço, fazer um backup agora, restaurar ou excluir.
- Em **Configurações → Backups → Onde guardar os backups**, marque **Servidor**, **Backup externo (integração)** ou as duas caixas. Para usar o externo, cadastre antes o Google Drive em
  **Integrações → Backup externo** e clique em **Testar**.
- O botão **Fazer backup de tudo agora** (na página Backups) faz o backup manual de todos os apps, um de cada vez, em segundo plano; apps ocupados ou
  em preparo ficam de fora. Na página de cada app, o backup em andamento mostra a etapa (compactando, enviando ao destino externo com a porcentagem) e,
  se a última operação falhou, o motivo aparece num aviso (por exemplo, falta de cota no Google Drive). Um envio que fica 3 minutos sem andar é cancelado
  com erro, e o backup do servidor é mantido.
- Restaurar desliga o ambiente e troca os dados; uma cópia dos dados atuais fica guardada no servidor antes. Se o backup só existe no externo, ele é baixado primeiro.
- Se a integração não responder, a tela avisa e mostra só o que está no servidor. O prazo de guarda e a hora do backup diário ficam em **Configurações → Backups**.
- **Configurações** tem abas: Geral, Ambientes, Backups, Acesso e publicação, Personalização e Sistema.

## Backup dos apps publicados (admin)

Em **Governança → Backups**, na aba **Apps publicados** cuida dos dados dos apps que o Averitor publica no Coolify. "Dados do app" são os arquivos que o app guarda fora do código (banco SQLite, uploads...).

- **Situação de cada app:** **Protegido** (dados e variáveis com backup bom recente), **Só variáveis** (os dados não podem ser lidos; o motivo aparece), **Sem cobertura** (backup desligado ou destino sem suporte), **Aguardando o primeiro backup**, **Backup desatualizado** (último bom há mais de 48 h) e **Publicado fora do Averitor** (não há o que guardar). Embaixo de cada situação o texto diz o que fazer.
- A página **Backups** tem as abas **Ambientes**, **Apps publicados** e, no standalone, **Averitor** (o backup da configuração do próprio Averitor; no multi-tenant ele fica no menu **Backup** da central).
- No topo da aba: o destino, os cartões (apps, **quantidade de backups** e **espaço ocupado** no Averitor Padrão e no backup externo) e **Fazer backup de tudo agora**, que inicia o backup de todos os apps publicados com o backup ligado (em segundo plano, sem parar os apps).
- **Fazer backup agora** e a chave de cada app (liga/desliga o automático; vem ligado). O app **não é parado**; o backup roda em segundo plano e a linha mostra a etapa.
- **Clicar no nome do app** abre a página de backups dele, na aba **Apps publicados** (a outra aba, **Ambientes**, tem os backups do ambiente de edição): cartões de quantidade e espaço, liga/desliga, **Fazer backup agora**, a lista de backups (restaurar, baixar, excluir), o **histórico de execuções dos últimos 90 dias** e o limite de tamanho. A aba só existe para admin e para app publicado pelo Averitor.
- **Configuração própria:** em **Configurações → Backups**, o bloco **Backup dos apps publicados** tem retenção, hora do backup diário e destino (Averitor Padrão e/ou integração) independentes dos do bloco **Backup dos ambientes de edição**. Enquanto você não salvar o bloco, ele vale o mesmo dos ambientes.
- **Restaurar:** a tela mostra os dados que voltam e os **nomes** das variáveis que serão adicionadas, alteradas e removidas (nunca os valores). Ao confirmar, o Averitor guarda uma cópia do estado atual, para o app, troca os dados, ajusta as variáveis e liga de novo. Se faltar uma pasta de dados no app, a restauração é bloqueada e o motivo aparece.
- **Só funciona com o Coolify no mesmo servidor do Averitor.** Com o Coolify em outro servidor, só as variáveis são guardadas.
- **Limite de tamanho dos dados** (padrão 5 GB por app): acima dele o Averitor não liga, reinicia nem republica o app (o que já está no ar continua) e a mensagem diz o tamanho, o limite e a quem pedir aumento. No standalone o admin ajusta em **Configurações → Backups** (bloco do limite); no multi-tenant, quem ajusta é a central (**Backup → Limite dos apps**).
- **Onde ficam os arquivos:** na mesma pasta/integração dos demais backups, em `apps/<app>/`; os dos ambientes ficam em `workspaces/<app>/` e o do Averitor na raiz (no multi-tenant, tudo dentro da pasta do slug do tenant).
- **Recuperação numa instalação nova:** primeiro restaure o **backup do Averitor** (`averitor restore`, veja `deploy/README.md`), com a mesma `SECRET_KEY`; depois abra **Governança → Backups**, escolha o app publicado e use **Restaurar** (o backup do app só abre com a chave do próprio tenant).
- Se o backup falhar ou o app passar do limite, aparece um alerta; o último backup bom é mantido.

## Apps publicados na Operação (admin)

Na tela **Operação**, o card **Apps publicados** (junto aos de servidor, ambientes e fila) soma ligados, memória, processamento e armazenamento dos apps publicados, e a aba **Apps publicados** (ao lado de **Ambientes**; as abas só aparecem quando há apps publicados pelo Averitor) mostra, para cada app publicado pelo Averitor no mesmo servidor, o estado, a memória, o processamento (milésimos de núcleo) e o armazenamento dos dados ao lado do limite, com destaque a partir de 80% e acima de 100% (o texto também diz). O armazenamento mostra a hora da última medição (refeita a cada hora). **Ver histórico** traz os últimos 7 dias. App fora deste servidor aparece como **Sem monitoramento**, com o motivo.

## Backup do próprio Averitor (admin)

- **Standalone:** em **Governança → Backups**, o cartão **Backup do Averitor** mostra os backups da configuração (um por dia, mais os manuais), onde estão (servidor e/ou backup externo) e o botão **Fazer backup do Averitor agora**. Destino e retenção são os mesmos de **Configurações → Backups**.
- **Multi-tenant:** o menu **Backup** da central tem a retenção, o horário, as caixas **Servidor**/**Backup externo**, as integrações de backup da central (Google Drive ou S3, independentes das dos tenants) e a lista com **Fazer backup do Averitor agora**.
- O arquivo é cifrado. **Guarde a `SECRET_KEY` num cofre fora do servidor**: sem ela não há como restaurar. Para restaurar, com o serviço parado: `averitor restore <arquivo> --data-dir /data` (veja `deploy/README.md`).
- Se um backup falhar, aparece um alerta e o motivo na própria tela; o último backup bom é mantido.

## Averitor Padrão

- A caixa que antes se chamava **Servidor** agora é **Averitor Padrão**: o destino padrão dos backups. No standalone, é a pasta de backups do servidor.
- No multi-tenant, quem administra a central escolhe no menu **Backup → Averitor Padrão** se o Padrão é a pasta do servidor ou uma integração de backup (Google Drive ou S3). Quem escolheu o Padrão não precisa fazer mais nada: os backups vão ao destino definido pela central, separados por tenant. Também é possível marcar a integração própria do tenant, para gravar nos dois.
- Trocar o Padrão vale para os próximos backups; os que já existem ficam onde estão.

## Listagem de apps, barra do editor e Operação

- Os filtros da listagem de **Apps** (área, pasta e estado) ficam guardados na sessão do navegador: ao sair da tela e voltar, ela aparece filtrada. Fechar a aba limpa os filtros; uma área ou pasta apagada nesse meio-tempo é descartada do filtro.
- Ao abrir um app, a barra do topo traz, antes de **Pré-visualizar**, um balão com a **memória** e o **disco** do ambiente (consumo / limite, com barra), atualizado a cada 5 segundos. Com o ambiente desligado, a memória aparece como "—" e o disco mostra a última medição.
- Na tela **Operação**, os ambientes vêm separados em **Ambientes ligados** (rodando ou ligando) e **Ambientes desligados**, e a ordenação padrão é pelo maior consumo de memória (nos desligados, que não têm memória, desempata pelo maior disco).

## Variáveis do teste e reinício do app

- O botão **Variáveis** grava o `.env` do app. O app só lê as variáveis quando **inicia**: por isso, se ele estiver
  rodando, o Averitor o reinicia sozinho ao salvar e avisa "O app foi reiniciado".
- Para forçar o reinício a qualquer momento, use **Reiniciar app** na barra do editor e depois **Pré-visualizar**.
  O app anterior é encerrado e a porta é liberada. Se a Receita não tem comando de início, o botão avisa que não há
  como reiniciar por ali (peça à IA para reiniciar o app).
- As variáveis da **publicação** (site oficial) são outras: ficam na tela de Publicação do app e só valem depois de
  **Aplicar**.

## Publicar e gerir a publicação

- Ao clicar em **Publicar alterações**, o painel mostra um resumo curto: quantos commits serão enviados e os
  assuntos dos 5 mais recentes (mais "… e mais N"), incluindo as alterações ainda sem commit, que viram um commit
  novo. Os arquivos ficam numa seção **Arquivos alterados (N)**, fechada; clique para abrir a lista (com rolagem).
- Publique pelo painel do app. A IA registra o trabalho em commits locais, com mensagens que explicam cada
  mudança; ao publicar, o Averitor envia todos eles e salva num último commit o que ainda estava solto (com a lista
  de arquivos novos `A`, alterados `M` e removidos `D`). A **Auditoria** mostra quantos commits foram enviados e os
  assuntos deles. A IA nunca envia ao repositório: só o botão faz isso. Em caso de erro, o painel mostra a causa.
- Depois do envio, a barra do editor mostra **Publicação: na fila** até o Averitor receber o aviso do repositório e
  abrir a publicação nova; só então passa a **publicando**, **no ar** ou **falhou** (a publicação anterior nunca é
  mostrada como resultado do envio).
- Gerencie variáveis de ambiente e segredos do app publicado pelo portal.
- Defina quem pode acessar o app publicado e, se permitido, libere a gestão aos membros da área.
- É possível republicar, reiniciar ou voltar à versão anterior; a **Auditoria** lista envios e publicações.

## Servidores de ambientes (admin da plataforma)

Quando houver mais de um servidor para os ambientes, a tela **Servidores** (menu de administração) lista cada um com estado,
memória e disco (usados, reservados e limite) e quantos ambientes tem.

1. **Adicionar servidor**: informe o nome e o endereço HTTPS do agente. Guarde o token mostrado (só aparece uma vez) e
   siga o passo a passo de [deploy/README.md](../deploy/README.md) ("Hosts de ambientes") no servidor novo.
2. **Testar conexão** confere Docker, arquitetura, memória, disco, imagem e permissões; só depois o botão **Ativar** funciona. Se a arquitetura do servidor (por exemplo amd64) for diferente da da central (por exemplo arm64), o teste só **avisa**: o servidor recebe ambientes novos normalmente, mas **mover** ambientes ou tenants com dados entre servidores de arquiteturas diferentes é recusado (os arquivos trazem binários nativos).
3. Os ambientes novos vão sozinhos ao servidor com mais folga; quem edita não vê nem escolhe o servidor.
4. **Esvaziar** impede novos ambientes no servidor (nada é movido sozinho). Em **Ambientes**, escolha **Mover para…** num
   ambiente desligado: a cópia é conferida e a cópia antiga só some quando você clicar em **Apagar a cópia antiga**.
5. Se um servidor não responde, ele aparece como indisponível, um alerta é gerado e ele volta sozinho quando responder.
   Se nunca mais voltar, use **Declarar perdido** (digite o nome e o motivo); depois, em **Apps**, **Recriar ambiente vazio**.
   Só o que já estava no repositório Git é recuperado.
6. No multi-tenant (central) o servidor é do **tenant**, não do ambiente: veja a seção seguinte.

## Servidor e cota de um tenant (super admin, na central)

1. **Criar tenant**: se houver mais de um servidor ativo, escolha o **Servidor de ambientes** (o de mais folga já vem marcado) e,
   se quiser, preencha a **cota** (vazio = sem limite). Tudo isso pode mudar depois.
2. **Mover o tenant** (página do tenant, card *Servidor de ambientes*): escolha o destino, confira o resumo (ambientes, tamanho,
   espaço livre e posição na fila) e confirme. Os ambientes ligados são desligados antes e **ficam desligados** no novo servidor;
   o tenant fica "em manutenção" até o fim. Acompanhe o progresso, cancele se precisar e, depois de conferir o tenant no novo
   servidor, clique em **Apagar a cópia antiga**.
3. **Cota** (card *Cota* da página do tenant): informe memória, CPU, disco, ambientes ligados e apps criados. Cada medidor mostra
   usado, limite e disponível, com o estado também em texto ("perto do limite", "acima do limite"). Quem estoura um limite vê
   uma mensagem clara ao abrir um ambiente ou criar um app e o admin do tenant recebe um alerta em 80% e 100%.
4. **Operação** (menu lateral): cada servidor com memória, CPU, disco e o histórico de 24 horas; a lista de tenants por consumo
   (ordene por memória, CPU ou disco) e, abrindo um tenant, os ambientes dele com **Desligar** (informe o motivo).
5. **Lista de tenants**: memória, CPU e disco somados de cada tenant, com a proporção da cota quando houver.
6. O admin do **tenant** vê, na Operação dele, só os ambientes e a cota; nunca dados de servidor.

## Dúvidas comuns

**O ambiente não abre / mostra "o ambiente encerrou logo ao iniciar".** O contêiner morreu. Tente abrir de novo
(o Averitor religa sozinho); se se repetir, avise o admin: pode ser falta de memória na Receita (aumente a memória) ou
falha na imagem do ambiente.

**Aparece "sem credencial do Gitea para enviar alterações".** Saia e entre de novo no Averitor e reabra o editor: o
token da sua conta é regravado ao abrir.

**Aparece "Remote Extension host terminated unexpectedly".** O editor ficou sem memória e o sistema matou o processo.
Feche a janela e abra de novo; o admin deve aumentar a memória da Receita ou o padrão em **Configurações** (2048 MB ou mais), ou só a do app em **Apps → Editar → Memória deste app** (só no modo standalone); vale na próxima vez
que o ambiente ligar, então desligue e abra de novo. No painel **Operação**,
a barra de memória do app mostra se ele está perto do limite.

**A barra mostra "Publicação: não começou".** O envio chegou ao repositório, mas o Averitor não recebeu o aviso
(webhook) em 2 minutos, e a publicação não entra no histórico. Avise o admin: em geral o webhook do repositório
aponta para um endereço antigo do Averitor (por exemplo, depois de mudar o `PUBLIC_URL`). Ele deve corrigir a URL do
webhook `…/hooks/repo/<provedor>/<id do app>` nas configurações do repositório e publicar de novo.

**Fiquei na fila para abrir.** O Averitor limita quantos ambientes ligam ao mesmo tempo; aguarde a sua vez. O admin vê
as filas e o consumo de memória, CPU e disco de cada app (com barras) no painel **Operação**.

**Não consigo abrir um app.** Confira se você pertence à área do app e se outra pessoa já não está com o ambiente.

**O ambiente aparece "indisponível".** O servidor onde ele roda não está respondendo; os outros ambientes seguem normais.
Aguarde: ao voltar, o ambiente volta sozinho. Se aparecer "perdido", o admin precisa recriá-lo (o que não foi enviado ao
Git é perdido).

**Perdi o link de convite do tenant.** O link aparece uma única vez e não dá para recuperá-lo. Na central, em **Tenants →** o tenant → **Convites de primeiro acesso**, informe o e-mail do admin e clique em **Enviar convite**: o novo link aparece logo abaixo do botão (com **Copiar link**) e o anterior deixa de valer.

**Perdi o acesso ao login.** Use o `BOOTSTRAP_TOKEN` (veja "Primeiro acesso").
