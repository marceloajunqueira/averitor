# Feature Specification: Hosts de Ambientes — escalar os ambientes de edição em vários servidores

**Feature Branch**: `005-workspace-hosts`

**Created**: 2026-10-24

**Status**: Draft

**Input**: User description: "O que limita a escala do produto é a RAM e o disco da VPS. Quero poder ter mais de um servidor para os ambientes, como no Coolify: um painel (a central e os portais) e vários servidores onde os ambientes rodam, para subir novas VPS conforme a necessidade, sem ter duas centrais separadas."

## Contexto

Hoje uma instalação do Averitor (standalone ou multi-tenant) roda **tudo em um servidor só**: o painel, os bancos dos tenants, o gateway, o proxy de IA e os **ambientes de edição** (um contêiner por app). O Averitor em si cabe em menos de 512 MB. Quem consome a RAM e o disco do servidor são os ambientes de edição: cada um tem um limite de memória (2 GB por padrão) e uma pasta de trabalho própria. Quando o servidor enche, a única saída é trocar a VPS por uma maior ou instalar uma segunda instalação completa, com uma segunda central.

Esta funcionalidade separa **onde os ambientes rodam** de **onde fica o painel**: o super admin cadastra **hosts de ambientes** (servidores com Docker preparados por ele), e o Averitor passa a colocar cada ambiente em um deles. Pessoas, apps, receitas, tenants, login e portais continuam num lugar só; o que cresce é a capacidade de ambientes ligados ao mesmo tempo.

O servidor onde o Averitor roda continua sendo um host (o "servidor local"). Uma instalação sem nenhum host extra funciona exatamente como hoje.

Fora do escopo desta versão (e por quê):
- **Várias centrais ou "células"** (cada servidor com o Averitor completo): é outro caminho, indicado quando houver cliente com servidor dedicado ou região própria; fica para uma especificação futura.
- **Os apps publicados dos clientes**: continuam indo para o destino de publicação de cada cliente (por exemplo, o Coolify dele), que é outro assunto.
- **Criar e instalar servidores sozinho** (provisionar VPS, instalar Docker): o super admin prepara o servidor seguindo um guia.
- **Alta disponibilidade da central**: a central continua única; a recuperação dela é por backup, como hoje.

## Clarifications

### Session 2026-10-24

- Q: O número de hosts (10) deve ser um limite imposto pelo produto ou só a meta medida? → A: Sem limite rígido; a versão mede e garante até 10 hosts, e o custo da central por host deve crescer de forma proporcional, para passar disso sem redesenho.
- Q: A soma dos limites de memória dos ambientes ligados num host pode passar da memória física dele? → A: Nunca. Cada host tem um **limite de segurança configurável em %** (por exemplo 95%) de memória e de disco; nenhum ambiente é ligado se a soma dos limites dos ligados mais o dele passar desse limite, nem se o uso real já estiver nele.
- Q: O super admin pode desativar o servidor local para novos ambientes, deixando a central só como painel? → A: Sim, com a mesma regra dos outros hosts (só impede novas colocações; os ambientes que já estão nele seguem até desligarem). O padrão continua o de hoje: o servidor local recebe ambientes.
- Q: Se um host for perdido de vez, o que acontece com os ambientes dele e onde ficam os backups? → A: Os backups ficam no próprio host (a cópia externa é do operador, com guia). O super admin pode declarar o host **perdido**: os ambientes dele passam a "perdidos" (o registro é mantido) e cada app pode ser **recriado vazio em outro host**, clonando de novo o repositório da empresa; perde-se só o que não foi enviado ao Git e o estado do editor.
- Q: Os ambientes podem rodar no mesmo servidor da central, com novos servidores acrescentados só quando a demanda crescer? → A: Sim. O servidor local é o único host no começo e recebe ambientes por padrão; o super admin acrescenta hosts depois, sem reinstalar nem reiniciar, e os ambientes que já existem continuam no servidor local (nada é movido sozinho).
- Q: Quando o uso real de um host passa do limite de segurança com ambientes ligados, o Averitor só impede novos ambientes e alerta, ou também desliga os que rodam? → A: Só impede novas colocações e alerta o super admin; nunca desliga um ambiente ligado por causa disso.

### Session 2026-10-26

