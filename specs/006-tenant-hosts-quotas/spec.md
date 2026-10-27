# Feature Specification: Servidor por tenant, cotas e operação na central

**Feature Branch**: `006-tenant-hosts-quotas`

**Created**: 2026-10-27

**Status**: Draft

**Input**: User description: "Sobre a central: (1) no cadastro de servidores eu só informo a URL; como fica a proteção do servidor, fica aberto? (2) Não faz sentido passar um ambiente ou outro para um servidor; o que faz sentido é o tenant inteiro, com seus ambientes. Eu seleciono o servidor na hora de criar o tenant e depois posso mover. (3) Na listagem de tenants, coloque um medidor de memória, CPU e disco da soma de todos os ambientes do tenant. (4) Transforme o menu superior da central em um menu na lateral esquerda, no mesmo formato e layout dos tenants. (5) Não encontrei a função de cota de memória e CPU do tenant. (6) Se a instalação é multi-tenant, a operação do tenant não deve mais mostrar o card Servidor, só o de ambientes com a cota disponível. (7) Crie uma tela de operação na central para mostrar o consumo dos tenants e dos ambientes individuais, e mostre o card de Servidor na central se for multi-tenant."

## Contexto

A central (multi-tenant) já cadastra **servidores de ambientes** (spec 005) e já tem tenants com seus ambientes (spec 004). Três lacunas apareceram ao operar a central de verdade, depois de migrar três instalações para ela:

1. **A colocação é por ambiente, e o super admin pensa por tenant.** Hoje cada ambiente vai sozinho para o servidor com mais folga, e o único jeito de mover algo é ambiente por ambiente. Quem opera a central quer decidir **em que servidor um cliente (tenant) vive** e, se precisar, mudar o tenant inteiro de servidor.
2. **Não há cota por tenant.** Os limites globais de memória, CPU e disco por tenant estão especificados na spec 004 (US3) mas nunca foram construídos; sem eles, um tenant pode consumir o servidor inteiro e a operação não tem como enxergar quem consome o quê.
3. **A central não tem tela de operação, e a operação do tenant ainda mostra o servidor.** O consumo por tenant e por ambiente, e a situação dos servidores, só existem na operação de cada tenant (que não deveria mostrar o servidor compartilhado). A tela de operação global também está especificada na 004 (US4) e não foi construída.

Esta funcionalidade fecha essas lacunas, reaproveitando o que a 004 e a 005 já especificaram, e acrescenta o menu lateral da central e a proteção do agente por origem.

Fora do escopo desta versão (e por quê):
- **Fila global e justa de processos pesados** (004, US5): é outro assunto; a fila continua como hoje.
- **Cota de IA por tenant e cobrança** (004, US7): continuam previstas na 004.
- **Planos reutilizáveis de cota** (catálogo de conjuntos de limites atribuídos a vários tenants): ficam para quando houver cobrança; esta versão define a cota direto em cada tenant.
- **Limite rígido de 98% por ambiente** (004, FR-020a e FR-020b, o "vigia"): continua previsto na 004; esta versão só recusa ligar e criar acima da cota, sem desligar nada à força.
- **Mover um ambiente avulso entre servidores em instalações multi-tenant**: deixa de ser oferecido; o tenant é a unidade. Em instalações standalone, a colocação por ambiente da 005 continua como está.
- **Várias centrais, alta disponibilidade e provisionar servidores sozinho**: seguem fora, como na 005.

## Clarifications

### Session 2026-10-27

- Q: Depois de mover um tenant, os ambientes que estavam ligados devem ser religados sozinhos? → A: Não. Ficam desligados e cada pessoa abre de novo o que precisar; nada é ligado por conta da movimentação.
- Q: A cota de CPU conta o limite reservado pelos ambientes ligados ou o uso real do instante? → A: O limite reservado pelos ambientes ligados; o uso real só aparece nos medidores e na Operação, nunca decide uma recusa.
- Q: As regras "permitir" e "exclusivo" por tenant da 005 continuam no multi-tenant? → A: Não. O servidor do tenant as substitui; um servidor dedicado a um cliente é aquele em que só esse tenant vive. As regras e a tela delas saem do multi-tenant (os dados antigos são ignorados) e continuam só no standalone, se existirem lá.
- Q: Os planos reutilizáveis de cota entram agora? → A: Não. Ficam fora desta versão; a cota é definida diretamente em cada tenant.
- Q: A restrição do agente às origens autorizadas é opcional ou obrigatória? → A: Opcional e desligada por padrão (não derruba servidores já cadastrados); a tela de cadastro recomenda ligá-la e mostra o valor pronto, e o teste de conexão explica a causa quando a origem estiver errada.

