# Feature Specification: Multi-Tenant com Central de Administração

**Feature Branch**: `004-multi-tenant-central`

**Created**: 2026-10-19

**Status**: Draft

**Input**: User description: "Finalizar o conceito de Multi-Tenant: central para administrar os tenants (acessível só por super admins, no domínio principal da instalação); administradores e dados de cada tenant; limites globais por tenant (memória, disco, CPU, ambientes ligados e criados); proxy de IA geral (plataforma e BYOK) com medição por app, chave real fora dos ambientes e modelo da plataforma opcional, com limite por plano; um subdomínio por tenant, com o acesso redirecionado pelo gateway; dados segregados por tenant; tela de operação global com os ambientes de todos os tenants e a situação do servidor; fila de processos gerenciada globalmente."

## Contexto

Hoje o Averitor tem uma única organização por instalação: todo dado já carrega o identificador da organização (princípio VII da constituição), mas há uma só, criada na instalação, e o administrador dela vê tudo, inclusive o servidor e a fila. Esta spec transforma a **organização em tenant**: uma mesma instalação passa a atender várias empresas, isoladas entre si, e surge uma **central** (acima dos tenants) para quem opera o produto.

Há dois níveis de administração, que não se confundem:

- **Super admin**: opera a plataforma inteira (cadastra tenants, define limites e planos, vê o servidor e a fila global).
- **Admin do tenant**: administra a própria empresa (pessoas, áreas, receitas, integrações, chaves), como o admin de hoje, mas sem enxergar o servidor, a fila global nem outros tenants.

## Clarifications

### Session 2026-10-19

- Q: Nesta entrega, "várias instâncias" significa o quê? → A: Uma instalação do Averitor em um servidor, com vários tenants; a fila global é compartilhada e justa entre eles. Vários servidores (nós) ou réplicas do Averitor ficam fora desta entrega.
- Q: Como o primeiro admin de um tenant novo entra, já que o tenant ainda não tem provedor de login? → A: Por um link de convite de uso único e com validade, gerado na central para o e-mail do admin; ele abre uma sessão restrita ao cadastro do login do tenant.
- Q: Quando um tenant é suspenso, o que acontece com os apps já publicados? → A: Os apps publicados e os ambientes de edição são parados; quem entra no tenant vê a mensagem "Ambiente suspenso" na página inicial (o admin do tenant, no mínimo). Ao reativar, os apps e os ambientes podem voltar.
- Q: O ambiente de edição deve ficar impedido de chamar provedores de IA diretamente, fora do proxy? → A: Não. A saída de rede do ambiente continua livre; o relatório de consumo mede somente o que passa pelo proxy, e controlar a saída de rede fica fora desta entrega.
- Q: Como os super admins fazem login na central? → A: Por um provedor de login próprio da central, cadastrado na instalação e independente dos provedores dos tenants.
- Q: O que o super admin pode ver dentro de um tenant, e pode agir nele? → A: Acesso completo, como o admin do tenant (pessoas, apps, código, conversas e consumo), inclusive configurar, editar, ligar e desligar, por uma sessão de suporte iniciada na central. Cada ação é registrada como feita pelo super admin e fica visível ao admin do tenant. (O suporte intenso é esperado no início da operação.)
- Q: O subdomínio de um tenant pode ser alterado depois de criado? → A: Sim, o super admin pode renomeá-lo a qualquer momento; o endereço antigo redireciona ao novo por um prazo e depois deixa de valer.
- Q: Com o servidor sem memória ou disco livre e o tenant dentro dos próprios limites, o que acontece com um pedido de ligar um ambiente? → A: O pedido é recusado com aviso de capacidade e a central alerta o super admin; nada fica na espera e nenhum ambiente já ligado é desligado.
- Decisão (2026-10-19): cada ambiente tem um **limite rígido de 98%** da própria memória e do próprio disco, para evitar corrupção de dados; ao atingi-lo, o ambiente é encerrado de forma ordenada, mostra o aviso de que o limite foi atingido e o admin do tenant é avisado.
- Decisão (2026-10-19): o proxy de IA é geral e obrigatório, inclusive para chaves próprias (BYOK), para medir o consumo por app e para que a chave real nunca entre no ambiente. Substitui a ideia inicial de medir só o modelo da plataforma.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Super admin cadastra e administra tenants (Priority: P1)

O super admin entra na central, cria um tenant (nome, identificador do subdomínio e dados da empresa), define quem são os administradores dele e escolhe o plano. Depois consegue editar os dados, trocar os administradores, suspender e reativar o tenant. A pessoa indicada como admin do tenant recebe acesso ao subdomínio do tenant e passa a configurar a empresa por conta própria.

**Why this priority**: sem tenants cadastráveis não existe multi-tenant; é o menor recorte que entrega valor (já permite atender uma segunda empresa).

**Independent Test**: com um super admin cadastrado, criar o tenant "acme" com um admin; entrar no subdomínio do tenant com esse admin e ver o portal vazio da empresa, sem nenhum dado de outro tenant.

**Acceptance Scenarios**:

1. **Given** um super admin autenticado na central, **When** cria um tenant com nome, subdomínio livre, dados da empresa, plano e um e-mail de administrador, **Then** o tenant aparece na lista como ativo e a central gera um link de convite de uso único para o administrador; ao abri-lo no subdomínio do tenant, o administrador cadastra o login do tenant e passa a entrar por ele.
2. **Given** um tenant existente, **When** o super admin edita os dados da empresa ou troca/adiciona/remove administradores, **Then** a mudança vale na hora e fica registrada na auditoria da central.
3. **Given** um tenant ativo, **When** o super admin o suspende, **Then** os ambientes de edição ligados e os apps publicados são parados, o admin do tenant que entrar vê só a mensagem "Ambiente suspenso" na página inicial, e os dados são preservados; ao reativar, o acesso volta e os apps e ambientes podem ser religados.
4. **Given** um subdomínio já usado ou reservado (por exemplo, o da própria central), **When** o super admin tenta cadastrá-lo, **Then** o sistema recusa e explica o motivo.
5. **Given** a instalação existente com uma só organização, **When** a atualização desta spec é aplicada, **Then** essa organização vira o primeiro tenant, sem perda de dados, no subdomínio escolhido durante a atualização.

---

### User Story 2 - Acesso por subdomínio e central restrita (Priority: P1)

Cada tenant é acessado pelo próprio subdomínio (`<tenant>.<domínio da instalação>`), e todo o tráfego passa pelo gateway, que entrega a requisição ao tenant certo. A central só abre no domínio principal da instalação (o configurado na subida do contêiner) e só para super admins. Um admin ou usuário de tenant nunca vê a central, e um super admin só age dentro de um tenant pela central.

**Why this priority**: é o que garante o isolamento visível ao usuário; sem isso, o cadastro de tenants (US1) não é seguro.

**Independent Test**: acessar a central com um admin de tenant (negado), com um super admin (permitido); acessar `acme.<domínio>` e `beta.<domínio>` e confirmar que cada um mostra só os próprios dados e a própria marca; acessar um subdomínio inexistente e receber a página de "tenant não encontrado".

**Acceptance Scenarios**:

1. **Given** o domínio principal da instalação, **When** um super admin entra, **Then** vê a central; **When** um admin ou usuário de tenant tenta abrir a central, **Then** o acesso é negado sem revelar quais tenants existem.
2. **Given** dois tenants ativos, **When** a mesma pessoa (mesmo e-mail) tem conta nos dois, **Then** cada subdomínio mantém sessão, perfil e dados independentes.
3. **Given** um subdomínio que não corresponde a nenhum tenant (ou a um tenant suspenso), **When** alguém o acessa, **Then** vê uma página neutra, sem dados e sem informação de outros tenants; no caso de tenant suspenso, quem tem conta nele entra e vê a mensagem "Ambiente suspenso".
4. **Given** uma sessão aberta no subdomínio de um tenant, **When** a pessoa tenta usá-la em outro subdomínio ou na central, **Then** a sessão não vale.
5. **Given** um super admin na central, **When** inicia uma sessão de suporte num tenant, **Then** entra no subdomínio do tenant com os mesmos poderes de um admin do tenant (ver tudo e configurar, editar, ligar e desligar), sem precisar de conta nele; cada ação é registrada na auditoria do tenant como "Suporte da plataforma" com o nome do super admin, e o admin do tenant a vê.
6. **Given** uma instalação nova, **When** ela sobe pela primeira vez, **Then** o primeiro super admin é criado a partir do e-mail definido na instalação, e só ele pode cadastrar os demais super admins.

---

### User Story 3 - Limites globais e planos por tenant (Priority: P2)

O super admin define, para cada tenant, limites **globais** (somando todos os ambientes do tenant): memória, CPU, disco, número máximo de ambientes **ligados** ao mesmo tempo e número máximo de ambientes **criados**. Os limites podem vir de um **plano** (catálogo gerenciado pelo super admin) e ser ajustados por tenant. Quando um limite é atingido, novas ligações ou criações são recusadas com uma mensagem clara; o admin do tenant vê o consumo e os limites (somente leitura).

**Why this priority**: protege o servidor compartilhado e é a base da cobrança; vem depois do cadastro porque só faz sentido com tenants existentes.

**Independent Test**: definir para um tenant máximo de 2 ambientes ligados; ligar 2 e tentar o 3º (recusado, com a mensagem do limite); desligar um e ligar de novo (aceito). Repetir para ambientes criados, memória, CPU e disco.

**Acceptance Scenarios**:

1. **Given** um tenant com limite de 2 ambientes ligados e 2 já ligados, **When** uma pessoa tenta ligar o 3º, **Then** a ação é recusada, nada é iniciado e a mensagem diz qual limite foi atingido.
2. **Given** um tenant com limite de ambientes criados atingido, **When** alguém cria um app, **Then** a criação é recusada com a explicação do limite.
3. **Given** limites de memória, CPU e disco por tenant, **When** a soma dos recursos pedidos pelos ambientes ligados passaria do limite, **Then** a ligação é recusada, mesmo que o limite individual da receita permita.
4. **Given** um tenant que já está acima de um novo limite (o super admin o reduziu), **When** a mudança é salva, **Then** nada é desligado à força; o excesso só impede novas ligações e criações, e o painel mostra o tenant como "acima do limite".
5. **Given** o admin de um tenant, **When** abre a página de consumo, **Then** vê o uso atual e os limites, sem poder alterá-los.
6. **Given** a soma dos limites de todos os tenants maior que a capacidade do servidor, **When** o super admin salva um limite, **Then** a central avisa do excesso de alocação, sem impedir o salvamento.