- Q: Como os ambientes de um host remoto alcançam o proxy de IA da central? → A: Por HTTPS, num domínio próprio do proxy de IA (Domains do Coolify), só com a credencial do ambiente (ver Assumptions: Rede).
- Q: Qual canal a central usa para comandar um host remoto? → A: HTTPS para o agente no domínio do host, com token por host (FR-003).
- Q: O que fazer com um host cujo agente ficou incompatível com a central depois de uma atualização? → A: Ele deixa de receber ambientes novos e gera alerta; os ambientes já ligados seguem e as operações básicas (ver, desligar) continuam sendo tentadas até o agente ser atualizado.
- Q: Como tratar o movimento de ambientes grandes, que passa pela central? → A: Sem tamanho máximo além do limite de disco do app; roda em segundo plano com progresso visível e cancelamento, e se for interrompido recomeça do zero com o original intacto (sem retomada parcial).
- Q: Se o host escolhido não tem a imagem exigida pela receita, a central a baixa ou pula o host? → A: Baixa a imagem no host escolhido na hora (a primeira abertura demora mais, com o aviso "preparando o servidor") e só pula o host se o download falhar, alertando o super admin.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Cadastrar um host e vê-lo pronto para receber ambientes (Priority: P1)

O super admin prepara um servidor novo (Docker e um domínio HTTPS para o agente), cadastra-o na central e confere se ele está apto. Em minutos o servidor aparece com a capacidade total e livre, pronto para receber ambientes, sem reiniciar o Averitor.

**Why this priority**: sem cadastrar hosts não existe nada mais; é a porta de entrada de toda a escala.

**Independent Test**: com um servidor de teste preparado, cadastrá-lo, rodar o teste de conexão e ver o estado "disponível" com memória e disco; desligar o servidor e ver o estado "indisponível" com o motivo.

**Acceptance Scenarios**:

1. **Given** um servidor preparado e alcançável, **When** o super admin o cadastra e pede o teste, **Then** a central mostra a versão do Docker, a arquitetura, a memória total, o disco livre e se a imagem do ambiente está presente, e o host fica **disponível**.
2. **Given** um servidor inalcançável ou sem Docker, **When** o super admin pede o teste, **Then** o host **não** é ativado e a mensagem diz o que falhou, sem expor credenciais.
3. **Given** um host disponível (inclusive o servidor local), **When** o super admin o **desativa para novos ambientes**, **Then** nenhum ambiente novo nasce nele, e os que já estão lá continuam funcionando.
4. **Given** um host com ambientes, **When** o super admin tenta removê-lo, **Then** a remoção é recusada e a tela lista quantos ambientes ele tem; um host vazio pode ser removido.

---

### User Story 2 - Os ambientes passam a nascer no host com folga, sem as pessoas notarem (Priority: P1)

Ao criar ou ligar um ambiente pela primeira vez, o Averitor escolhe um host com RAM e disco livres. A pessoa usa o editor, o terminal, a prévia, a IA e o Git exatamente como antes; ela nunca vê nomes de servidores.

**Why this priority**: é o ganho que justifica a funcionalidade (mais ambientes ligados ao mesmo tempo) e a regra de "simplicidade para não técnicos".

**Independent Test**: com dois hosts, criar ambientes até um encher e ver os seguintes irem para o outro; rodar o fluxo editor → terminal → prévia → IA → publicar num ambiente de cada host e ver o mesmo comportamento.

**Acceptance Scenarios**:

1. **Given** dois hosts e o primeiro sem folga para a receita, **When** uma pessoa liga um ambiente novo, **Then** ele sobe no segundo host e a pessoa vê o editor normalmente.
2. **Given** um ambiente que já rodou num host, **When** ele é desligado e religado, **Then** volta **no mesmo host**, com todos os arquivos e o estado do editor como estavam.
3. **Given** nenhum host com folga, **When** alguém tenta ligar um ambiente, **Then** vê uma mensagem clara de "sem capacidade agora, tente mais tarde", o super admin recebe um alerta, e nenhum dado é alterado.
4. **Given** um ambiente num host remoto, **When** a pessoa usa o terminal, a prévia e o assistente de IA, **Then** funcionam como no servidor local, e a chave real de IA não entra no ambiente (quando o proxy de IA está ligado).
5. **Given** uma instalação que só tem o servidor local, com ambientes ligados, **When** o super admin cadastra o primeiro host remoto, **Then** os ambientes existentes seguem onde estão (no servidor local), e os novos passam a ir para o host com maior folga, sem reiniciar o Averitor.