### Session 2026-10-27 (segunda rodada)

- Q: Num servidor "esvaziando", os tenants que já vivem nele continuam criando e ligando ambientes? → A: Sim. Esvaziar só impede novos tenants e movimentações de tenants para esse servidor; quem já está nele segue normal até ser movido.
- Q: Quantos tenants podem ser movidos ao mesmo tempo? → A: Um por vez em toda a central; os demais pedidos esperam na fila, com a posição visível.
- Q: Com que frequência a Operação da central se atualiza e qual histórico ela mostra? → A: Atualiza a cada 30 segundos (o ritmo da coleta atual) e mostra as últimas 24 horas de memória e disco de cada servidor.
- Q: O que acontece se pedirem para suspender ou remover um tenant enquanto ele é movido? → A: É recusado, com mensagem clara, enquanto a movimentação estiver copiando ou esperando na fila; vale depois que ela terminar ou for cancelada.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - O tenant vive em um servidor escolhido (Priority: P1)

Ao criar um tenant, o super admin escolhe em qual servidor ele vai viver. Todos os ambientes do tenant, os de hoje e os futuros, rodam nesse servidor. Se precisar, o super admin move o tenant inteiro para outro servidor; o sistema cuida de todos os ambientes dele de uma vez, sem perder trabalho. As pessoas do tenant não sabem em que servidor estão.

**Why this priority**: é a decisão de operação mais importante da central (onde cada cliente vive, quanto cada servidor aguenta) e a base para a cota e para os medidores por servidor. Sem ela, a colocação continua automática por ambiente e imprevisível para quem opera.

**Independent Test**: com dois servidores ativos, criar um tenant escolhendo o segundo, criar e ligar dois apps e ver os dois rodando nele. Depois mover o tenant para o primeiro e ver todos os ambientes (e o código, os arquivos e os backups) no destino, e o tenant funcionando.

**Acceptance Scenarios**:

1. **Given** dois ou mais servidores ativos, **When** o super admin cria um tenant, **Then** o formulário pede o servidor do tenant (com o de maior folga já sugerido) e o tenant é criado vinculado a ele.
2. **Given** só o servidor local (nenhum servidor remoto cadastrado), **When** o super admin cria um tenant, **Then** o formulário não pergunta o servidor e o comportamento é o de hoje.
3. **Given** um tenant vinculado a um servidor, **When** alguém liga um ambiente dele, **Then** o ambiente roda nesse servidor, nunca em outro, mesmo que outro tenha mais folga.
4. **Given** um servidor sem capacidade para ligar mais um ambiente do tenant, **When** alguém tenta ligar, **Then** a ação é recusada com a mensagem de capacidade, o super admin é alertado e nada é colocado em outro servidor.
5. **Given** um tenant com ambientes ligados, **When** o super admin pede para movê-lo, **Then** o sistema confere o espaço em disco do destino para o tenant inteiro e mostra o resumo (quantos ambientes, quanto de disco, quais estão ligados) antes de pedir a confirmação.
6. **Given** a movimentação confirmada, **When** ela roda, **Then** os ambientes ligados são desligados de forma ordenada (preservando o que foi salvo), o tenant fica em manutenção (ninguém liga nem cria ambientes, e quem tenta vê uma mensagem clara), cada pasta é copiada e conferida, e só no fim, com tudo conferido, o tenant passa ao novo servidor; ao terminar, todos os ambientes ficam desligados e voltam a ligar sob demanda, quando alguém os abrir.
7. **Given** uma falha ou o cancelamento no meio da movimentação, **When** ela termina, **Then** o tenant continua no servidor de origem com todos os ambientes intactos e volta a funcionar normalmente; nada do destino é considerado.
8. **Given** a movimentação concluída, **When** o super admin confirma a limpeza, **Then** as cópias antigas (pastas e backups) saem do servidor de origem; sem a confirmação elas permanecem.
9. **Given** o servidor de um tenant declarado perdido, **When** o super admin o atribui a outro servidor, **Then** os ambientes são recriados vazios a partir do Git no novo servidor, como já ocorre na 005.

---

### User Story 2 - Cota de memória, CPU e disco por tenant (Priority: P1)

O super admin define, na página de cada tenant, os limites **globais** dele: memória total, CPU total, disco total, número máximo de ambientes ligados ao mesmo tempo e número máximo de ambientes criados. Cada limite pode ficar sem valor (sem limite). Quando um limite seria ultrapassado, ligar ou criar é recusado com uma mensagem que diz qual limite foi atingido.

