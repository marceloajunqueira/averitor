# Feature Specification: Plataforma de Governança de Workspaces (Averitor)

**Feature Branch**: `001-workspace-governance-platform`

**Created**: 2026-09-29

**Status**: Draft

**Input**: User description: "Plataforma leve de 'workspace como serviço' para colaboradores não técnicos criarem apps com apoio de IA. Substitui o sistema anterior (um fork privado de outra plataforma). Repositório Git, container/app publicado, IDE web e assistente de IA devem ser etapas nativas e genéricas do processo de provisionamento, com i18n e branding próprios, foco em simplicidade, baixo consumo de recursos e possibilidade de virar produto multi-tenant e self-hosted."

## Clarifications

### Session 2026-09-29

- Q: De onde vêm as áreas e seus membros? → A: As áreas são cadastradas no Averitor, que cria e mantém a organização e a equipe correspondentes no provedor de repositório configurado (Gitea, GitHub ou outros). (Revisado: no GitHub não há espelhamento; ver resposta sobre contas no GitHub.)
- Q: Quando o app deve ir para o ar: automaticamente ou por botão? → A: Não há botão "Publicar". A publicação é disparada automaticamente quando o código é enviado ao repositório (gatilho de envio configurado pela plataforma). Quem decide quando enviar é o assistente de IA, seguindo as instruções da Receita (AGENTS.md).
- Q: Qual o porte máximo que a v1 deve suportar? → A: Até 200 usuários, 500 apps e 20 ambientes ligados ao mesmo tempo, em uma empresa.
- Q: Quem pode excluir um app? → A: Somente o admin. O user não tem autonomia: toda criação e manutenção de apps (criar, mover, pausar/retomar manualmente, excluir, liberar bloqueio) é feita pelo admin; o user apenas vê a lista dos seus ambientes e os abre para trabalhar com a IA.
- Q: O que acontece quando alguém entra pela primeira vez sem estar em nenhuma área? → A: O usuário é criado automaticamente no primeiro login com perfil user e sem áreas, e vê uma tela vazia com a mensagem "Nenhuma área de trabalho". O admin o encontra na lista de usuários para adicioná-lo a uma área; não há notificação nem fluxo de aprovação.
- Q: Como o admin é definido? → A: O primeiro admin é indicado na instalação (pelo e-mail do login corporativo); depois, qualquer admin pode promover ou rebaixar outros usuários na própria plataforma.
- Q: Como o endereço público de cada app é definido? → A: É gerado automaticamente como nome do app + sufixo de domínio da empresa (ex.: `controle-despesas.<sufixo>`). O sufixo é configurável pelo admin (não fixo em Receita ou script), e o nome do app é único em toda a organização.
- Q: A plataforma deve limitar o uso da chave de IA? → A: Não na v1. A chave configurada apenas é repassada ao ambiente, sem controle de consumo; o consumo é acompanhado no provedor do modelo.
- Q: A migração dos apps do sistema anterior faz parte da v1? → A: Não. A migração será feita manualmente pelo responsável, fora da plataforma; a v1 não tem função de importação ou adoção de apps existentes.
- Q: Como o admin é avisado de problemas? → A: Somente por um painel de alertas dentro da plataforma, com contador de alertas não lidos na tela do admin; e-mail e canais externos ficam fora da v1.
- Q: Quem pode acessar o endereço de um app publicado? → A: (Revisado) Os apps publicados são desacoplados da plataforma: o Averitor apenas cria e prepara o app no destino de publicação, que passa a gerenciá-lo. A proteção de login dos apps publicados (intranet, nunca pública) é feita pela infraestrutura de publicação (hoje, o túnel do Cloudflare), fora do Averitor. O acesso ao ambiente de edição continua sendo controlado pelo Averitor pelos membros da área.
- Q: O que acontece ao excluir uma área que ainda tem apps? → A: A plataforma bloqueia a exclusão até que todos os apps da área sejam movidos ou excluídos pelo admin.
- Q: Os arquivos do ambiente são mantidos quando ele é pausado ou desligado? → A: Sim, de forma imperativa. Todos os dados do ambiente ficam em armazenamento persistente próprio do app, até o admin excluí-lo. Ao reabrir, o user vê exatamente a mesma tela que deixou (arquivos, abas abertas, conversa com a IA, configurações e extensões), sem que o ambiente seja recriado do zero.
- Q: A plataforma faz backup dos volumes dos ambientes? → A: Não na v1. O backup fica por conta da infraestrutura da empresa; a plataforma guarda todos os dados dos ambientes em um local único e documentado para facilitar a inclusão no backup.
- Q: O que acontece ao tentar abrir um ambiente quando o máximo de ambientes ligados já foi atingido? → A: A plataforma recusa a abertura com a mensagem "Sem capacidade no momento, tente em alguns minutos" e gera um alerta no painel do admin; não há fila nem pausa automática de outros ambientes.
- Q: O que a Receita pode limitar em cada ambiente? → A: Apenas recursos do ambiente (memória, CPU e espaço em disco). O TTL é sempre global, configurado pelo admin, e não varia por Receita.
- Q: As instruções da Receita para a IA (AGENTS.md) podem ser alteradas dentro do ambiente? → A: Não. Ficam protegidas contra alteração pelo usuário e pela IA e são reaplicadas a cada abertura do ambiente, a partir da versão atual da Receita do app.
- Q: Quem só vê um app publicado precisa de cadastro no Averitor? → A: (Revisado) Não se aplica: o acesso aos apps publicados não passa pelo Averitor. Cadastros automáticos só ocorrem no primeiro login na plataforma, o que mantém aberta a possibilidade de login local no futuro.
- Q: Por quanto tempo o registro de auditoria é guardado? → A: O padrão é 12 meses, configurável pelo admin em uma tela de configurações; registros mais antigos são apagados automaticamente.
- Q: Várias pessoas da mesma área compartilham um único ambiente ou cada uma tem o seu? → A: Existe um único ambiente de edição por app, compartilhado pela área, com bloqueio de uso: somente uma pessoa pode abri-lo por vez. O bloqueio é liberado quando a pessoa fecha a janela do editor.
- Q: Como funciona o TTL e o terminal? → A: O sistema identifica janelas abertas do ambiente. O TTL (horas, global) só começa a contar depois que a última janela (editor ou terminal) é fechada; ao fim dele sem nova abertura o ambiente é desligado. Abrir de novo cancela a contagem. O terminal do container está disponível pelo navegador, conta como janela para o TTL e não entra no bloqueio.
- Q: Quem pode abrir o terminal do container? → A: O admin sempre; os membros da área somente nos apps em que o admin liberar o terminal.
- Q: O que acontece com uma janela aberta e parada? → A: Existe um limite global de inatividade da janela, configurável pelo admin. Ao ser ultrapassado sem nenhuma atividade da pessoa, a janela (editor ou terminal) é tratada como fechada: o bloqueio do editor é liberado e a contagem do TTL começa.
- Q: O ambiente fica ligado ou desligado depois que o app é criado? → A: Já nasce desligado ("Em pausa"): a criação prepara o ambiente e o armazenamento, mas não o liga; ele sobe na primeira abertura, com a mensagem "Acordando seu ambiente". Criar apps não consome memória nem o limite de ambientes ligados.
- Q: A plataforma oferece serviços de apoio (banco de dados, arquivos, segredos) aos apps publicados? → A: Não na v1. Cada app é autocontido: as instruções da Receita (AGENTS.md) orientam a IA a usar banco de dados local e a declarar no repositório, na definição de publicação do app, as variáveis de ambiente e o volume persistente. O admin informa os valores das variáveis no destino de publicação (hoje, o Coolify). Melhorias ficam para depois.
- Q: O que muda em um app existente quando o admin o atualiza para uma nova versão da Receita? → A: Somente as instruções da IA, a configuração do ambiente de edição e os limites de recursos. A estrutura inicial de pastas e a configuração de publicação valem só na criação e não são alteradas em apps existentes.
- Q: Onde ficam o endereço, o nome do modelo e a chave da IA? → A: Somente na organização, em uma única configuração para todos os apps; nem a Receita nem o app têm configuração de modelo própria na v1.
- Q: Que informações de operação o admin vê sobre os ambientes? → A: Estado de cada ambiente, quem o está usando, contador de ambientes ligados em relação ao máximo, início do TTL de cada um, e também consumo de memória, CPU e disco de cada ambiente e do servidor, com histórico.
- Q: Por quanto tempo o histórico de consumo de memória, CPU e disco é guardado? → A: 7 dias; dados mais antigos são apagados automaticamente.
- Q: Em qual provedor de repositório cada área é espelhada quando há mais de um? → A: A área é espelhada em um provedor somente quando o primeiro app dela é criado nesse provedor; a partir daí, seus membros são mantidos sincronizados ali. (Revisado: vale apenas para o Gitea.)
- Q: O que acontece ao excluir uma Receita usada por apps existentes? → A: A exclusão é bloqueada enquanto houver apps usando a Receita; o admin precisa antes excluir esses apps ou atualizá-los para outra Receita.
- Q: O que acontece quando o admin precisa entrar no editor de um app em uso por um user? → A: O admin pode assumir o editor na hora; o user é desconectado com o aviso "O administrador assumiu este ambiente" e todo o trabalho fica preservado.
- Q: Qual nível de acessibilidade as telas do Averitor devem atender? → A: WCAG 2.1 nível AA nas telas do Averitor (não se aplica ao editor nem aos apps publicados).
- Q: Quais integrações precisam funcionar de fato na v1? → A: Gitea e GitHub como origens de repositório e Coolify como destino de publicação. Publicação via SSH e outras integrações ficam para depois, com a plataforma preparada para recebê-las.
- Q: Colaboradores precisam de conta própria no GitHub quando o repositório fica lá? → A: Não. No GitHub, a plataforma usa uma credencial da organização para ler e enviar o código; a autoria de cada alteração continua sendo de quem a fez; as áreas não são espelhadas em equipes do GitHub. O espelhamento de áreas vale apenas para o Gitea.
- Q: O auto-approve total da IA (como no sistema anterior) deve ser mantido? → A: Configurável por Receita. O padrão aprova automaticamente ler, editar e testar, e exige aprovação para comandos destrutivos ou de rede fora da lista permitida; o admin pode liberar aprovação automática total por Receita.
- Q: Deve haver carência antes de liberar o bloqueio do editor depois que a pessoa fecha a janela? → A: Sim. Carência global configurável pelo admin, com padrão de 5 minutos (como no sistema anterior); durante a carência só a mesma pessoa pode reabrir o editor.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Criar um app a partir de uma Receita (Priority: P1)