---

### User Story 3 - Um host fora do ar não derruba os outros (Priority: P1)

Se um host cai ou perde a rede com a central, só os ambientes dele ficam indisponíveis. Os dados não se perdem, o portal e os outros hosts seguem normais, o super admin é avisado, e tudo volta quando o host volta.

**Why this priority**: a escala só vale se a falha for contida; e a regra "o trabalho do usuário nunca se perde" não pode ser quebrada por causa de um servidor a mais.

**Independent Test**: com dois hosts e ambientes em ambos, desligar um host e conferir que o outro segue normal, que os ambientes do host caído aparecem como "indisponível" (não como "parado" nem apagados) e que, ao religá-lo, voltam com os arquivos intactos.

**Acceptance Scenarios**:

1. **Given** ambientes ligados em dois hosts, **When** um host fica inalcançável, **Then** em até 2 minutos os ambientes dele aparecem como **indisponíveis** para as pessoas, os do outro host seguem normais e o super admin recebe um alerta.
2. **Given** um host inalcançável, **When** alguém tenta abrir um ambiente dele, **Then** vê "este ambiente está temporariamente indisponível" e **nenhum** ambiente novo é criado em outro host para substituí-lo.
3. **Given** o host volta, **When** a central o reconcilia, **Then** os ambientes retomam o estado real (ligados continuam ligados e os que pararam aparecem parados), sem perda de arquivos.
4. **Given** a central reiniciada com os hosts no ar, **When** ela sobe, **Then** reconcilia todos os hosts e não desliga nem recria nenhum ambiente.

---

### User Story 4 - Ver e operar os servidores na operação global (Priority: P2)

O super admin vê numa tela cada host com capacidade, uso, ambientes ligados e estado, e pode desligar um ambiente de qualquer host, com motivo, como já faz hoje no servidor local.

**Why this priority**: sem visibilidade, não dá para decidir quando adicionar um servidor; vem logo depois do núcleo.

**Independent Test**: com dois hosts, abrir a operação global e conferir que os números batem com a realidade; desligar um ambiente de um host remoto com motivo e ver o desligamento, o aviso ao admin do tenant e o registro na auditoria.

**Acceptance Scenarios**:

1. **Given** dois hosts com ambientes, **When** o super admin abre a operação global, **Then** vê, por host: estado, memória e disco usados e livres, número de ambientes ligados e a lista deles (com o tenant e o app).
2. **Given** um host cuja reserva ou uso real já está no limite de segurança dele (memória ou disco), **When** alguém tenta ligar um ambiente que cairia nele, **Then** o host é pulado e, se nenhum outro servir, vale o caso "sem capacidade".
3. **Given** um ambiente em host remoto, **When** o super admin o desliga informando o motivo, **Then** ele desliga de forma ordenada, o admin do tenant é avisado e as duas auditorias registram.

---

### User Story 5 - Reservar servidores para um tenant (Priority: P2)

O super admin pode restringir um tenant a um ou mais hosts (por exemplo, um cliente maior com servidor dedicado). Sem restrição, o tenant usa qualquer host disponível.

**Why this priority**: é o primeiro passo comercial para vender capacidade dedicada, mas o produto já escala sem isso.

**Independent Test**: restringir um tenant a um host, ligar vários ambientes dele e conferir que todos vão para esse host, mesmo com outro mais vazio; sem folga nesse host, ver o caso "sem capacidade".

**Acceptance Scenarios**:

1. **Given** um tenant restrito ao host B, **When** ele liga ambientes, **Then** todos nascem em B, e os outros tenants não usam B se B for marcado como exclusivo.
2. **Given** a restrição alterada depois, **When** o tenant religa um ambiente que estava em outro host, **Then** o ambiente **continua** no host onde está (a restrição vale para colocações novas), e a tela avisa quantos ambientes estão fora da restrição.

---

### User Story 6 - Backups continuam funcionando em todos os hosts (Priority: P2)

Cada ambiente continua tendo backup manual e diário e restauração, no host onde ele vive. A falha em um host não impede o backup dos demais.