**Why this priority**: protege o servidor compartilhado, é o que torna possível vender capacidade por cliente e é pré-requisito do medidor por tenant, do card de cota na operação do tenant e da tela de consumo da central.

**Independent Test**: definir para um tenant máximo de 2 ambientes ligados; ligar 2 e tentar o 3º (recusado, com a mensagem do limite); desligar um e ligar de novo (aceito). Repetir para ambientes criados, memória, CPU e disco.

**Acceptance Scenarios**:

1. **Given** um tenant com limite de 2 ambientes ligados e 2 já ligados, **When** uma pessoa tenta ligar o 3º, **Then** a ação é recusada, nada é iniciado e a mensagem diz o limite, o uso atual e o máximo.
2. **Given** um tenant com o limite de ambientes criados atingido, **When** alguém cria um app, **Then** a criação é recusada com a explicação do limite.
3. **Given** limites de memória, CPU e disco do tenant, **When** a soma do que os ambientes ligados reservam passaria do limite (ou, no caso do disco, o que as pastas ocupam já atingiu o limite), **Then** a ligação é recusada, mesmo que o limite individual do ambiente permita.
4. **Given** pedidos simultâneos de ligação que juntos passariam do limite, **When** são processados, **Then** só os que cabem são aceitos e os demais são recusados; o limite nunca é ultrapassado.
5. **Given** um tenant já acima de um limite recém-reduzido, **When** o super admin salva, **Then** nada é desligado à força; o excesso só impede novas ligações e criações e o tenant aparece "acima do limite".
6. **Given** o consumo de um tenant chegando a 80% e depois a 100% de um limite, **When** a faixa muda, **Then** o admin do tenant e o super admin recebem um alerta por faixa, sem repetir enquanto a faixa não mudar.
7. **Given** a soma das cotas dos tenants de um servidor maior que a capacidade dele, **When** o super admin salva uma cota, **Then** a central avisa da sobrealocação desse servidor, sem impedir o salvamento.
8. **Given** um tenant sem nenhum limite definido, **When** os ambientes ligam, **Then** só valem os limites do ambiente e a trava de segurança do servidor, como hoje.

---

### User Story 3 - Tela de operação da central (Priority: P2)

A central ganha uma tela **Operação**. No topo, um card por servidor (memória, CPU e disco: total, em uso e reservado; ambientes ligados). Abaixo, a lista dos **tenants** com o consumo de cada um (e quanto isso é da cota) e, ao abrir um tenant, seus **ambientes individuais** com app, estado, servidor, memória, CPU e disco. O super admin filtra, ordena por consumo e, em um caso de suporte, desliga um ambiente informando o motivo.

**Why this priority**: o super admin precisa enxergar quem consome o quê para operar um servidor compartilhado e para decidir cotas e movimentações; é o que sustenta as US1 e US2.

**Independent Test**: com ambientes ligados em dois tenants em servidores diferentes, abrir a tela, ver um card por servidor e os dois tenants com o consumo, abrir um tenant e ver os ambientes, ordenar por memória e desligar um ambiente com motivo.

**Acceptance Scenarios**:

1. **Given** ambientes ligados em vários tenants e servidores, **When** o super admin abre Operação, **Then** vê um card por servidor e a lista de tenants com memória, CPU e disco de cada um.
2. **Given** a lista de tenants, **When** ele abre um tenant, **Then** vê os ambientes dele com app, estado, servidor e consumo individual.
3. **Given** a lista, **When** filtra por tenant ou por servidor e ordena por memória, CPU ou disco, **Then** a lista reflete o filtro e a ordem.
4. **Given** um ambiente consumindo demais, **When** o super admin o desliga informando o motivo, **Then** ele é desligado de forma ordenada, o admin do tenant recebe o alerta com o motivo e a ação aparece na auditoria da central e na do tenant.
5. **Given** o consumo de um servidor acima do limiar de proteção, **When** o super admin abre a central, **Then** vê o alerta; os admins dos tenants não o veem.
6. **Given** uma instalação standalone, **When** o administrador abre a operação, **Then** continua vendo o card do servidor e a lista de ambientes como hoje.

---

### User Story 4 - Medidores de consumo na lista de tenants (Priority: P2)

Na listagem de tenants da central, cada tenant mostra medidores de **memória, CPU e disco** que somam todos os ambientes dele, junto do número de ambientes ligados e criados, e do servidor onde vive. Quando há cota, o medidor mostra a proporção dela, e muda de cor perto do limite.