O admin (em nome da área) escolhe uma "Receita" (ex.: "Painel interno", "Formulário de cadastro"), informa o nome do app e escolhe a área a partir de uma lista, e em poucos minutos o ambiente fica pronto para a área: repositório criado, ambiente de edição com IA disponível no navegador e endereço de publicação reservado. O user não cria apps.

**Why this priority**: É o fluxo central e o único que entrega valor de ponta a ponta. Sem ele não há produto. Substitui os scripts fixos por etapas nativas da plataforma.

**Independent Test**: Um admin cria um app usando uma Receita padrão para uma área e um user dessa área consegue abrir o ambiente de edição, com o repositório inicial e as instruções da IA já presentes.

**Acceptance Scenarios**:

1. **Given** uma Receita publicada e um admin autenticado, **When** o admin informa nome do app e escolhe a área em uma lista, **Then** a plataforma cria o repositório, provisiona o ambiente de edição, reserva o endereço do app e exibe o progresso em linguagem simples até ficar "Pronto para usar" com o ambiente desligado ("Em pausa"), que sobe na primeira abertura.
2. **Given** um nome de app já existente na organização, **When** o admin tenta criar, **Then** a plataforma informa o conflito antes de iniciar qualquer etapa e sugere reutilizar o app existente ou escolher outro nome.
3. **Given** que uma etapa de provisionamento falha (ex.: repositório criado, mas publicação indisponível), **When** o admin vê o resultado, **Then** a plataforma mostra qual etapa falhou em linguagem simples, mantém o que já foi criado e permite "Tentar novamente" a partir da etapa que falhou, sem duplicar recursos.
4. **Given** um app em criação, **When** o admin fecha a página e volta depois, **Then** o progresso continua visível e o processo não é interrompido.
5. **Given** um usuário com perfil user, **When** acessa a plataforma, **Then** não encontra nenhuma opção de criar, excluir ou mover apps.

---