**Why this priority**: preserva a regra de que o trabalho do usuário não se perde, e define o que acontece no pior caso (host perdido); sem isso, hosts remotos seriam menos seguros que o servidor local.

**Independent Test**: com ambientes em dois hosts, rodar o backup diário, derrubar um host durante a rodada e ver o backup do outro concluir e o do host caído ser retomado na rodada seguinte, com alerta.

**Acceptance Scenarios**:

1. **Given** ambientes em hosts diferentes, **When** o backup diário roda, **Then** cada um tem a cópia do dia no seu host e a lista de backups do app mostra todas.
2. **Given** um host indisponível, **When** o backup roda, **Then** os outros hosts concluem, o do host caído é adiado e o admin é alertado.
3. **Given** um backup de um ambiente num host remoto, **When** o admin pede a restauração, **Then** o ambiente volta ao estado do backup, com uma cópia de segurança do estado anterior, como hoje.
4. **Given** um host declarado **perdido**, **When** o admin do tenant pede para recriar o ambiente de um app dele, **Then** nasce um ambiente vazio em outro host, que clona de novo o repositório, com o aviso do que se perde; o ambiente perdido continua registrado até a remoção confirmada.

---

### User Story 7 - Esvaziar um host para manutenção e mover ambientes (Priority: P3)

O super admin marca um host como "em esvaziamento" (não recebe novos ambientes), espera os ambientes ligados desligarem, e move os ambientes parados para outros hosts com os arquivos, para poder trocar ou desligar o servidor.

**Why this priority**: manutenção e substituição de servidores são inevitáveis, mas só importam depois de haver mais de um host em uso.

**Independent Test**: com um ambiente parado num host, movê-lo para outro e comparar contagem e tamanho dos arquivos antes e depois; interromper o movimento no meio e ver que o original continua intacto.

**Acceptance Scenarios**:

1. **Given** um ambiente **desligado**, **When** o super admin o move para outro host, **Then** os arquivos são copiados e conferidos (contagem de arquivos e tamanho), o ambiente passa a pertencer ao novo host e a cópia antiga só é apagada depois de o super admin confirmar.
2. **Given** um ambiente ligado, **When** se tenta movê-lo, **Then** a ação é recusada com o motivo.
3. **Given** um movimento interrompido (queda de rede, falta de espaço no destino), **When** o super admin olha o ambiente, **Then** ele segue no host original, intacto, com um aviso do que falhou e a opção de tentar de novo.
4. **Given** um host em esvaziamento sem ambientes, **When** o super admin o remove, **Then** a remoção é permitida.

---

### Edge Cases

- O disco de um host enche com ambientes ligados: o host é pulado em novas colocações, o alerta de disco já existente passa a valer por host, e os ambientes dele seguem a regra de limite de disco que já existe.
- A rede entre a central e o host cai com o ambiente **ligado**: o ambiente continua rodando no host; as pessoas perdem a conexão com o editor e, quando a rede volta, reabrem sem perder nada; o desligamento por inatividade só é decidido quando a central voltar a enxergar o host.
- O host reinicia: os ambientes que estavam ligados aparecem parados depois da reconciliação, com os arquivos intactos, e religam no mesmo host.
- A pasta de um ambiente some ou fica ilegível no host: o ambiente é marcado com erro e alerta o super admin; nada é recriado sozinho em outro host.
- O mesmo servidor cadastrado duas vezes, ou o servidor local cadastrado como remoto: o cadastro é recusado.
- Um tenant é **suspenso** ou **removido**: os ambientes dele são desligados e, na remoção definitiva, as pastas são apagadas **no host correto**, inclusive em hosts remotos.
- Um host é **perdido de vez** (disco morto, servidor apagado): o super admin o declara perdido; os ambientes dele ficam "perdidos" (não "indisponíveis"), nada é recriado sozinho, e cada app pode ser recriado vazio em outro host a pedido do admin do tenant ou do super admin, com aviso claro do que se perde (o que não foi enviado ao Git e o estado do editor).
- Os hosts têm versões diferentes da imagem do ambiente: a central mostra a versão por host, e um ambiente novo nunca nasce num host sem a imagem exigida pela receita: ela é baixada na hora no host escolhido (FR-007b) e, se falhar, o host é pulado e o super admin é alertado.
- Um host com arquitetura de CPU diferente da central (as imagens são multiarquitetura): o teste de conexão só avisa e o host pode ser ativado; mover ambientes ou tenants com dados entre arquiteturas diferentes é recusado (binários nativos nos arquivos).
- A central reinicia no meio de uma colocação ou de um movimento: ao subir, a operação é retomada ou revertida de forma segura, sem deixar um ambiente "sem dono".
- O super admin desativa um host com ambientes ligados: eles seguem até desligarem por inatividade ou ação do admin; nada é derrubado de surpresa.
- A central é atualizada e o agente de um host fica numa versão incompatível: o host deixa de receber ambientes novos e os super admins são alertados, com a versão esperada e a do agente; os ambientes já ligados seguem e ver ou desligar um ambiente continua sendo tentado; ao atualizar o agente, o host volta a receber ambientes sozinho.
- O limite de ambientes ligados por tenant (spec 004) é contado **somando todos os hosts**.