**Why this priority**: dá ao super admin a visão de qual cliente está pesado sem abrir um por um; depende dos dados da US2 mas entrega valor mesmo sem cota (mostrando o valor).

**Independent Test**: com três tenants de consumos diferentes, abrir a lista e conferir que cada linha mostra a soma correta dos ambientes dele e que o tenant com cota mostra a proporção.

**Acceptance Scenarios**:

1. **Given** a lista de tenants, **When** abre, **Then** cada linha mostra memória, CPU e disco somados dos ambientes do tenant, os ambientes ligados e criados e o servidor.
2. **Given** um tenant com cota, **When** o consumo passa de 80% e de 100% de um limite, **Then** o medidor muda de cor e o estado "acima do limite" aparece com texto, não só com cor.
3. **Given** um tenant sem cota, **When** a linha é mostrada, **Then** o medidor traz o valor consumido e "sem limite", sem barra enganosa.
4. **Given** dezenas de tenants, **When** a lista abre, **Then** os medidores aparecem sem que a tela fique lenta.

---

### User Story 5 - A operação do tenant mostra a cota, não o servidor (Priority: P2)

Em instalações multi-tenant, a tela de operação do admin do tenant mostra só os ambientes dele e um card com a **cota disponível** (quanto de memória, CPU, disco e de ambientes ligados e criados ele usa e quanto ainda cabe). O card do servidor deixa de aparecer: o servidor é assunto da central.

**Why this priority**: o servidor é compartilhado e não deve ser exposto a um cliente; mostrar a cota dá ao admin do tenant o que ele realmente precisa saber. Depende da US2.

**Independent Test**: logar como admin de um tenant com cota e abrir Operação: ver os ambientes e o card de cota (sem o card de servidor). Repetir num standalone e ver o card do servidor como hoje.

**Acceptance Scenarios**:

1. **Given** o admin de um tenant com cota, **When** abre Operação, **Then** vê só os ambientes do tenant e o card de cota com usado, limite e disponível de cada item.
2. **Given** um tenant sem cota, **When** abre Operação, **Then** o card diz que não há limite definido e mostra o consumo.
3. **Given** uma instalação multi-tenant, **When** qualquer admin de tenant abre Operação, **Then** nenhum card de servidor, nome de servidor ou dado do servidor compartilhado aparece.
4. **Given** uma instalação standalone, **When** o administrador abre Operação, **Then** vê o card do servidor como hoje.

---

### User Story 6 - Menu lateral na central (Priority: P2)

O menu superior da central vira um **menu lateral esquerdo**, no mesmo padrão visual e de comportamento do menu dos tenants: marca no topo, itens com ícone, seções, item atual destacado, e embaixo a pessoa logada, o idioma e o botão de sair; em telas estreitas o menu desliza.

**Why this priority**: a central ganha várias telas (Operação, Servidores...) e o menu superior não comporta; a consistência com os tenants reduz o aprendizado. É visual e não depende das outras.

**Independent Test**: abrir a central em tela larga e estreita, navegar por todas as seções só com o teclado e conferir o mesmo padrão visual do menu dos tenants, nos temas claro e escuro.

**Acceptance Scenarios**:

1. **Given** a central em tela larga, **When** abre, **Then** o menu lateral fixo mostra as seções (Tenants, Operação, Servidores, Super admins, Auditoria, Login) com o item atual destacado.
2. **Given** a central em tela estreita, **When** a pessoa abre o menu, **Then** ele desliza sobre o conteúdo e fecha ao escolher um item.
3. **Given** o teclado, **When** navega, **Then** todos os itens são alcançáveis, o foco é visível e o item atual é anunciado.
4. **Given** os temas claro e escuro, **When** a central é aberta, **Then** o menu usa as mesmas cores e espaçamentos do menu dos tenants.

---

### User Story 7 - O agente do servidor só aceita a central (Priority: P3)

Ao cadastrar um servidor, o super admin pode indicar de quais origens (endereço ou faixa de endereços da central) o agente aceita pedidos. Pedidos de qualquer outra origem são recusados antes mesmo de conferir o token. A tela de cadastro mostra o valor pronto para configurar no servidor.

**Why this priority**: o token já protege o agente, mas quem vazar o token controla os ambientes daquele servidor de qualquer lugar; restringir a origem remove esse risco sem depender de configurar o proxy do servidor. É uma defesa em profundidade, por isso P3.

**Independent Test**: configurar o agente com a origem da central e ver o teste de conexão passar; chamar o agente de outra origem com o token certo e ver a recusa.