### User Story 2 - Trabalhar no app com IA e publicar (Priority: P1)

O colaborador abre o ambiente de edição pelo navegador, conversa com o assistente de IA em português para construir o app, salva o trabalho no repositório e o app é publicado automaticamente no endereço reservado. Diferentes pessoas da mesma área podem trabalhar no mesmo app, uma de cada vez: o ambiente do app é único e só uma pessoa o usa por vez.

**Why this priority**: É o motivo de existir dos workspaces. Sem publicação e sem colaboração de mais de uma pessoa, a solução não substitui o fluxo atual.

**Independent Test**: Em um app criado, um usuário pede uma alteração à IA, salva, e vê a mudança no endereço publicado; um segundo usuário da mesma área, depois que o primeiro sai, abre o mesmo app e enxerga o mesmo conteúdo e histórico.

**Acceptance Scenarios**:

1. **Given** um workspace pronto, **When** o usuário abre o app, **Then** o ambiente de edição carrega em português, com as instruções da Receita já aplicadas ao assistente de IA e a chave de IA da organização já configurada, sem que o usuário veja ou digite a chave.
2. **Given** um envio de alterações ao repositório feito pelo assistente de IA conforme as instruções da Receita, **When** o repositório recebe o envio, **Then** a publicação é disparada automaticamente, o app publicado reflete a nova versão e o resultado (sucesso ou falha) fica visível para o usuário.
3. **Given** dois usuários da mesma área com acesso ao app, **When** usam o app em momentos diferentes e salvam alterações, **Then** cada alteração é registrada com o nome de quem a fez, não do usuário que criou o workspace.
4. **Given** um app que uma pessoa está usando, **When** outra pessoa da área tenta abri-lo, **Then** a plataforma não abre o ambiente e informa quem está usando ("Em uso por Fulano") e desde quando.
5. **Given** um app em uso, **When** a pessoa fecha a janela do editor, **Then** o bloqueio é liberado após a carência configurada (padrão de 5 minutos), e o ambiente só é desligado quando o TTL configurado passar sem nenhuma janela (editor ou terminal) aberta.
6. **Given** um usuário sem acesso à área, **When** tenta abrir o app, **Then** o acesso é negado.
7. **Given** um ambiente aberto, **When** o usuário ou a IA tenta alterar ou apagar as instruções da Receita (AGENTS.md), **Then** a alteração é impedida ou desfeita, e as instruções da Receita continuam valendo.

---

### User Story 3 - Administrar Receitas (Priority: P1)

O administrador define uma "Receita" que reúne: origem do repositório (Gitea ou GitHub), destino de publicação (Coolify na v1), instruções para a IA (arquivo de regras e estrutura inicial de pastas), configuração do ambiente de edição/IDE (idioma, tema, extensões, itens ocultos) e limites de recursos do ambiente (memória, CPU e disco). Depois publica a Receita para determinadas áreas.

**Why this priority**: A Receita substitui os templates duplicados e é o mecanismo de governança: define o que pode ser criado pelo admin e sob quais regras.

**Independent Test**: O administrador cria uma Receita, a disponibiliza para uma área e confirma que um app criado por ele para essa área segue exatamente as instruções, estrutura inicial e configurações da Receita.

**Acceptance Scenarios**:

1. **Given** um administrador autenticado, **When** cria ou edita uma Receita, **Then** pode escolher a origem do repositório e o destino de publicação entre as opções disponíveis, sem editar scripts.
2. **Given** uma Receita atualizada, **When** novos apps são criados, **Then** usam a versão mais recente; apps já existentes continuam na versão com que foram criados até serem explicitamente atualizados.
3. **Given** uma Receita não disponibilizada para uma área, **When** o admin cria um app para essa área, **Then** a Receita não aparece como opção.
4. **Given** a chave de IA configurada na organização, **When** o administrador a visualiza depois de salva, **Then** ela aparece mascarada e nunca é exibida a usuários finais.

---

### User Story 4 - Login único e acesso por área (Priority: P2)

Usuários entram com o login corporativo existente (hoje Gitea, que delega ao Google). O mesmo login garante acesso ao repositório do app. O acesso é concedido por área/organização e não depende de quem criou o workspace.

**Why this priority**: Essencial para uso real e segurança, mas o fluxo P1 pode ser demonstrado com um único provedor e um administrador antes de refinar permissões.

**Independent Test**: Um usuário entra pelo login corporativo, vê apenas os apps das áreas a que pertence e consegue salvar alterações no repositório sem digitar nenhuma credencial adicional.

**Acceptance Scenarios**:

1. **Given** um usuário que pertence à área "Financeiro", **When** entra na plataforma, **Then** vê apenas os apps da área "Financeiro".
2. **Given** um usuário removido de uma área pelo admin no Averitor, **When** ele tenta acessar novamente, **Then** o acesso ao ambiente e ao repositório é revogado.
3. **Given** que o provedor de login e o de repositório são o mesmo serviço, **When** o usuário entra, **Then** não há segundo passo de vínculo de conta para poder salvar alterações.
4. **Given** um novo provedor de login compatível com o padrão OIDC, **When** o administrador o configura, **Then** os usuários podem entrar por ele sem alterar o restante da plataforma.
5. **Given** uma pessoa que entra pela primeira vez e não pertence a nenhuma área, **When** o login é concluído, **Then** ela é criada como user sem áreas, vê uma tela vazia com "Nenhuma área de trabalho" e não acessa nenhum app até o admin adicioná-la a uma área.

---

### User Story 5 - Organizar apps por organização e pasta (Priority: P2)

Apps são agrupados por organização/área e, dentro dela, por pastas. O admin escolhe a área numa lista (nunca digitando) ao criar o app. O user vê seus apps organizados de forma simples com estado claro (Pronto, Em pausa, Criando, Com problema).

**Why this priority**: Elimina o erro manual de digitar a organização e organiza o crescimento, mas depende do fluxo básico já existir.

**Independent Test**: O admin cria apps em duas pastas diferentes e os encontra agrupados corretamente; ao tentar criar, não consegue informar uma área que não existe.

**Acceptance Scenarios**:

1. **Given** as áreas cadastradas, **When** o admin cria um app, **Then** só pode escolher áreas existentes.
2. **Given** apps em várias pastas, **When** o user abre a lista, **Then** vê os seus apps agrupados com nome, estado e endereço publicado.
3. **Given** um app criado na área errada, **When** o admin o move para outra área, **Then** o acesso e o repositório passam a refletir a nova área sem recriar o app.