## Requirements *(mandatory)*

### Functional Requirements

**Cadastro e estado dos hosts**

- **FR-001**: Super admins MUST poder cadastrar, editar, desativar para novos ambientes, pôr em esvaziamento e remover hosts de ambientes pela central, sem reiniciar o Averitor. Um host só pode ser removido se não tiver ambientes.
- **FR-002**: Cada host MUST ter um nome único e visível só para super admins. Um **teste de conexão** MUST rodar antes de o host ser ativado e mostrar: versão do Docker, arquitetura, memória total, disco livre, se a imagem do ambiente está presente e se o acesso tem apenas as permissões necessárias. Host que falhar no teste MUST ficar inativo.
- **FR-003**: A central MUST falar com cada host remoto somente por HTTPS (certificado válido do domínio do host) e MUST autenticar-se com um token por host, rotacionável pelo super admin. As credenciais de acesso a cada host MUST ser guardadas cifradas, nunca devolvidas por nenhuma API nem aparecer em logs, auditoria ou mensagens de erro, e MUST dar ao Averitor somente as operações que ele já usa no servidor local (nenhum privilégio extra).
- **FR-004**: O servidor onde o Averitor roda MUST existir sempre como o host "servidor local", sem cadastro, **recebendo ambientes por padrão**. O super admin MUST poder **desativá-lo para novos ambientes** (deixando a central só como painel), com a mesma regra dos demais hosts: os ambientes que já estão nele continuam até desligarem, e o servidor local MUST NOT ser removido. Uma instalação sem nenhum host remoto MUST se comportar exatamente como se comporta hoje, e os ambientes existentes MUST passar a pertencer ao servidor local sem nenhuma ação.
- **FR-005**: Cada host MUST ter um estado visível: **disponível**, **desativado**, **em esvaziamento**, **indisponível** (com o motivo e desde quando) ou **perdido** (declarado pelo super admin, sem volta automática).

**Colocação**

- **FR-006**: Cada ambiente MUST pertencer a **um único host**, definido na primeira vez em que é ligado, e MUST voltar sempre a esse host, pois os dados dele estão lá. Mudar de host só ocorre pela ação explícita de mover (FR-020).
- **FR-007**: A escolha do host MUST considerar apenas hosts disponíveis, que tenham a imagem exigida ou consigam baixá-la na hora (FR-007b), e que **respeitem o limite de segurança do host** (FR-007a). Entre os que servem, MUST preferir o de **maior folga**, com desempate estável.
- **FR-007a**: Cada host MUST ter um **limite de segurança configurável em %** (de 50 a 99), separado para memória e para disco, com o padrão do limiar de proteção do servidor que a instalação já configura (`SERVER_PROTECT_PERCENT`, 90%; a checagem de memória livre mínima que o servidor local já faz ao ligar um ambiente continua valendo à parte). Um ambiente MUST NOT ser ligado num host se a **soma dos limites de memória** dos ambientes ligados nele mais o do novo passar desse % da memória útil do host, ou se o **uso real** de memória ou disco do host já estiver nesse %. A soma dos limites MUST NEVER ultrapassar a memória física do host, qualquer que seja o limite configurado (não há excesso de reserva). O limite de segurança **só impede novas colocações e gera alerta**: o Averitor MUST NOT desligar um ambiente que já está ligado por causa dele.
- **FR-007b**: Se o host escolhido não tiver a imagem exigida, a central MUST baixá-la nele na hora; a pessoa vê o aviso "preparando o servidor" enquanto o ambiente abre. Se o download falhar, o host MUST ser pulado nessa colocação, com o motivo visível ao super admin e um alerta.
- **FR-008**: Quando nenhum host servir, o ambiente MUST NOT ser ligado; a pessoa vê uma mensagem clara de "sem capacidade", o super admin recebe um alerta, e nenhum dado é alterado.
- **FR-009**: Super admins MUST poder **restringir um tenant** a um conjunto de hosts e marcar um host como **exclusivo** de certos tenants. A restrição vale para colocações novas; ambientes já colocados fora dela continuam onde estão, e a tela MUST informar quantos são.
- **FR-010**: Pessoas e admins de tenant MUST NOT ver nomes, endereços ou capacidade dos hosts; só a central e a operação global os mostram.