**Acceptance Scenarios**:

1. **Given** um agente com origens autorizadas, **When** um pedido chega de outra origem, **Then** é recusado sem revelar se o token estava certo.
2. **Given** o agente com a origem da central autorizada, **When** o super admin usa "Testar conexão", **Then** o teste passa.
3. **Given** o agente com a origem da central **não** autorizada por engano, **When** o super admin testa, **Then** a mensagem diz que a origem não é autorizada, em vez de "token inválido".
4. **Given** um agente sem origens definidas, **When** a central o chama, **Then** continua funcionando como hoje (a restrição é opcional), e a tela recomenda definir.

---

### Edge Cases

- **Tenant com ambientes em mais de um servidor** (de antes desta versão): o servidor inicial do tenant é onde está a maioria dos ambientes; os que estão em outro servidor continuam onde estão, aparecem marcados "fora do servidor do tenant" e são juntados pela movimentação do tenant, que copia cada um a partir de onde está.
- **Servidor do tenant indisponível ou perdido**: vale a 005 (indisponível, perdido, recriar); o tenant não é atribuído a outro servidor sozinho. Ao declarar perdido, o super admin precisa atribuir o tenant a outro servidor para recriar.
- **Mover um tenant sem nenhum ambiente**: só troca o servidor do tenant, sem cópia.
- **Suspender ou remover o tenant durante a movimentação**: recusado até ela terminar ou ser cancelada.
- **Pedir a movimentação de um segundo tenant enquanto outra está em andamento**: o pedido entra na fila e o resumo mostra a posição; ele só começa quando a anterior termina.
- **Mover um tenant com muitos ambientes grandes**: a cópia roda em segundo plano, com progresso por ambiente e total, e pode ser cancelada; uma cópia interrompida recomeça do zero, como na 005.
- **Destino sem espaço para o tenant inteiro**: recusado antes de começar, com o resumo do que falta.
- **Pessoa tenta abrir um ambiente durante a movimentação do tenant**: vê "o tenant está em manutenção", sem erro técnico; nada é ligado.
- **Servidor removido ou esvaziado com tenants vinculados**: não pode ser removido enquanto for o servidor de algum tenant; esvaziar impede novos tenants e movimentações para ele, mas não move ninguém sozinho nem restringe os tenants que já vivem nele.
- **Cota menor que o que um único ambiente reserva**: o ambiente não liga e a mensagem explica que a cota é menor que a necessidade do ambiente.
- **Alteração da cota durante pedidos em andamento**: pedidos já aceitos concluem; os próximos usam a cota nova.
- **Consumo ainda não medido** (ambiente recém-ligado, servidor recém-reiniciado): mostra "medindo" em vez de zero.
- **Sem nenhum servidor remoto**: a central, os medidores e a cota funcionam; o servidor do tenant é sempre o local e não é perguntado.
- **Origem não autorizada configurada errada no agente**: o servidor fica indisponível para a central com a causa explicada; corrigir a origem no servidor resolve.

## Requirements *(mandatory)*

### Functional Requirements

**Servidor do tenant**