---

### User Story 4 - Tela de operação global (Priority: P2)

Na central, o super admin tem uma tela de operação que lista os ambientes de **todos** os tenants (tenant, app, estado, memória, CPU e disco de cada um) e mostra a situação do **servidor** (memória, CPU e disco totais e em uso). O card do servidor deixa de existir na operação do tenant, que passa a mostrar só os ambientes dele.

**Why this priority**: o super admin precisa enxergar o consumo real para operar o servidor compartilhado; é o que sustenta os limites da US3.

**Independent Test**: com ambientes ligados em dois tenants, abrir a tela na central e ver todos, filtrar por tenant e ordenar por consumo; abrir a operação de um tenant e confirmar que só os ambientes dele aparecem, sem o card do servidor.

**Acceptance Scenarios**:

1. **Given** ambientes ligados em vários tenants, **When** o super admin abre a operação global, **Then** vê a lista com tenant, app, estado e consumo de memória, CPU e disco de cada ambiente, e o resumo do servidor.
2. **Given** a lista global, **When** o super admin filtra por tenant ou ordena por memória, CPU ou disco, **Then** a lista reflete o filtro e a ordem.
3. **Given** o admin de um tenant, **When** abre a operação do tenant, **Then** vê só os ambientes do próprio tenant e não vê o card do servidor.
4. **Given** o consumo do servidor acima de um limiar de alerta, **When** o super admin abre a central, **Then** vê o alerta (não aparece para os admins dos tenants).

---

### User Story 5 - Fila global de processos (Priority: P2)

A fila dos processos pesados (provisionar, ligar, desligar, excluir) passa a ser **única e global**, compartilhada por todos os tenants, com ordem justa: um tenant com muitos pedidos não faz os demais esperarem sem fim. O card de filas sai da operação do tenant e passa a ficar só na central. O usuário do tenant continua vendo a posição do próprio pedido na tela da ação que ele pediu.

**Why this priority**: com vários tenants usando o mesmo servidor, uma fila por tenant não protegeria a capacidade total.

**Independent Test**: enfileirar muitos pedidos em um tenant e poucos em outro; confirmar que os pedidos do segundo são atendidos sem esperar a fila inteira do primeiro, e que a central mostra a fila com o tenant de cada pedido.

**Acceptance Scenarios**:

1. **Given** pedidos de vários tenants, **When** a fila está cheia, **Then** a central lista os pedidos com tenant, tipo, estado e posição, e os limites de execução simultânea por tipo.
2. **Given** um tenant com 20 pedidos na fila e outro com 1, **When** a capacidade libera, **Then** o pedido do segundo tenant é atendido antes de esgotar os 20 do primeiro.
3. **Given** o admin de um tenant, **When** abre a operação do tenant, **Then** não existe o card de filas; ao pedir uma ação, ele vê a posição do próprio pedido.
4. **Given** um tenant suspenso, **When** ele tem pedidos na fila, **Then** os pedidos pendentes são cancelados.

---

### User Story 6 - Dados segregados por tenant (Priority: P2)

Os dados de cada tenant ficam separados dos demais, de modo que um tenant possa ser salvo, exportado, restaurado e removido sozinho, sem tocar nos outros, e que nenhum acesso de um tenant consiga ler dados de outro. Os dados da plataforma (tenants, super admins, planos, fila global, consumo agregado) ficam em separado dos dados dos tenants.

**Why this priority**: sustenta a promessa de isolamento para clientes e a operação de backup e de saída de um cliente.

**Independent Test**: criar dados em dois tenants, fazer o backup de um só, apagar o outro e confirmar que o primeiro segue íntegro; restaurar o backup em outro ambiente e verificar que só os dados daquele tenant vieram.

**Acceptance Scenarios**:

1. **Given** dois tenants com dados, **When** o super admin exporta ou faz o backup de um, **Then** o resultado contém apenas os dados daquele tenant.
2. **Given** um tenant removido pelo super admin (com confirmação e após o prazo de retenção), **When** a remoção termina, **Then** os dados dele somem e os dos demais tenants seguem intactos.
3. **Given** uma requisição no contexto do tenant A, **When** ela tenta ler ou alterar um dado do tenant B por qualquer caminho (identificador, link direto), **Then** o resultado é "não encontrado" e a tentativa é registrada.
4. **Given** uma atualização do Averitor com mudança de estrutura de dados, **When** ela é aplicada, **Then** todos os tenants são atualizados, e a falha em um não impede os demais de funcionarem.

---

### User Story 7 - Proxy de IA geral: medição por app, chaves protegidas e cota (Priority: P2)