**Paridade de comportamento**

- **FR-011**: Em qualquer host, o ambiente MUST se comportar como no servidor local: editor, terminal, prévia, janelas e bloqueio de quem edita, assistente de IA (inclusive pelo proxy, sem a chave real no ambiente), credenciais de Git, desligamento por inatividade (TTL), limites de memória, CPU e disco da receita, e isolamento de rede entre ambientes.
- **FR-012**: Um ambiente de um tenant MUST NOT alcançar nem enxergar ambientes, dados ou serviços de outro tenant, nem do painel, no mesmo host ou em outro, com o mesmo nível de isolamento que existe hoje no servidor local.

**Falhas e reconciliação**

- **FR-013**: A central MUST verificar a saúde de cada host periodicamente e MUST marcar como **indisponível**, em até 2 minutos, o host que não responder, alertando os super admins; o host MUST voltar a **disponível** sozinho quando responder.
- **FR-014**: Enquanto um host está indisponível, os ambientes dele MUST aparecer como **indisponíveis** (não como parados nem removidos), e o Averitor MUST NOT recriar, mover nem apagar nenhum deles em outro host.
- **FR-014a**: Um host que **não será recuperado** MUST poder ser declarado **perdido** pelo super admin (com confirmação e motivo). Os ambientes dele passam ao estado **perdido** (distinto de indisponível), o registro e a auditoria são mantidos, o host sai das colocações, e nenhum dado nem ambiente é criado sozinho. Para cada app com ambiente perdido, o admin do tenant ou o super admin MUST poder **recriar o ambiente vazio em outro host**, que obtém de novo o repositório da empresa, com um aviso explícito do que se perde. Um host perdido pode ser removido depois que seus ambientes perdidos forem recriados em outro host ou **descartados com confirmação** (o descarte apaga o registro, não há dados a apagar); se o servidor voltar, o super admin pode reativá-lo e reconciliá-lo antes de recriar qualquer ambiente.
- **FR-015**: Ao subir e periodicamente, a central MUST **reconciliar** o estado real de cada host com o registrado, sem desligar nem recriar ambientes que estão corretos; o que encontrar divergente MUST ser corrigido no registro (ou alertado), nunca apagado nos dados.
- **FR-016**: A falha de um host MUST NOT afetar o painel, o login, os portais, o proxy de IA, o gateway nem os ambientes dos outros hosts.

**Operação, alertas e auditoria**

- **FR-017**: A operação global MUST listar cada host com estado, memória e disco totais, usados e reservados, ambientes ligados e a lista deles (tenant e app), com os mesmos filtros e ordenações que valem hoje, e MUST permitir desligar um ambiente de qualquer host com motivo, avisando o admin do tenant e auditando nas duas pontas.
- **FR-018**: A central MUST alertar os super admins quando um host ficar indisponível, chegar ao limite de segurança de memória ou disco (reserva ou uso real), estiver sem a imagem exigida, ou quando uma colocação falhar por falta de capacidade.
- **FR-019**: Toda ação sobre hosts (cadastro, edição, desativação, esvaziamento, remoção, restrição de tenant, movimento de ambiente) MUST ser registrada na auditoria da central com quem fez, quando e o quê, sem credenciais.

**Mover ambientes**