- **FR-001**: Em instalações multi-tenant com mais de um servidor ativo, o formulário de criação de tenant MUST pedir o servidor do tenant, sugerindo o de maior folga; com só o servidor local, MUST NOT perguntar.
- **FR-002**: Todos os ambientes de um tenant, existentes e futuros, MUST rodar no servidor do tenant; o sistema MUST NOT colocar um ambiente do tenant em outro servidor por conta própria.
- **FR-003**: Se o servidor do tenant não tiver capacidade (trava de segurança da 005) para ligar um ambiente, o sistema MUST recusar com a mensagem de capacidade e alertar o super admin, sem usar outro servidor.
- **FR-004**: O super admin MUST poder mover o tenant inteiro para outro servidor ativo; antes de iniciar, o sistema MUST conferir se o destino tem espaço em disco (dentro do limite de segurança) para as pastas de todos os ambientes do tenant e mostrar o resumo para confirmação; a memória não entra nessa conferência porque nada fica ligado após a movimentação, e vale na hora de ligar.
- **FR-005**: Durante a movimentação o tenant MUST ficar em manutenção: os ambientes ligados são desligados de forma ordenada preservando o trabalho salvo, e ligar ou criar ambientes é recusado com uma mensagem clara.
- **FR-006**: A cópia de cada ambiente MUST ser conferida (arquivos, tamanho e integridade) como na 005, e o tenant só MUST passar ao novo servidor quando **todos** os ambientes estiverem copiados e conferidos.
- **FR-006a**: Ao concluir a movimentação o sistema MUST NOT religar nenhum ambiente por conta própria; os ambientes ficam desligados e voltam a ligar quando uma pessoa os abrir, já sujeitos à capacidade do novo servidor e à cota do tenant.
- **FR-007**: Falha ou cancelamento MUST deixar o tenant no servidor de origem, com todos os ambientes intactos e a manutenção encerrada.
- **FR-008**: As cópias antigas (pastas e backups) MUST ser apagadas do servidor de origem somente depois da confirmação explícita do super admin, e MUST ser apagadas também se o tenant for removido antes disso.
- **FR-009**: O progresso da movimentação (por ambiente e total) MUST ser visível e a movimentação MUST poder ser cancelada enquanto copia.
- **FR-009a**: Só MUST haver uma movimentação de tenant em andamento por vez em toda a central; os demais pedidos MUST esperar na fila, com a posição visível, e podem ser cancelados enquanto esperam. A conferência de espaço de cada pedido MUST descontar o que as movimentações anteriores ainda vão ocupar no mesmo destino.
- **FR-009b**: Suspender ou remover um tenant MUST ser recusado, com mensagem clara, enquanto a movimentação dele estiver copiando ou esperando na fila; depois que ela terminar ou for cancelada, a ação volta a valer. Remover um tenant que aguarda a confirmação da limpeza MUST apagar também a cópia antiga (FR-008).
- **FR-010**: Ao declarar um servidor perdido, o sistema MUST exigir que cada tenant dele seja atribuído a outro servidor (sem cópia) antes de recriar os ambientes vazios a partir do Git.
- **FR-011**: Um servidor MUST NOT poder ser removido enquanto for o servidor de algum tenant; esvaziar um servidor MUST impedir apenas novos tenants e movimentações de tenants para esse servidor, sem mover ninguém e sem restringir os tenants que já vivem nele (que continuam criando e ligando ambientes normalmente).
- **FR-012**: A central MUST mostrar, por servidor, os tenants que ele hospeda (com a quantidade de ambientes de cada um) e a ação de mover o tenant; a central MUST NOT oferecer mover ambientes avulsos em instalações multi-tenant.
- **FR-013**: As pessoas de um tenant MUST NOT ver nem escolher o servidor; a informação é exclusiva da central.
- **FR-014**: Instalações standalone MUST manter a colocação por ambiente da 005 e a tela de ambientes por servidor, sem mudança de comportamento visível; a única mudança, interna e aditiva, é que a cópia por ambiente passa a levar também os **backups** do ambiente (antes só a pasta de dados), para que a limpeza da cópia antiga não os perca.
- **FR-015**: Tenants que já existem MUST receber como servidor inicial aquele onde seus ambientes já estão, sem mover nada; ambientes fora desse servidor MUST aparecer marcados "fora do servidor do tenant" e continuar onde estão até que o tenant seja movido; a movimentação do tenant MUST juntá-los, copiando cada ambiente a partir do servidor onde ele está.
- **FR-016**: As regras "permitir" e "exclusivo" por tenant da 005 MUST deixar de ser usadas e de ser oferecidas em instalações multi-tenant (o servidor do tenant as substitui); os registros antigos MUST ser ignorados sem apagar dados.

**Cotas por tenant**

- **FR-020**: O super admin MUST poder definir, por tenant, limites globais de memória total, CPU total, disco total, ambientes ligados ao mesmo tempo e ambientes criados; cada limite MUST poder ficar sem valor.
- **FR-021**: O uso para cada limite MUST ser contado assim: memória e CPU somam o que cada ambiente ligado reserva (o uso real de CPU nunca decide uma recusa); disco soma a última medição de cada app do tenant, ligado ou não, e **não é reservado**: ligar e criar são recusados quando esse total medido já atingiu o limite de disco; ligados são os que estão iniciando ou rodando; criados são os apps do tenant.
- **FR-022**: Os limites do tenant MUST valer junto com os limites de cada ambiente (receita e app); vale sempre o mais restritivo.
- **FR-023**: O sistema MUST recusar ligar e criar acima de um limite, com mensagem que diga qual limite, o uso atual e o máximo, inclusive em pedidos simultâneos (o limite nunca é ultrapassado); a mensagem mostrada a quem edita MUST usar linguagem simples e indicar o próximo passo (avisar o administrador).
- **FR-024**: Reduzir um limite abaixo do uso atual MUST NOT desligar nada; MUST apenas impedir novas ligações e criações e marcar o tenant "acima do limite".
- **FR-025**: O sistema MUST alertar o admin do tenant e o super admin quando o uso de um limite chegar a 80% e a 100%, uma vez por faixa.
- **FR-026**: A central MUST avisar quando a soma das cotas dos tenants de um servidor superar a capacidade dele, sem impedir o salvamento.
- **FR-027**: A cota MUST ser editada na página do tenant na central e MUST poder ser informada na criação do tenant.
- **FR-028**: Sem nenhum limite definido, MUST valer só o comportamento atual (limites do ambiente e trava de segurança do servidor).