---

### User Story 6 - Desligar e retomar o ambiente após o fechamento (TTL) (Priority: P2)

A plataforma identifica quando há uma janela do ambiente aberta (editor ou terminal). Quando a última janela é fechada, começa a contagem do TTL (tempo configurável, em horas). Se o TTL passar sem que ninguém abra o ambiente de novo, ele é desligado para liberar memória do servidor e retomado automaticamente quando alguém o abre.

**Why this priority**: Direto ligado ao objetivo de baixo custo e leveza, mas não bloqueia o MVP.

**Independent Test**: Um workspace com todas as janelas fechadas é desligado após o TTL configurado; ao ser aberto novamente, retorna com os mesmos arquivos e estado em até 60 segundos.

**Acceptance Scenarios**:

1. **Given** um workspace em que a última janela (editor ou terminal) foi fechada, **When** o TTL configurado passa sem que ninguém o abra, **Then** ele passa para "Em pausa" e libera seus recursos, sem afetar o app já publicado.
2. **Given** um workspace em pausa, **When** o usuário clica para abrir, **Then** ele é retomado com o trabalho preservado e o usuário vê uma mensagem de "Acordando seu ambiente".
3. **Given** um workspace com o TTL em contagem, **When** alguém abre o editor ou o terminal antes do fim do TTL, **Then** a contagem é cancelada e o ambiente continua ligado.
4. **Given** um workspace com pelo menos uma janela aberta e ativa (editor ou terminal), **When** o tempo passa, **Then** o TTL não é contado e o ambiente não é desligado.
5. **Given** uma janela do editor aberta e sem nenhuma atividade da pessoa além do limite de inatividade configurado, **When** o limite é ultrapassado, **Then** a janela é tratada como fechada, o bloqueio é liberado para os colegas e a contagem do TTL começa.
6. **Given** um workspace desligado pelo TTL que continha arquivos não enviados ao repositório, abas abertas e uma conversa com a IA em andamento, **When** uma pessoa o abre novamente, **Then** vê exatamente a mesma tela que deixou, com todos os arquivos, abas, conversa e configurações, sem que o ambiente seja reinstalado ou recriado.

---

### User Story 7 - Interface simples, em português, com a marca da empresa (Priority: P2)

Existem dois perfis: **admin** e **user**. O admin vê a tela completa da plataforma, com o nome e o logotipo do Averitor (logotipo ainda a definir) e a referência ao nome e logotipo da empresa usuária. O user vê uma tela simples que apenas lista os seus ambientes, com o logotipo da empresa. O admin dispõe de uma tela de customização de marca (nome, logotipo, cores e textos da empresa). Toda a experiência usa linguagem simples e é traduzida nativamente (pt-BR primeiro; outros idiomas adicionáveis). O visual segue Material Design com tema escuro.

**Why this priority**: Diferencial de produto e requisito de adoção por leigos, mas pode ser aplicado sobre o fluxo já funcional.

**Independent Test**: Trocar o idioma e a marca nas configurações e verificar que todas as telas de usuário refletem a mudança sem alterar código.

**Acceptance Scenarios**:

1. **Given** o idioma da organização definido como pt-BR, **When** o usuário usa qualquer tela, **Then** todos os textos, mensagens de erro e e-mails estão em pt-BR.
2. **Given** um admin que altera nome, logotipo e cores na tela de customização de marca, **When** um user recarrega a plataforma, **Then** vê a nova identidade da empresa.
3. **Given** um usuário com perfil user, **When** acessa a plataforma, **Then** vê uma tela simples que lista apenas os seus ambientes, com o logotipo da empresa, e pode somente abrir os seus apps (um ambiente em pausa é retomado automaticamente ao abrir).
4. **Given** um usuário com perfil admin, **When** acessa a plataforma, **Then** vê a tela completa com o nome e logotipo do Averitor e o nome e logotipo da empresa usuária.
5. **Given** qualquer perfil, **When** usa qualquer tela, **Then** o visual segue Material Design em tema escuro.

---

### User Story 8 - Usar GitHub como repositório (Priority: P3)

O administrador habilita, além do Gitea, o GitHub como origem de repositório. Cada Receita escolhe a origem (Gitea ou GitHub); o destino de publicação na v1 é o Coolify. Outros destinos (ex.: servidor via SSH) ficam para versões futuras.

**Why this priority**: Necessário para o produto ser genérico, mas o par atual cobre o uso da empresa.

**Independent Test**: Criar duas Receitas com combinações diferentes e confirmar que ambas geram apps funcionais sem alterar a plataforma.

**Acceptance Scenarios**:

1. **Given** uma Receita com origem "GitHub" e destino "Coolify", **When** um app é criado, **Then** o repositório é criado no GitHub e o app é publicado no Coolify a partir dele.
2. **Given** credenciais inválidas de uma origem ou destino, **When** o administrador testa a conexão, **Then** recebe uma mensagem clara sem precisar criar um app de teste.

---

### User Story 9 - Detecção básica de segredos expostos nos apps (Priority: P2)

Um verificador automatizado analisa periodicamente os repositórios dos apps criados por usuários comuns e sinaliza segredos expostos no código (ex.: chaves, senhas, tokens), apresentando um resumo por app aos administradores. A análise ampla de vulnerabilidades (dependências, revisão por agente de IA) fica fora da v1.

**Why this priority**: Importante para governança, porque os autores são leigos; entra na v1 em versão básica, mas é complementar ao fluxo principal.

**Independent Test**: Introduzir um segredo de teste em um repositório e confirmar que a plataforma o sinaliza ao administrador.

**Acceptance Scenarios**:

1. **Given** um app com um segredo exposto no código, **When** a verificação é executada, **Then** o app aparece com alerta de gravidade alta ao admin.
2. **Given** um app sem achados, **When** a verificação é executada, **Then** o app aparece como "Sem alertas" com data da última análise.

---

### Edge Cases