- **FR-020**: O super admin MUST poder **mover um ambiente desligado** para outro host. A cópia MUST ser conferida (contagem de arquivos e tamanho) antes de o ambiente passar ao novo host; a cópia antiga MUST só ser apagada depois de confirmação explícita; se o movimento falhar ou for interrompido, o ambiente MUST continuar intacto no host original. O movimento MUST rodar em segundo plano, mostrar progresso (bytes copiados do total) e poder ser cancelado; não há tamanho máximo além do limite de disco do app, e um movimento interrompido recomeça do zero.
- **FR-021**: Mover MUST ser recusado para ambiente ligado, para destino sem espaço ou sem a imagem, e para ambiente com backup ou restauração em andamento.

**Backups e ciclo de vida do tenant**

- **FR-022**: Backup manual, backup diário e restauração de cada ambiente MUST funcionar no host onde o ambiente vive, com os mesmos prazos de retenção e a mesma lista na tela do app. A falha de um host MUST NOT impedir os backups dos outros e MUST ser retomada na rodada seguinte com alerta.
- **FR-023**: Suspender, reativar e remover um tenant MUST valer para os ambientes dele em **todos os hosts**; a remoção definitiva MUST apagar as pastas no host onde cada ambiente vive.
- **FR-024**: Os limites por tenant (quantidade de ambientes ligados, memória, CPU e disco, quando existirem) MUST somar os ambientes de todos os hosts.

**Instalação e compatibilidade**

- **FR-025**: Instalações atuais MUST atualizar sem nenhuma ação, sem mudar endereço, login, ambientes ou dados, e sem pedir nenhum host. A funcionalidade só aparece (na central ou na operação do admin da instalação) para quem cadastra o primeiro host remoto.
- **FR-026**: A documentação MUST trazer o guia de preparo de um host (requisitos, domínio HTTPS do agente e do proxy de IA, acesso mínimo, imagem, teste), os limites conhecidos e a recuperação de um host perdido.
- **FR-027**: O plano de controle do Averitor MUST continuar abaixo de 512 MB de memória com 10 hosts cadastrados e a carga máxima já medida da versão vigente, sem ambientes ligados. O produto MUST NOT recusar um host por causa da quantidade já cadastrada, e o trabalho periódico da central por host (saúde e reconciliação) MUST ser limitado e independente do número de hosts, de modo que o custo total cresça de forma proporcional.

### Key Entities *(include if feature involves data)*

- **Host de ambientes**: um servidor com Docker onde ambientes rodam; tem nome, estado, capacidade (memória e disco totais), reserva, limite de segurança em % (memória e disco), versão da imagem e a forma de acesso cifrada. O "servidor local" é um host que sempre existe.
- **Colocação**: a ligação entre um ambiente e o host onde ele vive; criada na primeira vez que o ambiente liga e alterada só por mover.
- **Restrição de tenant**: o conjunto de hosts que um tenant pode usar e, opcionalmente, a marca de host exclusivo.
- **Ambiente** (já existe): ganha a informação de em qual host vive e um estado "indisponível" quando o host não responde.
- **Alerta e auditoria da central** (já existem): ganham os eventos de host e de capacidade.
- **Movimento de ambiente**: a operação de copiar um ambiente desligado para outro host, com estado (em andamento, conferido, concluído, falhou) e o resultado da conferência.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Seguindo o guia, o super admin cadastra um servidor novo e o vê pronto para receber ambientes em **menos de 10 minutos**, sem reiniciar o Averitor.
- **SC-002**: Com dois hosts, **100%** dos ambientes novos nascem num host que tem folga para a receita; nenhum nasce num host sem folga, sem a imagem, desativado ou indisponível.
- **SC-003**: O fluxo de editor, terminal, prévia, assistente de IA e publicação passa nos **mesmos testes de aceitação** num ambiente de host remoto e num do servidor local, e as pessoas não veem nenhuma menção a servidores.
- **SC-004**: Com um host fora do ar, **100%** dos ambientes dos outros hosts seguem utilizáveis, e as páginas do painel continuam respondendo em tempo normal; o host é marcado como indisponível e o alerta sai em **até 2 minutos**.
- **SC-005**: **Nenhum arquivo é perdido** em queda de host, queda de rede, reinício do host e reinício da central: após cada cenário, os ambientes voltam com os arquivos e o estado do editor idênticos aos de antes.
- **SC-006**: Instalações existentes atualizam **sem nenhuma ação** e a suíte de testes atual continua passando sem alteração de comportamento.
- **SC-007**: Com **10 hosts cadastrados** e a carga máxima medida, o plano de controle fica **abaixo de 512 MB** sem ambientes ligados.
- **SC-008**: Acrescentar um host de tamanho igual ao do servidor local permite **pelo menos 90% mais** ambientes ligados ao mesmo tempo do que o servidor local sozinho.
- **SC-009**: Mover um ambiente desligado preserva **100%** dos arquivos (mesma contagem e mesmo tamanho), e uma interrupção em qualquer ponto deixa o original **intacto**.
- **SC-010**: O backup diário conclui para **100%** dos ambientes dos hosts disponíveis, mesmo que outro host esteja fora do ar.
- **SC-011**: Com um host no limite de segurança configurado (reserva ou uso real), **0** ambientes novos são colocados nele, **0** ambientes já ligados são desligados por causa disso, e o super admin é alertado em até **2 minutos**.
- **SC-012**: Depois de um host ser declarado perdido, o admin do tenant recria o ambiente de um app em outro host em **menos de 5 minutos**, com o repositório clonado de novo e o aviso do que se perde.