Todo uso de IA dos ambientes passa por um **proxy de IA da plataforma**, seja o modelo fornecido pela plataforma, seja uma chave própria do tenant (BYOK). O ambiente nunca recebe a chave real: recebe apenas uma credencial própria, que identifica o tenant, o app e a pessoa. Com isso, o consumo de **toda** IA é medido e relatado por app, pessoa e tenant. O super admin pode, opcionalmente, fornecer um modelo da plataforma aos tenants, com cota conforme o plano; ao atingir o limite, o uso é bloqueado e o admin do tenant é avisado antes. As chaves próprias do tenant são medidas e relatadas, mas não sofrem a cota do plano (o admin do tenant pode definir os próprios alertas e tetos).

**Why this priority**: hoje não há como saber quanto cada app gasta de IA e a chave real fica dentro do ambiente, ao alcance de uma pessoa leiga e da própria IA; sem o ponto único, nem a gestão de custo nem a proteção da chave são possíveis.

**Independent Test**: com dois apps usando chaves diferentes (uma da plataforma e uma própria), gerar uso de IA em cada um e confirmar que o relatório mostra o consumo separado por app, que a chave real não aparece em nenhum arquivo, variável ou tráfego do ambiente e que, ao passar da cota do modelo da plataforma, as chamadas são bloqueadas.

**Acceptance Scenarios**:

1. **Given** um ambiente que usa IA, **When** o agente chama o modelo, **Then** a chamada passa pelo proxy, e a chave real do provedor não existe em nenhum lugar acessível ao ambiente (arquivos, variáveis, configuração do agente).
2. **Given** apps com chaves diferentes (da plataforma e própria), **When** consomem IA, **Then** o relatório mostra, por app e por pessoa, entrada, saída, custo estimado e modelo, sem distinguir a origem da chave no formato do relatório.
3. **Given** um modelo de IA da plataforma cadastrado pelo super admin, **When** ele o libera para um tenant, **Then** o admin do tenant o vê como uma chave disponível, sem ver o segredo, e pode escolhê-lo nas receitas.
4. **Given** a cota mensal do plano e um tenant usando o modelo da plataforma, **When** o consumo chega a 80%, **Then** o admin do tenant e o super admin são avisados; **When** chega a 100%, **Then** novas chamadas são recusadas com uma mensagem clara até o próximo ciclo ou até o super admin ampliar a cota.
5. **Given** um tenant com chave própria, **When** ele usa a IA, **Then** o consumo é medido e aparece nos relatórios, mas a cota do plano da plataforma não é aplicada.
6. **Given** o admin do tenant, **When** define um alerta ou teto mensal de custo para uma chave própria, por app ou no total, **Then** o aviso ou o bloqueio acontece ao atingi-lo.
7. **Given** o modelo da plataforma, **When** o super admin o revoga de um tenant, **Then** os apps que o usavam deixam de funcionar com ele e o admin do tenant é avisado para escolher outra chave.
8. **Given** o proxy indisponível, **When** o agente tenta usar a IA, **Then** recebe uma mensagem clara de indisponibilidade, e o trabalho do usuário (código, arquivos) não se perde.

---

### Edge Cases

- Subdomínio inválido (caracteres, tamanho), reservado (como `www`, `admin`, o da central) ou já usado: recusado com explicação; subdomínio de um tenant removido só fica livre depois de um prazo.
- Convite expirado, já usado ou revogado: o link mostra uma página neutra, e o super admin gera outro pela central.
- Renomear para um subdomínio livre mas usado por outro tenant há pouco tempo (dentro do prazo de reserva): recusado com explicação.
- Pessoas que usam o endereço antigo depois do prazo de redirecionamento: veem a página neutra de endereço desconhecido.
- Login do tenant que ainda aponta ao endereço antigo depois da renomeação: o login falha com mensagem clara ao admin do tenant (o endereço de retorno precisa ser atualizado), sem expor dados.
- Remover o último super admin, ou o último admin de um tenant: recusado.
- Ambiente encerrado no limite rígido de 98%: o editor mostra o aviso, o trabalho salvo é preservado e o admin do tenant recebe o alerta; religar sem aumentar o limite pode repetir o encerramento.
- Limite reduzido abaixo do uso atual: nada é desligado; só bloqueia novos pedidos (cenário 4 da US3).
- Dois pedidos simultâneos do mesmo tenant disputando o último espaço do limite: só um é aceito, sem ultrapassar o limite.
- Tenant suspenso com ambientes ligados e apps publicados: tudo é parado em ordem; nada é apagado (publicações, repositórios e dados permanecem). Se o destino de publicação estiver fora do ar na suspensão, o acesso aos apps é bloqueado mesmo assim e a parada é repetida até confirmar.
- Cota de IA esgotada no meio de uma sessão: a sessão recebe uma mensagem clara e o trabalho do usuário não se perde.
- Falta de espaço ou de memória no servidor mesmo com limites do tenant respeitados: o pedido é recusado com mensagem de capacidade e a central alerta o super admin (FR-020c); nada fica esperando e nada já ligado é desligado.
- Tenant sem plano: usa os limites padrão da instalação.
- Falha ao atualizar a estrutura de dados de um tenant: o tenant fica indisponível com aviso à central; os demais seguem normais.
- Super admin em sessão de suporte num tenant suspenso: pode entrar para diagnosticar e configurar, mas ligar ambientes e apps continua bloqueado enquanto o tenant estiver suspenso.
- Sessão de suporte esquecida aberta: expira sozinha por inatividade e por tempo máximo, e o super admin precisa iniciá-la de novo pela central.