- O serviço de repositório ou de publicação está fora do ar durante a criação: a etapa fica pendente/falha de forma explícita e pode ser retomada, sem recursos órfãos ou duplicados.
- O admin digita ou seleciona um nome de app com caracteres inválidos ou muito longo: a plataforma sugere um nome válido antes de iniciar.
- Dois admins iniciam a criação do mesmo app ao mesmo tempo: apenas um é criado e o outro é avisado.
- Duas pessoas tentam abrir o mesmo app ao mesmo tempo: apenas uma obtém o bloqueio e a outra vê "Em uso por Fulano".
- O admin assume o editor de um app em uso: o user é desconectado com o aviso "O administrador assumiu este ambiente", o trabalho fica preservado e o bloqueio passa ao admin.
- A pessoa que detém o bloqueio perde a conexão ou fecha a janela sem avisar: a plataforma trata a janela como fechada, libera o bloqueio após a carência e inicia a contagem do TTL, preservando todo o trabalho.
- O terminal do ambiente está aberto enquanto outra pessoa detém o bloqueio do editor: o terminal não é bloqueado, mas mantém o ambiente ligado e impede o início do TTL enquanto estiver aberto.
- O usuário é removido da área com o workspace aberto: a sessão perde acesso ao repositório e ao ambiente.
- O workspace é excluído pelo admin: ele escolhe manter ou remover o repositório e a publicação; nada é removido sem confirmação explícita.
- Servidor sem recursos suficientes para novo workspace: a plataforma recusa a abertura com a mensagem "Sem capacidade no momento, tente em alguns minutos" e gera um alerta no painel do admin.
- A chave de IA da organização é inválida ou esgotou o limite: o usuário vê mensagem simples e um alerta aparece no painel de alertas do admin.
- Falha de rede do usuário durante o uso do ambiente: o trabalho não salvo é preservado e a sessão pode ser retomada.
- Um app é publicado com falha: o app anterior continua no ar (se existir) e o usuário é avisado.
- A plataforma Averitor fica fora do ar (atualização ou reinício): os apps publicados continuam funcionando normalmente, pois são gerenciados pelo destino de publicação e não dependem do Averitor; só os ambientes de edição ficam indisponíveis.

## Requirements *(mandatory)*

### Functional Requirements

**Provisionamento**

- **FR-001**: A plataforma DEVE executar a criação de um app como um processo de etapas nativas e ordenadas (validar, criar repositório, configurar acesso, criar ambiente de edição, configurar publicação, primeira publicação), cada uma com estado visível (pendente, em andamento, concluída, falhou); ao terminar, o ambiente de edição DEVE ficar desligado ("Em pausa"), sem ocupar memória nem o limite de ambientes ligados.
- **FR-002**: A criação de repositório e a criação/publicação do app DEVEM ser capacidades genéricas da plataforma, selecionáveis por Receita, e não lógica específica de cada modelo.
- **FR-003**: Cada etapa DEVE ser idempotente: repetir uma etapa reutiliza o que já existe e não gera duplicidade.
- **FR-004**: Em caso de falha, a plataforma DEVE permitir retomar a partir da etapa que falhou, preservando o que foi criado e exibindo o motivo em linguagem simples.
- **FR-005**: A v1 DEVE suportar Gitea e GitHub como origens de repositório e Coolify como destino de publicação, e DEVE permitir adicionar novas origens e destinos (ex.: SSH) no futuro sem alterar as Receitas existentes.
- **FR-006**: A plataforma DEVE configurar automaticamente, no repositório, o acesso do ambiente de edição à publicação (chave de implantação) e o gatilho que dispara a publicação quando o código é enviado ao repositório, sem botão de publicação manual para o usuário.
- **FR-006a**: As instruções da Receita para a IA DEVEM orientar quando e como enviar as alterações ao repositório (e, portanto, publicar); a plataforma DEVE exibir ao usuário o resultado da última publicação de cada app.
- **FR-006b**: A plataforma NÃO DEVE gerenciar banco de dados, armazenamento de arquivos nem variáveis secretas dos apps publicados na v1. As instruções da Receita DEVEM orientar a IA a criar apps autocontidos (banco de dados local e definição de publicação com variáveis de ambiente e volume persistente declarados no repositório); o admin informa os valores das variáveis diretamente no destino de publicação.

**Receitas e governança**

- **FR-007**: A plataforma DEVE oferecer o conceito de Receita contendo: configuração de repositório, configuração de publicação, instruções da IA (incluindo arquivo AGENTS.md e estrutura inicial de pastas), configuração do ambiente de edição, política de aprovação de ações da IA e limites de recursos do ambiente (memória, CPU e espaço em disco).
- **FR-008**: Receitas DEVEM ser versionadas; apps existentes DEVEM manter a versão original até o admin atualizá-los explicitamente. A atualização de um app existente DEVE alterar apenas as instruções da IA, a configuração do ambiente de edição e os limites de recursos; a estrutura inicial de pastas e a configuração de publicação valem só na criação e NÃO DEVEM ser alteradas. O admin DEVE também poder trocar a Receita de um app existente, com o mesmo alcance (instruções da IA, ambiente de edição e limites).
- **FR-009**: Administradores DEVEM poder disponibilizar cada Receita apenas para áreas específicas.
- **FR-009a**: A exclusão de uma Receita usada por apps existentes DEVE ser bloqueada; a plataforma DEVE informar quais apps precisam ser excluídos ou atualizados para outra Receita antes.
- **FR-010**: As instruções para a IA definidas na Receita DEVEM ser aplicadas ao ambiente na criação e reaplicadas a cada abertura, a partir da versão da Receita associada ao app; DEVEM ficar protegidas contra alteração ou remoção pelo usuário e pela IA dentro do ambiente.
- **FR-011**: As chaves de acesso a modelos de IA DEVEM ser definidas por administradores (uma única configuração por organização, com endereço, nome do modelo, chave e características do modelo (como janela de contexto e suporte a imagens); a Receita não a sobrescreve), armazenadas de forma protegida, repassadas ao ambiente de edição sem controle de consumo pela plataforma na v1, e nunca exibidas na interface ao usuário final nem registradas em logs.
- **FR-012**: O sistema DEVE suportar modelos de IA acessados por endereço e chave compatíveis com o padrão de API OpenAI.
- **FR-013**: O ambiente de edição (IDE web e assistente de IA) DEVE ser substituível por outro, alterando apenas a configuração da Receita.
- **FR-013a**: A Receita DEVE definir a política de aprovação de ações da IA. O padrão DEVE aprovar automaticamente ler, editar e testar, e DEVE exigir aprovação do usuário para comandos destrutivos ou de rede fora de uma lista permitida; o admin PODE, por Receita, liberar aprovação automática total (como no sistema anterior), ciente do risco.