**Operação da central**

- **FR-030**: A central MUST ter uma tela Operação com um card por servidor (memória, CPU e disco: total, em uso e reservado; ambientes ligados), a lista de tenants com o consumo de cada um e, por tenant, os ambientes individuais (app, estado, servidor, memória, CPU, disco).
- **FR-031**: A tela MUST permitir filtrar por tenant e por servidor e ordenar por memória, CPU e disco, e MUST se atualizar sozinha a cada 30 segundos, sem recarregar a página.
- **FR-032**: O super admin MUST poder desligar de forma ordenada um ambiente de qualquer tenant informando um motivo obrigatório; a ação MUST ser registrada na auditoria da central e na do tenant e o admin do tenant MUST ser alertado.
- **FR-033**: Em instalações multi-tenant, o card do servidor MUST aparecer só na central; em standalone, MUST continuar na operação da instalação.
- **FR-034**: A central MUST mostrar o histórico das últimas 24 horas de memória e disco de cada servidor (coletado a cada 30 segundos e guardado por 7 dias, a retenção padrão de métricas) e MUST alertar o super admin, sem repetir o mesmo alerta em 24 horas, quando a memória ou o disco de um servidor passar do limite de segurança dele; os admins dos tenants não recebem esse alerta.

**Lista de tenants**

- **FR-040**: A lista de tenants MUST mostrar, por tenant, medidores de memória, CPU e disco somados dos ambientes, os ambientes ligados e criados e o servidor.
- **FR-041**: Com cota, o medidor MUST mostrar a proporção do limite e destacar 80% e 100% com cor **e** texto; sem cota, MUST mostrar o valor e "sem limite".
- **FR-042**: A lista MUST continuar utilizável com dezenas de tenants, sem consultar cada tenant ao vivo a cada abertura.

**Operação do tenant**

- **FR-050**: Em instalações multi-tenant, a Operação do tenant MUST mostrar só os ambientes do tenant e o card de cota (usado, limite e disponível de cada item) e MUST NOT mostrar card, nome ou dado de servidor.
- **FR-051**: O admin do tenant MUST ver a cota e o consumo somente para leitura.

**Menu lateral da central**

- **FR-060**: A central MUST usar um menu lateral esquerdo com o mesmo padrão visual e de comportamento do menu dos tenants (marca, itens com ícone, seções, item atual destacado, pessoa, idioma e sair; deslizante em telas estreitas).
- **FR-061**: O menu MUST ser totalmente operável por teclado, com foco visível e item atual anunciado, e respeitar os temas claro e escuro.
- **FR-062**: O menu MUST listar as seções Tenants, Operação, Servidores, Super admins, Auditoria e Login.

**Proteção do agente**

- **FR-070**: O agente MUST poder ser configurado com as origens que podem chamá-lo (endereço ou faixa); pedidos de outras origens MUST ser recusados antes da conferência do token e sem indicar se o token estava certo.
- **FR-071**: A tela de cadastro MUST mostrar o valor das origens autorizadas pronto para configurar no servidor e recomendar defini-lo; sem origens definidas, o agente MUST continuar aceitando a central como hoje.
- **FR-072**: O teste de conexão MUST distinguir "origem não autorizada" de "token inválido" quando possível.

**Compatibilidade e qualidade**

- **FR-080**: Nenhuma mudança MUST alterar o comportamento de instalações standalone nem de instalações multi-tenant sem servidores remotos, além do que esta especificação descreve para a central.
- **FR-081**: As ações de super admin desta funcionalidade (mover tenant, cota, desligar ambiente, origens do agente) MUST ser registradas na auditoria da central, sem segredos.
- **FR-082**: As telas novas MUST ser acessíveis (teclado, leitor de tela, contraste) nos temas claro e escuro e estar nos idiomas do produto.
- **FR-083**: A funcionalidade MUST caber no orçamento de memória do Averitor (menos de 512 MB) com a central de dezenas de tenants e 10 servidores.