## Requirements *(mandatory)*

### Functional Requirements

**Central e super admins**

- **FR-001**: O sistema MUST oferecer uma central de administração, acessível somente no domínio principal da instalação (o configurado na subida do contêiner) e somente por super admins.
- **FR-002**: O sistema MUST ter o perfil **super admin**, separado dos perfis de tenant; o primeiro é criado na instalação a partir de um e-mail informado nela, e os demais só são cadastrados por super admins.
- **FR-002a**: O login na central MUST usar um provedor de login próprio da central, cadastrado na instalação e independente dos provedores dos tenants; a conta de um tenant MUST NOT dar acesso à central, mesmo com o mesmo e-mail.
- **FR-003**: Admins e usuários de tenants MUST NOT acessar a central nem descobrir, por ela, a existência de outros tenants.
- **FR-003a**: O super admin MUST poder iniciar, pela central, uma **sessão de suporte** em qualquer tenant, com os mesmos poderes de um admin do tenant (ver pessoas, apps, código, conversas e consumo; configurar, editar, ligar e desligar), sem ser membro do tenant. A sessão MUST valer só no subdomínio daquele tenant, expirar por inatividade e por tempo máximo configuráveis, e poder ser encerrada pelo super admin ou pela central.
- **FR-003b**: Toda ação feita em sessão de suporte MUST ser registrada na auditoria do **tenant**, identificada como "Suporte da plataforma" com o nome do super admin, e MUST ficar visível ao admin do tenant; MUST ser registrada também na auditoria da central. A sessão de suporte MUST NOT alterar os limites, o plano nem o estado do tenant (isso é só da central) e MUST NOT apagar registros de auditoria.
- **FR-004**: O sistema MUST registrar na auditoria da central toda ação de super admin (criação, edição, suspensão, remoção de tenants; mudanças de limites, planos e IA), com quem fez, quando e o que mudou.

**Cadastro e ciclo de vida dos tenants**

- **FR-005**: O super admin MUST poder criar, editar, suspender, reativar e remover tenants. Dados mínimos: nome, identificador do subdomínio e dados da empresa (por exemplo, razão social, documento, contato, observações).
- **FR-006**: O super admin MUST poder definir e alterar os administradores de cada tenant (um ou mais), e o tenant MUST ter ao menos um admin.
- **FR-006a**: Enquanto o tenant não tiver provedor de login ativo, o primeiro acesso de um admin MUST ser feito por um link de convite de uso único e com validade (padrão: 72 horas), gerado na central para o e-mail do admin; o link abre uma sessão restrita ao cadastro do login do tenant e MUST deixar de valer ao ser usado, ao expirar, ao ser reenviado ou quando o login do tenant ficar ativo. O super admin MUST poder reenviar e revogar convites.
- **FR-007**: A suspensão MUST parar os ambientes de edição ligados e os apps publicados do tenant, cancelar os pedidos pendentes na fila, bloquear qualquer ação no portal do tenant e preservar os dados; quem tiver conta no tenant e entrar MUST ver apenas a mensagem "Ambiente suspenso" na página inicial. A reativação MUST restaurar o acesso e permitir religar apps e ambientes.
- **FR-007a**: Um app publicado de um tenant suspenso MUST ficar indisponível aos seus usuários finais (que veem uma página "aplicativo indisponível"), inclusive os públicos.
- **FR-008**: A remoção MUST exigir confirmação explícita e respeitar um prazo de retenção configurável antes de apagar os dados de forma definitiva.
- **FR-009**: A organização única das instalações existentes MUST virar o primeiro tenant na atualização, sem perda de dados nem de configuração.

**Subdomínios e roteamento**

- **FR-010**: Cada tenant MUST ter um subdomínio próprio do domínio da instalação, único e validado (formato, tamanho, nomes reservados).
- **FR-010a**: O super admin MUST poder renomear o subdomínio de um tenant a qualquer momento. O endereço antigo MUST redirecionar ao novo por um prazo configurável (padrão: 30 dias), durante o qual fica reservado, e depois MUST deixar de valer e de ser reservado. A renomeação MUST encerrar as sessões do tenant (FR-012) e MUST avisar o admin do tenant de que os endereços de retorno do login dele precisam ser atualizados nos provedores de identidade.
- **FR-011**: Todo acesso a um tenant MUST passar pelo gateway, que o entrega ao tenant do subdomínio; subdomínio desconhecido MUST mostrar uma página neutra, sem dados; em tenant suspenso, quem tem conta MUST ver a mensagem "Ambiente suspenso" (FR-007) e quem não tem MUST ver a página neutra.
- **FR-012**: Sessões MUST ser válidas apenas no subdomínio em que foram criadas (e a da central apenas na central).
- **FR-013**: A marca, o login e as configurações de cada tenant MUST continuar sendo próprios do tenant, e a mesma pessoa pode ter contas independentes em tenants diferentes.