**Acesso, identidade e propriedade**

- **FR-014**: A plataforma DEVE autenticar usuários por login único via provedor OIDC configurável, com Gitea como primeiro provedor.
- **FR-014a**: No primeiro login, a plataforma DEVE criar automaticamente o usuário com perfil user e sem áreas; enquanto não pertencer a uma área, o usuário DEVE ver apenas uma tela vazia com a mensagem "Nenhuma área de trabalho". O admin DEVE poder ver todos os usuários que já entraram e adicioná-los a áreas.
- **FR-014b**: O admin DEVE poder configurar os domínios de e-mail autorizados a entrar na plataforma; logins de outros domínios DEVEM ser recusados antes de qualquer criação de usuário (comportamento já existente no sistema anterior, que restringe o login ao domínio da empresa).
- **FR-015**: O acesso a apps DEVE ser concedido por área/organização e por grupos de pessoas, e não pelo criador do workspace; o criador é apenas registrado como informação histórica.
- **FR-015a**: A plataforma DEVE ter exatamente dois perfis nesta versão: **admin** e **user**; perfis adicionais estão fora do escopo da v1. Toda criação e manutenção de apps, áreas, Receitas e conexões é exclusiva do admin; o user apenas vê e abre os seus ambientes (e o terminal, quando liberado pelo admin).
- **FR-015b**: As áreas e seus membros DEVEM ser cadastrados e mantidos no Averitor; a plataforma DEVE criar a organização e a equipe correspondentes no Gitea somente quando o primeiro app da área for criado nele, e a partir daí DEVE mantê-las sincronizadas, incluindo adicionar e remover membros. No GitHub, as áreas NÃO DEVEM ser espelhadas: a plataforma DEVE acessar os repositórios com uma credencial da organização, sem exigir conta pessoal dos colaboradores, e o controle de acesso fica no Averitor.
- **FR-015c**: O primeiro admin DEVE ser indicado na instalação pelo e-mail do login corporativo; admins DEVEM poder promover ou rebaixar outros usuários na plataforma, e a plataforma DEVE impedir o rebaixamento do último admin.
- **FR-016**: Alterações salvas no repositório DEVEM ser atribuídas à pessoa que realmente as fez, mesmo quando várias pessoas usam o mesmo workspace em momentos diferentes.
- **FR-017**: O mesmo login DEVE garantir acesso ao repositório do app sem passos adicionais de vínculo para o usuário final.
- **FR-018**: A remoção de uma pessoa de uma área DEVE revogar o acesso ao ambiente e ao repositório (inclusive a equipe no Gitea, quando houver) em até 5 minutos.
- **FR-019**: Cada app DEVE rodar em ambiente isolado dos demais apps e de outras áreas; um ambiente NUNCA DEVE ser alcançável por outro ambiente ou app, nem sem autenticação pela rede interna do servidor.

**Organização e experiência do usuário**

- **FR-020**: Apps DEVEM ser organizados por organização/área e por pastas dentro delas.
- **FR-021**: A criação de app, feita apenas pelo admin, DEVE pedir apenas nome do app e escolha em lista (área, Receita, pasta); nenhuma organização ou área pode ser digitada livremente.
- **FR-022**: Usuários com perfil user DEVEM ver uma tela simples que lista apenas os seus ambientes (com estado) e permite somente abri-los, exibindo o logotipo da empresa; criar, mover, excluir e pausar/retomar manualmente NÃO DEVEM estar disponíveis ao user; o terminal só aparece nos apps em que o admin o liberou (FR-026g).
- **FR-023**: A plataforma DEVE ter internacionalização nativa; pt-BR DEVE estar completo no lançamento e outros idiomas DEVEM poder ser adicionados sem alterar código.
- **FR-024**: A plataforma DEVE oferecer ao admin uma tela de customização de marca para configurar nome, logotipo, cores e textos da empresa por organização.
- **FR-024a**: A tela do admin DEVE exibir o nome e o logotipo do Averitor (logotipo ainda a definir) e a referência ao nome e logotipo da empresa usuária; a tela do user DEVE exibir apenas o logotipo da empresa.
- **FR-024b**: Todas as telas DEVEM seguir Material Design e usar tema escuro.
- **FR-024c**: As telas do Averitor DEVEM atender ao nível AA da WCAG 2.1 (contraste adequado no tema escuro, navegação completa por teclado e textos alternativos para leitores de tela); o requisito não se aplica ao editor nem aos apps publicados.
- **FR-025**: Mensagens ao usuário DEVEM usar linguagem não técnica e indicar o próximo passo possível.

**Ciclo de vida e recursos**