## Assumptions

- **Rede:** não há VPN obrigatória. A central e os hosts remotos se falam por **HTTPS** (domínio de cada lado, publicado pelo Coolify/proxy reverso do operador), nunca por porta publicada nem por API do Docker exposta. O Averitor não cria nem gerencia a rede nem o DNS; o guia explica o requisito. O proxy de IA da central passa a ter um endereço HTTPS próprio, usado só pelos hosts remotos (FR-011).
- **Preparo do host:** o super admin instala o Docker e prepara o servidor seguindo o guia; o Averitor não instala software em servidores nem cria VPS (diferente do Coolify, que usa acesso remoto para instalar). O host precisa ter a mesma arquitetura de CPU das imagens publicadas.
- **Perda de host:** a recuperação do pior caso é recriar o ambiente vazio a partir do repositório (FR-014a); não há backup fora do host nesta versão.
- **Onde ficam os dados:** os arquivos de cada ambiente ficam **no host onde ele roda**, e os backups ficam **no mesmo host** por padrão. A central **não** guarda uma cópia dos arquivos dos ambientes; a cópia externa ao host (para o caso de o servidor ser perdido) é responsabilidade do operador e fica documentada. Essa é uma decisão de escopo desta versão e pode ser revista (por exemplo, enviar backups para um armazenamento externo) em uma funcionalidade própria.
- **Tráfego do editor:** continua passando pela central (portal e proxy do editor), que alcança o ambiente pelo agente do host, por HTTPS. Não foi medido o custo disso; vale acompanhar quando houver muitos editores simultâneos.
- **Escopo do painel:** o painel, os bancos dos tenants, o login, o gateway e o proxy de IA continuam num lugar só (a central). A central única é um ponto de falha aceito nesta versão; a recuperação dela é por backup.
- **Colocação:** o critério é a **reserva** de memória e disco (limites da receita dos ambientes ligados) somada ao ambiente novo, comparada ao **limite de segurança em %** do host (nunca acima da memória física), e também o uso real do host; a tela mostra reserva, uso real e limite lado a lado. O padrão do limite é o limiar de proteção que a instalação já configura (`SERVER_PROTECT_PERCENT`, 90%), e o super admin ajusta por host.
- **Mover:** só ambiente **desligado**, sem mover enquanto o app está em uso; mover ambiente ligado fica fora desta versão.
- **Tamanho alvo:** a versão **garante e mede até 10 hosts** por instalação; o produto **não impõe um limite** (o 11º host é aceito), e o custo de verificação de saúde e reconciliação da central deve crescer de forma proporcional ao número de hosts, para ir além de 10 sem redesenho (só não garantido nem medido nesta versão).
- **Modos de instalação:** a capacidade existe nos dois modos (standalone e multi-tenant). No standalone, o admin da instalação, que já acumula o perfil de plataforma, vê e opera os hosts na tela de operação; no multi-tenant, quem opera é o super admin pela central.
- **Limites por tenant:** os limites e planos da spec 004 (tarefas T092 a T104) ainda não existem. Esta funcionalidade funciona sem eles e, quando eles chegarem, passam a somar todos os hosts (FR-024).
- **Imagem do ambiente:** cada host precisa ter acesso ao repositório da imagem para baixá-la; a central mostra a versão por host e permite atualizá-la por host.