### Key Entities *(include if feature involves data)*

- **Servidor do tenant**: o servidor de ambientes onde todos os ambientes de um tenant vivem; escolhido na criação, mudado por movimentação ou, num servidor perdido, por atribuição.
- **Movimentação de tenant**: operação que leva o tenant inteiro de um servidor a outro: origem, destino, estado (copiando, conferindo, aguardando limpeza, concluída, falhou, cancelada), progresso por ambiente e total, quem pediu, quando.
- **Cota do tenant**: limites de memória, CPU, disco, ambientes ligados e ambientes criados, cada um opcional, mais o estado "acima do limite" e o uso atual de cada item; definida diretamente em cada tenant.
- **Consumo do tenant**: soma de memória, CPU e disco dos ambientes do tenant, com ambientes ligados e criados, exposta na lista de tenants e na Operação.
- **Origem autorizada do agente**: endereço ou faixa de endereços de onde o agente de um servidor aceita pedidos.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Criar um tenant escolhendo um servidor e ver seus ambientes rodando nele leva menos de 2 minutos para o super admin, e em 100% dos casos nenhum ambiente do tenant roda em outro servidor.
- **SC-002**: Mover um tenant com vários ambientes preserva 100% dos arquivos, do código e dos backups (conferidos por contagem, tamanho e integridade), e uma falha ou cancelamento deixa o tenant funcionando no servidor de origem em 100% dos casos.
- **SC-003**: Em testes com pedidos de ligação simultâneos, o uso de um tenant nunca passa da cota em nenhuma tentativa, e 100% das recusas informam qual limite foi atingido.
- **SC-004**: A lista de tenants com os medidores abre em menos de 2 segundos com 50 tenants.
- **SC-005**: O super admin identifica o tenant e o ambiente que mais consomem em menos de 30 segundos a partir da tela Operação da central.
- **SC-006**: Nenhuma pessoa de tenant vê o nome ou os dados de um servidor em nenhuma tela ou resposta da aplicação.
- **SC-007**: Todas as seções da central são alcançáveis só com o teclado, e as telas novas passam na mesma verificação de acessibilidade das telas atuais, sem violações.
- **SC-008**: Instalações standalone e instalações multi-tenant sem servidores remotos passam, sem alteração, em toda a suíte de testes existente.
- **SC-009**: Com origens autorizadas configuradas, 100% dos pedidos de outras origens ao agente são recusados, e o teste de conexão da central autorizada passa.
- **SC-010**: A central com 10 servidores e dezenas de tenants permanece abaixo de 512 MB de memória.

## Assumptions

- Esta funcionalidade entrega, para o multi-tenant, as partes pendentes da spec 004 que o super admin pediu (limites globais por tenant, FR-014 a FR-020 e FR-020c, sem o catálogo de planos; tela de operação global, FR-021 a FR-023) e reutiliza a colocação, os servidores e a movimentação com conferência da spec 005. O limite rígido de 98%, a fila global e a cota de IA seguem na 004.
- O servidor do tenant substitui a colocação automática por ambiente **somente** em instalações multi-tenant; em standalone a 005 continua valendo.
- Mover um tenant exige tempo de inatividade dele (os ambientes são desligados); isso é aceito e comunicado na confirmação, e as pessoas do tenant veem "em manutenção".
- Os tenants atuais estão todos no servidor local; nenhum precisa ser movido para adotar esta funcionalidade. As colocações já existentes recebem a CPU reservada, a partir dos recursos efetivos de cada app, na subida da nova versão; até lá contam zero.
- As regras "permitir/exclusivo" da 005 são descartadas no multi-tenant (confirmado em esclarecimento): quem quer um servidor dedicado a um cliente coloca só aquele tenant nele.
- A cota de CPU conta o limite de CPU reservado pelos ambientes ligados (confirmado em esclarecimento); o medidor da lista mostra o uso real e, quando há cota, também a proporção da reserva.
- Sem limite definido, vale "sem limite" por padrão; um padrão da instalação para novos tenants é decidido no plano de implementação.
- A restrição por origem do agente é opcional e desligada por padrão (confirmado em esclarecimento); a recomendação de ligá-la fica na tela e na documentação. A origem da central é informada pelo super admin (o sistema não a descobre sozinho).
- O consumo real (memória, CPU e disco) usa as medições que a operação já coleta; esta funcionalidade não cria uma coleta nova mais pesada.
- Reaproveita a autenticação, a auditoria, os alertas e o catálogo de idiomas existentes da central; nenhuma integração externa nova.