**Limites e planos**

- **FR-014**: O super admin MUST poder definir, por tenant, limites globais: memória total, CPU total, disco total, número máximo de ambientes ligados ao mesmo tempo e número máximo de ambientes criados.
- **FR-015**: Os limites MUST valer para a soma de todos os ambientes do tenant e somar-se (não substituir) aos limites por ambiente da receita; vale sempre o mais restritivo.
- **FR-016**: O sistema MUST recusar, com mensagem clara que diga qual limite foi atingido, ligações e criações que ultrapassem os limites, inclusive em pedidos simultâneos.
- **FR-017**: O super admin MUST poder manter um catálogo de **planos** (conjunto de limites e cota de IA), atribuir um plano a cada tenant e ajustar valores por tenant; sem plano, valem os limites padrão da instalação.
- **FR-018**: Reduzir um limite abaixo do uso atual MUST NOT desligar nada à força; MUST apenas impedir novas ligações e criações e sinalizar o tenant como acima do limite.
- **FR-019**: O admin do tenant MUST ver o consumo atual e os limites do tenant, somente leitura.
- **FR-020**: A central MUST avisar quando a soma dos limites dos tenants superar a capacidade do servidor.

**Limite rígido do ambiente**

- **FR-020a**: Cada ambiente MUST ter um limite rígido de 98% da memória e de 98% do disco que a receita (e os limites do tenant) lhe permitem. Ao atingir o limite, o sistema MUST encerrar o ambiente de forma ordenada (preservando o trabalho já salvo), exibir à pessoa que o editava o aviso "limite de memória (ou disco) atingido" e avisar o admin do tenant.
- **FR-020b**: Um ambiente encerrado por limite rígido MUST NOT religar sozinho; MUST registrar o motivo no histórico e só voltar a ligar por ação de uma pessoa, e uma nova tentativa que o leve de novo ao limite MUST gerar o mesmo aviso.

**Operação global e fila**

- **FR-020c**: Quando a memória ou o disco do servidor passar de um limite de proteção configurável (padrão: 90%), o sistema MUST recusar novas ligações e criações de qualquer tenant com a mensagem "capacidade do servidor atingida, avise o administrador" e MUST alertar o super admin na central; MUST NOT deixar o pedido na fila esperando nem desligar ambientes que já estão ligados por causa disso.
- **FR-021**: A central MUST ter uma tela de operação que lista os ambientes de todos os tenants, com tenant, app, estado e consumo de memória, CPU e disco, com filtro por tenant e ordenação por consumo.
- **FR-022**: A tela MUST mostrar a situação do servidor (memória, CPU e disco totais e em uso) com histórico recente, e a central MUST alertar quando ela passar de limiares configuráveis.
- **FR-023**: A operação do tenant MUST mostrar só os ambientes do próprio tenant e MUST NOT mostrar o card do servidor nem o de filas.
- **FR-024**: A fila de processos pesados MUST ser única e global, com limites de execução simultânea por tipo de processo definidos pela central.
- **FR-025**: A fila MUST atender os tenants de forma justa, de modo que um tenant com muitos pedidos não impeça os demais de serem atendidos em tempo razoável.
- **FR-026**: A central MUST mostrar a fila global (tenant, tipo, estado e posição de cada pedido); o usuário do tenant MUST continuar vendo a posição do próprio pedido.

**Segregação de dados**

- **FR-027**: Os dados de cada tenant MUST ser segregados dos demais e dos dados da plataforma, de modo que um tenant possa ser salvo, exportado, restaurado e removido individualmente.
- **FR-028**: Nenhuma requisição no contexto de um tenant MUST conseguir ler ou alterar dados de outro; tentativas MUST resultar em "não encontrado" e ser registradas.
- **FR-029**: As atualizações de estrutura de dados MUST ser aplicadas a todos os tenants, e a falha em um MUST NOT afetar os demais, sinalizando-o para a central.
- **FR-030**: O sistema MUST manter, em separado dos dados dos tenants, os dados da plataforma: tenants, super admins, planos, fila global, consumo agregado e auditoria da central.

**Proxy de IA, medição e cota**