- **FR-026**: A plataforma DEVE identificar quando há uma janela do ambiente aberta (editor ou terminal) e, ao fechar a última janela, DEVE iniciar a contagem do TTL; ao fim do TTL sem nova abertura, o ambiente DEVE ser desligado (estado "Em pausa") e, ao ser aberto por alguém, DEVE ser retomado automaticamente. Enquanto houver qualquer janela aberta e ativa, o TTL NÃO DEVE ser contado; abrir o ambiente durante a contagem DEVE cancelá-la.
- **FR-026a**: Cada app DEVE ter um único workspace compartilhado pela área, com bloqueio de uso do editor: somente uma pessoa pode abrir o editor por vez, e as demais DEVEM ver quem o está usando e desde quando. O admin DEVE poder assumir o editor a qualquer momento; nesse caso o user que o usava DEVE ser desconectado com o aviso "O administrador assumiu este ambiente", sem perda de trabalho.
- **FR-026b**: O bloqueio do editor DEVE ser liberado quando a pessoa fecha a janela do editor, quando a conexão é perdida ou quando a janela fica sem atividade da pessoa além do limite de inatividade da janela (FR-026h), caso em que a janela é tratada como fechada. Após o fechamento, o bloqueio DEVE ser mantido por uma carência global configurável pelo admin (padrão de 5 minutos), durante a qual somente a mesma pessoa pode reabrir o editor; terminada a carência, o bloqueio é liberado. O terminal do ambiente NÃO DEVE fazer parte do bloqueio, mas, enquanto estiver aberto e ativo, DEVE manter o ambiente ligado e impedir o início do TTL.
- **FR-026c**: Administradores DEVEM poder configurar o TTL em horas (valor global, igual para todas as Receitas), liberar manualmente o bloqueio de um app e pausar ou retomar manualmente um workspace.
- **FR-026d**: Todos os dados do ambiente (arquivos, estado do editor, abas, conversa com a IA, configurações e extensões) DEVEM ficar em armazenamento persistente próprio do app e sobreviver a pausa, desligamento por TTL e reinicialização do servidor; só a exclusão do app pelo admin (FR-028) pode apagá-los. O ambiente NUNCA DEVE ser recriado do zero ao ser retomado.
- **FR-026e**: A plataforma DEVE guardar os dados persistentes de todos os ambientes em um local único e documentado, para que a empresa os inclua em seu backup; backup e restauração feitos pela plataforma estão fora da v1.
- **FR-026f**: Ao atingir o número máximo de ambientes ligados configurado pelo admin, a plataforma DEVE recusar a abertura de novos ambientes com uma mensagem simples e gerar um alerta no painel do admin, sem fila e sem pausar outros ambientes automaticamente.
- **FR-026g**: A plataforma DEVE oferecer acesso ao terminal do ambiente pelo navegador, com a mesma autenticação da plataforma. O admin DEVE sempre poder abrir o terminal; os membros da área DEVEM poder abri-lo somente nos apps em que o admin liberou essa opção, e a opção do terminal NÃO DEVE aparecer ao user nos demais apps.
- **FR-026h**: O admin DEVE poder configurar, em valor global, o limite de inatividade da janela; ao ser ultrapassado, a janela (editor ou terminal) DEVE ser tratada como fechada, liberando o bloqueio do editor e iniciando a contagem do TTL quando não restar nenhuma outra janela.
- **FR-027**: Pausar um workspace NÃO DEVE afetar o app já publicado.
- **FR-028**: Somente o admin DEVE poder excluir um app ou workspace; a exclusão DEVE exigir confirmação e DEVE permitir ao admin escolher se mantém ou remove repositório e publicação.
- **FR-028a**: A exclusão de uma área que ainda tem apps DEVE ser bloqueada; a plataforma DEVE informar quais apps precisam ser movidos ou excluídos antes.

**Segurança e auditoria**

- **FR-029**: A plataforma DEVE registrar em trilha de auditoria: criação, alteração, pausa, retomada, exclusão de apps, mudanças de Receitas e de acesso, indicando quem e quando.
- **FR-029a**: O prazo de retenção do registro de auditoria DEVE ser 12 meses por padrão e configurável pelo admin em uma tela de configurações da plataforma; registros mais antigos que o prazo DEVEM ser apagados automaticamente.
- **FR-030**: A plataforma DEVE analisar periodicamente os repositórios dos apps em busca de segredos expostos (chaves, senhas, tokens) e apresentar um resumo por app ao admin; análise de dependências vulneráveis e revisão por agente de IA estão fora da v1.
- **FR-030a**: A plataforma DEVE avisar o admin de problemas (chave de IA inválida, falha de publicação, segredo exposto, falta de capacidade) exclusivamente por um painel de alertas na plataforma, com contador de alertas não lidos; e-mail e canais externos estão fora da v1.
- **FR-030b**: A plataforma DEVE oferecer ao admin um painel de operação com: estado de cada ambiente, quem o está usando e desde quando, número de ambientes ligados em relação ao máximo, início da contagem do TTL de cada ambiente, e consumo de memória, CPU e disco de cada ambiente e do servidor, com histórico dos últimos 7 dias (dados mais antigos são apagados automaticamente). A coleta dessas métricas NÃO DEVE fazer a plataforma ultrapassar o limite de memória do SC-005.

**Distribuição e operação**

- **FR-031**: A plataforma DEVE poder ser instalada e operada pela própria empresa cliente (self-hosted), sem depender de serviços externos de terceiros da plataforma.
- **FR-032**: A v1 DEVE operar para uma única empresa, mas todos os dados e configurações DEVEM ser associados a uma organização, de modo que a operação de várias organizações independentes na mesma instalação possa ser habilitada depois sem migração que quebre os dados existentes.
- **FR-033**: A plataforma DEVE funcionar por trás de túnel/proxy reverso que só exponha tráfego web (TCP), sem exigir portas UDP nem conexões diretas.
- **FR-034**: A plataforma DEVE expor cada workspace sob endereço próprio. O endereço do app publicado DEVE ser gerado automaticamente como nome do app + sufixo de domínio configurável pelo admin (por organização), sem valor fixo em Receitas ou scripts, e configurado pela plataforma no destino de publicação; nomes de app DEVEM ser únicos na organização.
- **FR-034a**: Os ambientes de edição DEVEM ser acessíveis apenas a pessoas autenticadas pelo provedor de identidade da empresa e autorizadas pela área (FR-015); a plataforma NÃO DEVE oferecer nenhuma opção de acesso público a ambientes.
- **FR-034b**: Os apps publicados DEVEM ser desacoplados da plataforma: o Averitor apenas cria e prepara o app no destino de publicação, que passa a gerenciá-lo. O Averitor NÃO DEVE ficar no caminho de acesso aos apps publicados, e a proteção de login desses apps é responsabilidade da infraestrutura de publicação.
- **FR-034c**: O destino de publicação DEVE poder estar em um servidor diferente do servidor do Averitor, e os apps publicados DEVEM continuar funcionando quando o Averitor estiver fora do ar.

### Key Entities *(include if feature involves data)*