- **FR-031**: Todo tráfego de IA dos ambientes MUST passar pelo proxy de IA da plataforma, independentemente de a chave ser da plataforma ou do tenant; o ambiente MUST NOT conseguir chamar o provedor de IA diretamente com a chave real.
- **FR-032**: A chave real do provedor MUST NOT ser gravada, exibida nem entregue ao ambiente de edição (arquivos, variáveis, configuração do agente ou tráfego); o ambiente recebe só uma credencial própria, revogável, que identifica tenant, app e pessoa e só vale no proxy.
- **FR-033**: O sistema MUST medir o consumo de toda chamada de IA (entrada, saída, modelo e custo estimado, a partir dos preços cadastrados na chave) e atribuí-lo ao tenant, ao app e à pessoa, inclusive em respostas em fluxo contínuo.
- **FR-034**: O sistema MUST oferecer relatórios de consumo de IA por app, por pessoa, por chave, por modelo e por período, no tenant (somente os dados dele) e na central (todos os tenants), com exportação.
- **FR-035**: O super admin MUST poder cadastrar modelos de IA da plataforma (endereço, modelo, segredo e preços) e liberá-los, opcionalmente, para cada tenant; eles MUST aparecer ao admin do tenant como chaves disponíveis para as receitas, indistinguíveis das chaves próprias no uso.
- **FR-036**: O sistema MUST limitar o uso do modelo da plataforma conforme a cota mensal do plano do tenant: avisar a 80%, bloquear novas chamadas a 100% com mensagem clara, e permitir ao super admin ampliar a cota.
- **FR-037**: Chaves próprias do tenant MUST ser medidas e relatadas, mas MUST NOT sofrer a cota do plano da plataforma; o admin do tenant MUST poder definir alerta e teto mensal de custo por chave, por app ou no total.
- **FR-038**: Revogar um modelo da plataforma de um tenant, ou revogar a credencial de um ambiente, MUST impedir novas chamadas na hora e avisar o admin do tenant.
- **FR-039**: Se o proxy estiver indisponível, o ambiente MUST receber uma mensagem clara de falha de IA, sem perder o trabalho do usuário, e a central MUST alertar.
- **FR-040**: As chamadas de IA que os ambientes já fazem hoje diretamente com a chave real MUST migrar para o proxy, sem exigir que o tenant recadastre as chaves existentes.

### Key Entities

- **Tenant**: a empresa cliente (a atual "organização"). Tem nome, subdomínio, dados da empresa, estado (ativo, suspenso, em remoção), plano, limites, marca e configurações próprias.
- **Super admin**: pessoa que opera a plataforma; existe só na central e não pertence a nenhum tenant.
- **Sessão de suporte**: sessão temporária em que o super admin age num tenant com os poderes de admin do tenant; sempre auditada e visível ao tenant.
- **Admin do tenant**: pessoa com o perfil de administração dentro de um tenant; um tenant tem um ou mais.
- **Plano**: conjunto nomeado de limites (memória, CPU, disco, ambientes ligados e criados) e cota mensal de IA, atribuído a tenants.
- **Limites do tenant**: valores efetivos de um tenant (do plano, com ajustes) e o consumo atual contra eles.
- **Chave de IA**: cadastro de um modelo (endereço, modelo, segredo protegido e preços). Pode ser da plataforma (cadastrada pelo super admin e liberada a tenants) ou própria do tenant.
- **Credencial de IA do ambiente**: credencial revogável entregue ao ambiente no lugar da chave real; identifica tenant, app e pessoa e só vale no proxy de IA.
- **Consumo de IA**: registro de uso por tenant, app, pessoa, chave e modelo, com entrada, saída, custo estimado e ciclo mensal.
- **Teto de IA**: alerta ou limite mensal de custo definido pelo admin do tenant para uma chave, um app ou o total.
- **Pedido de processo**: item da fila global (provisionar, ligar, desligar, excluir), com tenant, tipo, estado e posição.
- **Situação do servidor**: memória, CPU e disco totais e em uso, e seu histórico recente.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Um super admin cria um tenant novo, com administrador e plano, e o administrador entra no subdomínio dele em menos de 5 minutos, sem intervenção técnica manual.
- **SC-002**: Em testes com pelo menos 3 tenants com dados, 0 tentativas de acesso entre tenants (por navegação, link direto ou identificador) retornam dados de outro tenant.
- **SC-003**: 100% das ligações e criações que ultrapassariam um limite do tenant são recusadas com mensagem que identifica o limite, inclusive sob pedidos simultâneos.
- **SC-004**: Um tenant com pouco uso tem seus pedidos atendidos em até o dobro do tempo que teria sozinho no servidor, mesmo com outro tenant mantendo a fila cheia.
- **SC-005**: A tela de operação global lista os ambientes de todos os tenants em até 3 segundos com o porte de referência da constituição (500 apps e 20 ambientes ligados), e a situação do servidor se atualiza em até 1 minuto.
- **SC-006**: O backup, a exportação e a remoção de um tenant não alteram nenhum dado dos demais, verificado em 100% dos testes.
- **SC-007**: Em 100% das chamadas de IA que passam pelo proxy, o consumo é atribuído a um app e a uma pessoa e aparece no relatório em até 5 minutos; a soma dos relatórios difere em no máximo 5% do total faturado pelo provedor, para as chaves da plataforma e do tenant usadas só pelo Averitor, no mesmo período.
- **SC-008**: 0 ocorrências da chave real de IA em arquivos, variáveis, configuração ou tráfego de qualquer ambiente, verificado em 100% dos testes.
- **SC-009**: Após o uso passar de 100% da cota de IA do plano, 0 chamadas adicionais ao modelo da plataforma são aceitas, e o aviso de 80% chega ao admin do tenant antes do bloqueio em 100% dos casos.
- **SC-010**: A atualização de uma instalação existente mantém 100% dos dados, das pessoas e das configurações no primeiro tenant, sem ação manual além de escolher o subdomínio.
- **SC-011**: Um admin de tenant nunca vê o servidor, a fila global ou outros tenants em nenhuma tela do portal do tenant.
- **SC-012**: 100% das ações feitas em sessão de suporte aparecem na auditoria do tenant, com a identificação "Suporte da plataforma", em até 1 minuto, e nenhuma delas consegue alterar limites, plano ou estado do tenant.

## Assumptions

- **Topologia (esclarecida)**: uma instalação do Averitor, em um único servidor, atende vários tenants. Vários servidores (nós) ou réplicas do Averitor compartilhando a base e a fila ficam fora desta entrega; a fila global é por instalação.
- **Domínio e DNS**: o domínio principal é o configurado na instalação; os subdomínios dos tenants dependem de um registro de DNS curinga e de certificado curinga para o domínio, a cargo de quem opera a instalação. O gateway já existente é quem entrega o tráfego do subdomínio ao tenant.
- **Os domínios dos apps publicados** de cada tenant seguem o que já existe (configurados no destino de publicação do tenant) e não mudam nesta entrega.
- **Entrega do convite**: a central gera o link e o mostra ao super admin; o envio por e-mail só ocorre se a instalação tiver envio de e-mail configurado (o Averitor não depende dele para funcionar).
- **Parada dos apps**: depende de o destino de publicação permitir parar e religar um app; os que não permitirem terão o acesso ao app bloqueado na suspensão (FR-007a), e o plano define como cada destino suporta isso.
- **Privacidade e contrato**: como o suporte vê dados do cliente (pessoas, código, conversas), os termos de uso devem informar esse acesso e a auditoria visível ao tenant; endurecer o acesso (por exemplo, só dados agregados ou autorização do cliente) é evolução futura quando o suporte intenso do início acabar.
- **Avisos**: "avisar o admin" (do tenant ou da central) usa o sistema de alertas do portal que já existe; envio por e-mail ou outro canal só se a instalação o tiver configurado.
- **Identidade**: cada tenant mantém o próprio provedor de login e a própria lista de pessoas; a mesma pessoa em dois tenants tem duas contas independentes. Os super admins entram pelo provedor de login próprio da central (FR-002a). Enquanto a central não tiver provedor ativo, o primeiro acesso do primeiro super admin segue o mecanismo de primeiro acesso já existente na instalação (token de bootstrap) e deixa de valer quando o provedor ficar ativo.
- **Perfis**: acrescenta-se o perfil super admin; os perfis de tenant (admin e usuário) permanecem como estão. O super admin acessa o tenant só por sessão de suporte (FR-003a), com os poderes de admin do tenant e auditoria visível ao cliente; limites, plano e estado do tenant continuam exclusivos da central.
- **Limites**: planos e limites por tenant são definidos só pelo super admin; o admin do tenant só consulta. Os limites globais convivem com os limites por ambiente da receita, valendo o mais restritivo.
- **Contagem dos limites**: memória e CPU contam o que cada ambiente ligado reserva pela sua receita (valor determinístico, conferido antes de ligar); o disco conta o uso medido de todos os ambientes do tenant, ligados ou não; ambientes criados contam desde a criação até a exclusão.
- **IA e proxy**: o proxy é geral e obrigatório para todo uso de IA dos ambientes (da plataforma ou BYOK). A cota mensal só vale para o modelo da plataforma e é medida em tokens e em custo estimado a partir dos preços cadastrados; ao esgotar, bloqueia (não cobra excedente automático). Cobrança financeira, faturamento e saldo pré-pago ficam fora desta entrega; esta spec entrega proteção da chave, medição, relatório e limite. O custo é estimativa: depende de o provedor informar o uso, e a conferência com a fatura é feita pelo SC-007.
- **Fora do escopo — saída de rede**: o ambiente de edição mantém saída livre; uma pessoa pode chamar um provedor de IA diretamente com uma chave que ela mesma colou, e esse uso não é medido nem limitado. O relatório cobre apenas as chamadas que passam pelo proxy (as feitas com as chaves cadastradas no Averitor, cuja chave real o ambiente nunca vê).
- **Chaves existentes**: as chaves de IA já cadastradas continuam valendo; passam a ser usadas pelo proxy sem recadastro (FR-040).
- **Armazenamento (a decidir no plano)**: a segregação dos dados por tenant é requisito (FR-027 a FR-030); a forma, por exemplo um arquivo de dados por tenant mais uma base da plataforma, é avaliada na etapa de planejamento, junto com atualização de estrutura, backup e conexões abertas.
- **Retenções**: auditoria da central e métricas seguem os padrões da constituição (auditoria 12 meses; métricas de operação 7 dias); o prazo de retenção de um tenant removido tem um padrão da instalação (sugestão: 30 dias).
- **Dependências**: reutiliza a fila de processos, as métricas de operação e o cadastro de chaves de IA existentes; amplia o princípio VII da constituição (será necessária uma emenda para incluir o perfil super admin).