- **Organização**: Empresa ou cliente que usa a plataforma; agrupa áreas, usuários, marca, idioma e chaves de IA.
- **Área**: Divisão interna da organização (ex.: Financeiro), cadastrada no Averitor e espelhada como organização e equipe no Gitea quando tem ao menos um app nele (no GitHub não há espelhamento); define quem acessa quais apps e quais Receitas estão disponíveis.
- **Pasta**: Agrupamento opcional de apps dentro de uma área.
- **Usuário**: Pessoa autenticada por login único, criada automaticamente no primeiro login; pode não pertencer a nenhuma área, pertence a zero ou mais áreas e tem um perfil (admin ou user).
- **Marca**: Identidade visual da organização (nome, logotipo, cores, textos), configurada pelo admin.
- **Receita**: Modelo versionado que define origem de repositório, destino de publicação, instruções da IA, estrutura inicial, configuração do ambiente de edição e limites de recursos (memória, CPU e disco).
- **App**: Produto criado a partir de uma Receita, pertencente a uma área/pasta; tem repositório, endereço publicado, estado, histórico de publicações e a indicação de se o terminal está liberado aos membros da área.
- **Workspace**: Ambiente de edição único de um App, compartilhado pela área; possui estado (criando, pronto, em pausa, com problema), janelas abertas (editor e terminal), início da contagem do TTL e bloqueio de uso do editor (pessoa que o detém e desde quando), e armazenamento persistente próprio com todos os seus dados.
- **Processo de Provisionamento**: Execução ordenada de etapas para criar/atualizar um App, com estado por etapa e motivo de falha.
- **Conexão**: Configuração de uma origem de repositório, destino de publicação ou provedor de login, com credenciais protegidas.
- **Alerta de Segurança**: Achado de análise vinculado a um App, com gravidade e data.
- **Registro de Auditoria**: Evento registrando quem fez o quê e quando.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Um admin cria um app e o ambiente fica pronto para uso em até 5 minutos, informando no máximo 3 campos.
- **SC-002**: Pelo menos 90% dos colaboradores leigos abrem o seu ambiente e concluem a primeira alteração publicada sem ajuda de terceiros (métrica de aceitação medida em piloto com usuários reais; não gera tarefa de implementação).
- **SC-003**: Zero apps criados com área/organização inválida por erro de digitação.
- **SC-004**: Ao falhar uma etapa, 100% dos casos oferecem retomada sem recursos duplicados; nas tentativas repetidas, nenhum recurso é criado em duplicidade.
- **SC-005**: A plataforma central, sem nenhum workspace ativo e com a carga máxima da v1 cadastrada (200 usuários, 500 apps), consome menos de 512 MB de memória (contra cerca de 3 GB do sistema atual).
- **SC-006**: Workspaces sem nenhuma janela aberta são desligados dentro de 2 minutos após o fim do TTL configurado e retomados em até 60 segundos, com até 20 ambientes ligados ao mesmo tempo.
- **SC-007**: Uma nova origem de repositório ou destino de publicação pode ser oferecida em uma Receita sem alterar Receitas ou apps existentes.
- **SC-008**: 100% dos textos exibidos ao usuário comum estão traduzidos no idioma da organização e a identidade visual muda sem intervenção técnica.
- **SC-009**: Após a remoção de uma pessoa de uma área, o acesso é revogado em até 5 minutos em 100% dos casos.
- **SC-010**: Segredos expostos em repositórios de apps são sinalizados ao admin em até 24 horas da alteração.
- **SC-011**: Em 100% das tentativas, um ambiente de um app não consegue alcançar o editor ou o terminal de outro app pela rede interna do servidor.
- **SC-012**: Um admin altera nome, logotipo e cores da empresa na tela de customização e vê a mudança refletida na tela do user em menos de 1 minuto, sem intervenção técnica.
- **SC-013**: Com o Averitor fora do ar, 100% dos apps publicados continuam acessíveis normalmente, e 100% das tentativas de abrir um ambiente de edição sem login ou fora da área são negadas.
- **SC-014**: Em 100% das retomadas após pausa, desligamento por TTL ou reinicialização do servidor, o ambiente reabre com o mesmo estado que foi deixado (arquivos, abas, conversa com a IA), sem reinstalação.

## Assumptions

- O público principal são colaboradores não técnicos, falantes de português brasileiro; administradores têm perfil técnico.
- O primeiro lançamento entrega o fluxo completo com Gitea (repositório e login), GitHub (repositório), Coolify (publicação) e um ambiente de edição web com assistente de IA compatível com API OpenAI; publicação via SSH e outras integrações entram depois.
- O ambiente de edição inicial da Receita padrão é o code-server (VS Code no navegador) com a extensão Zoo Code apontando para o endpoint compatível com API OpenAI da organização, como no sistema anterior; ele pode ser trocado por outro editor alterando a Receita (FR-013).
- No sistema anterior, cada app publicado usa o nome do app como subdomínio (por isso o nome precisa ser único na organização), a publicação é disparada por webhook do Gitea ao Coolify a cada push e a chave de implantação é somente leitura; a spec preserva esses comportamentos.
- O modelo conceitual de referência (plano de controle + agente no ambiente + IDE web + apps expostos por proxy) é mantido, mas a plataforma é construída do zero, sem herdar código de terceiros.
- Migração dos apps atuais do sistema anterior fica fora do escopo da v1 e será feita manualmente pelo responsável, sem função de importação na plataforma.
- A organização usa um túnel Cloudflare com domínio curinga; a plataforma não gerencia DNS nem o túnel.
- Suporte a dispositivos móveis está fora do escopo da v1 (uso em navegador de desktop).
- A v1 inclui apenas a detecção básica de segredos expostos (User Story 9); análise de dependências vulneráveis e revisão por agente de IA ficam para versões posteriores.
- O nome da aplicação é Averitor; o logotipo do Averitor ainda será definido e a tela do admin usa um espaço reservado até lá.
- Com apenas os perfis admin e user, o admin cria e mantém Receitas, áreas, conexões, apps e marca; o user não tem autonomia de criação ou manutenção e só abre os apps das áreas a que pertence.
- A definição do fluxo de cobrança/licenciamento do produto está fora do escopo desta especificação.
- A plataforma é uma intranet: nenhum ambiente é público, e o acesso a ele é definido pelos membros da área. Os apps publicados também nunca são públicos, mas a proteção de login deles é feita pela infraestrutura de publicação da empresa (hoje, túnel do Cloudflare), fora do Averitor, e pode estar em outro servidor.
- Cada workspace roda em ambiente isolado no servidor da própria empresa; a capacidade total do servidor é informada pelo admin.
- Valores padrão configuráveis pelo admin: TTL de 4 horas, limite de inatividade da janela de 60 minutos, carência do bloqueio de 5 minutos, máximo de 20 ambientes ligados, retenção de auditoria de 12 meses e histórico de métricas de 7 dias.
- O porte da v1 é de até 200 usuários cadastrados, 500 apps e 20 ambientes ligados simultaneamente; o porte poderá ser fator de dimensionamento e de precificação em uma versão comercial.
