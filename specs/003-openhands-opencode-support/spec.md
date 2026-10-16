# Feature Specification: Novos agentes de código (OpenCode e OpenHands) nas Receitas

**Feature Branch**: `003-openhands-opencode-support`

**Created**: 2026-10-09

**Status**: Approved (2026-10-09)

**Input**: User description: "Adicionar suporte ao OpenHands e ao OpenCode como agentes de código escolhíveis na Receita, além do Code-Server + Zoo Code e do Code-Server + GitHub Copilot que já existem. Objetivo: oferecer uma experiência de edição mais simples, centrada no chat e parecida com a do Lovable, para quem não precisa de uma IDE."

## Contexto

Hoje a Receita permite escolher entre dois agentes de código, ambos dentro do code-server (uma IDE completa): **Zoo Code** e **GitHub Copilot**. A análise de concorrentes mostrou que o Lovable é o mais próximo do que o Averitor oferece, e que a principal diferença é a simplicidade do editor: o usuário descreve o que quer, acompanha a conversa e revisa o resultado, sem lidar com painéis, abas e menus de uma IDE.

Esta feature acrescenta dois agentes que trazem **a própria interface, centrada no chat**: **OpenCode** e **OpenHands**. Eles passam a ser opções na mesma escolha de agente da Receita, sem mudar o restante do fluxo (Receita → repositório → ambiente → IA → publicação). Os agentes atuais continuam disponíveis e inalterados. Pelo princípio IV da constituição, trocar de agente MUST depender apenas da configuração da Receita.

## Clarifications

### Session 2026-10-09

- Q: Com OpenCode ou OpenHands, a pessoa tem só a interface de conversa ou também o code-server no mesmo ambiente? → A: Somente a interface de conversa do agente; esses ambientes não carregam o code-server.
- Q: Os agentes novos seguem a política de aprovação da Receita (o que a IA faz sozinha e o que pede confirmação)? → A: Sim; a mesma política da Receita vale para os novos agentes, traduzida para o que cada um suporta, e o que não puder ser aplicado fica bloqueado.
- Q: Um mesmo app pode ser aberto por várias pessoas ao mesmo tempo com os novos agentes? → A: Não; uma pessoa por vez, como nos agentes atuais, e a segunda recebe o aviso de ambiente em uso.
- Q: Com modelo de IA incompatível com o agente, o Averitor bloqueia a abertura ou só avisa? → A: Bloqueia a abertura quando a incompatibilidade for detectada, informando à pessoa que o admin precisa ajustar a chave de IA.
- Q: A troca de agente na Receita vale para os apps existentes ou só para os novos? → A: Segue o fluxo atual de versões da Receita: salvar a Receita com outro agente cria uma nova versão, e o admin a aplica a um app, a vários ou a todos os apps da Receita de uma vez; a troca vale na próxima abertura de cada app (substitui a resposta anterior, de que valia sozinha para todos).
- Q: Na interface de conversa, como a pessoa vê o que a IA alterou e como isso vai para o repositório? → A: A conversa mostra um resumo simples do que mudou e a pessoa confirma o envio com um botão ("Salvar no repositório"); não há envio automático.
- Q: A pessoa deve poder ver o app funcionando antes de salvar e publicar, ou a prévia fica fora desta feature? → A: Dentro do escopo, para os dois agentes: a pessoa precisa testar antes; a prévia abre em uma janela nova, como o acesso por proxy do code-server, e não em painel ao lado da conversa.
- Q: Quem inicia o app para a prévia: o Averitor ou a IA? → A: Os dois: ao clicar em "Ver o app", o Averitor inicia o app com o comando de execução definido na Receita; a IA também pode iniciá-lo por conta própria durante a conversa, dentro da política de aprovação.
- Q: O admin pode consultar a conversa e as ações da IA em um app? → A: A auditoria registra as ações da IA (comandos executados e arquivos alterados), mas o texto da conversa fica visível só para quem usa o ambiente.
- Q: A interface própria dos agentes precisa estar em pt-BR ou basta a IA responder em português? → A: A interface dos agentes novos deve seguir o idioma do Averitor; como hoje o idioma está fixo em pt-BR e não há opção, esta feature inclui uma configuração de idioma do sistema, alterável pelo admin.
- Q: Além do pt-BR, quais idiomas esta feature entrega prontos? → A: pt-BR (padrão) e inglês (en-US); outros idiomas entram depois apenas com um novo catálogo de textos.
- Q: Com quais valores de variáveis de ambiente e segredos o app roda na prévia? → A: Quem define as variáveis do ambiente é a própria pessoa que o usa, como hoje (o agente a orienta a ajustá-las manualmente); nenhum valor ou segredo da publicação (produção) é colocado no ambiente pelo Averitor.
- Q: O idioma escolhido pelo admin vale também para os ambientes com Zoo Code e GitHub Copilot (code-server)? → A: Sim; vale para todos os agentes e ambientes, inclusive code-server e Zoo Code, na próxima abertura de cada ambiente.
- Q: Como a interface própria do OpenCode e do OpenHands trata tema escuro e acessibilidade, exigidos pela constituição? → A: Exige-se tema escuro e a melhor aderência possível à acessibilidade (WCAG 2.1 AA); lacunas restantes ficam registradas como exceção documentada, revista a cada atualização do agente.
- Q: O que acontece se o "Salvar no repositório" falhar porque o repositório mudou por outro caminho? → A: O Averitor avisa em linguagem simples; a IA oferece mesclar com a versão mais recente e a pessoa confirma o resultado antes do envio; nada é sobrescrito sem ela ver.
- Q: O uso do app na janela da prévia conta como atividade para o desligamento por inatividade? → A: Sim, enquanto houver uso real do app na prévia (requisições recentes); sem uso, vale o prazo normal de inatividade.
- Q: A prévia fica em um endereço isolado do Averitor ou no mesmo endereço, como o editor? → A: No mesmo endereço do Averitor, por um endereço específico de cada ambiente que encaminha para a porta do app, como o proxy de portas do code-server e o acesso ao editor de hoje; sem domínio separado. O app da prévia não recebe a sessão do Averitor e não pode usar a API do Averitor em nome da pessoa.
- Q: Depois de "Salvar no repositório", o que a pessoa vê na conversa sobre a publicação? → A: Um aviso simples do andamento e do resultado (no ar ou falhou); em caso de falha, a IA recebe o erro para ajudar a corrigir; os detalhes técnicos seguem a liberação por app da spec 002.
- Q: Deve haver um limite de uso da IA por tarefa ou por app para agentes autônomos? → A: Não; não há limite além do que cada agente já traz por padrão e da política de aprovação da Receita.
- Q: Os agentes novos ficam disponíveis assim que a feature for liberada ou o admin precisa habilitá-los antes? → A: Todos ficam disponíveis na lista de Receitas assim que a feature for liberada, sem etapa de habilitação à parte.
- Q: Onde ficam os botões "Ver o app" e "Salvar no repositório" e o aviso de publicação? → A: Na barra fina do Averitor que já existe acima da interface do ambiente, ao lado do botão "Voltar"; nada é inserido dentro da interface do agente.
- Q: Como o Averitor define a imagem do ambiente quando o admin escolhe OpenCode ou OpenHands? → A: Cada agente tem uma imagem padrão publicada pelo Averitor, escolhida automaticamente pela escolha do agente; o campo opcional "Imagem do ambiente" da Receita pode substituí-la.
- Q: As chaves de IA já aceitas (inclusive Azure OpenAI e Foundry) devem funcionar nos dois agentes novos? → A: Paridade exigida para chaves compatíveis com a API da OpenAI; para Azure OpenAI e Foundry, o agente funciona ou a abertura é bloqueada com aviso (FR-016), e o admin é avisado antes de aplicar a troca de agente a um app com essa chave.
- Q: Se os comandos de um agente não puderem ser capturados de forma confiável, ele ainda pode ser liberado com auditoria parcial? → A: Sim: o registro de arquivos alterados é sempre obrigatório; o de comandos só quando o agente permitir captura confiável, com a lacuna documentada para o admin.
- Q: A Receita padrão e as existentes já vêm com comando e porta preenchidos para a prévia? → A: A Receita padrão já vem com o comando e a porta do app inicial que ela cria; as demais Receitas ficam sem valor até o admin preencher, e então vale a orientação do FR-023.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Admin escolhe OpenCode como agente da Receita (Priority: P1)

O admin edita uma Receita, escolhe **OpenCode** na lista de agentes e salva. Daí em diante, os apps criados a partir dela abrem em uma interface de conversa com a IA, sem a IDE completa. Quem usa o app conversa, pede mudanças e vê o que a IA alterou nos arquivos.

**Why this priority**: É a opção mais leve e a de menor risco de integração (não precisa de contêineres auxiliares), e já entrega a experiência simplificada que motivou a feature. Funciona sozinha como MVP.

**Independent Test**: Criar uma Receita com OpenCode, criar um app a partir dela, abrir o ambiente como usuário da área, pedir uma alteração simples (por exemplo, trocar um título) e confirmar que o arquivo mudou e que o envio ao repositório continua funcionando.

**Acceptance Scenarios**:

1. **Given** uma Receita aberta pelo admin, **When** ele abre a lista de agentes, **Then** vê Zoo Code, GitHub Copilot e OpenCode (e OpenHands, após a história 2), cada um com uma descrição curta em linguagem simples.
2. **Given** um app criado de uma Receita com OpenCode, **When** um membro da área abre o ambiente, **Then** a interface de conversa abre pronta para uso, já conectada à chave de IA escolhida no app, sem pedir configuração.
3. **Given** o ambiente aberto, **When** a pessoa pede uma alteração, **Then** a IA altera os arquivos do app e a conversa mostra um resumo simples do que mudou, com um botão para salvar no repositório.
4. **Given** uma conversa em andamento, **When** o ambiente é desligado por inatividade e aberto de novo, **Then** a conversa e os arquivos estão exatamente como foram deixados.
5. **Given** um app com Receita que usa o agente atual (Zoo Code ou Copilot), **When** a feature é liberada, **Then** esse app abre e funciona exatamente como antes.
6. **Given** o app em execução no ambiente, **When** a pessoa clica em "Ver o app", **Then** o app abre em uma janela nova, acessível somente a quem pode usar aquele ambiente, e ela testa o resultado antes de salvar no repositório.

---

### User Story 2 - Admin escolhe OpenHands como agente da Receita (Priority: P2)

O admin escolhe **OpenHands** na Receita. Os apps criados dela abrem em uma interface de agente autônomo: a pessoa descreve a tarefa, o agente planeja, edita arquivos, executa comandos no ambiente do app e relata o resultado, com o andamento visível na própria conversa.

**Why this priority**: Entrega uma experiência mais autônoma e próxima do Lovable, mas tem integração mais pesada (mais recursos, execução de comandos, comportamento próprio de isolamento). Vem depois do OpenCode para reduzir risco, e é independente dele.

**Independent Test**: Criar uma Receita com OpenHands, abrir um app dela e pedir uma tarefa que exija rodar um comando (por exemplo, instalar uma dependência e iniciar o app); confirmar que o agente executa apenas dentro do ambiente daquele app e que o resultado aparece na conversa.

**Acceptance Scenarios**:

1. **Given** uma Receita com OpenHands, **When** um membro da área abre o ambiente, **Then** a interface do agente abre pronta para uso, já conectada à chave de IA do app.
2. **Given** uma tarefa que exige executar comandos, **When** o agente a executa, **Then** os comandos rodam somente dentro do ambiente daquele app e nunca no servidor do Averitor, no de outros apps ou no host.
3. **Given** o agente em execução, **When** a pessoa fecha a janela, **Then** o trabalho já feito nos arquivos é preservado e o ambiente segue a regra normal de desligamento por inatividade.

---

### User Story 3 - Admin troca o agente de uma Receita sem perder trabalho (Priority: P2)

O admin muda o agente de uma Receita (por exemplo, de Zoo Code para OpenCode), o que cria uma nova versão da Receita. Os apps continuam na versão atual até o admin aplicar a nova versão a um app, a vários ou a todos os apps da Receita de uma vez; a troca vale na próxima abertura de cada app aplicado. Os arquivos e o histórico de versões dos apps permanecem; só a interface e o agente mudam.

**Why this priority**: O princípio IV exige que o ambiente seja substituível só pela Receita; sem isso, o admin teria medo de experimentar os novos agentes com apps reais.

**Independent Test**: Abrir um app com Zoo Code, fazer uma alteração e enviá-la, salvar a Receita com OpenCode, aplicar a nova versão a esse app, abrir de novo e confirmar que todos os arquivos e o repositório estão intactos e que os outros apps da Receita continuam com o agente anterior.

**Acceptance Scenarios**:

1. **Given** um app com trabalho feito, **When** o admin aplica a ele a versão da Receita com outro agente, **Then** na próxima abertura os arquivos estão idênticos e a nova interface abre normalmente.
2. **Given** a troca de agente, **When** o ambiente é aberto, **Then** a conversa do agente anterior não aparece no novo (cada agente tem a sua), mas não é apagada e volta se o admin retornar ao agente anterior.
3. **Given** uma troca de agente, **When** ela é salva, **Then** um registro de auditoria mostra quem trocou, de qual agente para qual e quando.

---

### User Story 4 - Admin enxerga e controla o uso dos novos agentes (Priority: P3)

O admin vê, na tela de Receitas e na de apps, qual agente cada Receita usa, e as regras que já valem para os agentes atuais (acesso por área, bloqueio de edição simultânea, tempo de inatividade, auditoria) valem do mesmo jeito para os novos.

**Why this priority**: Garante governança igual em todos os agentes, mas não bloqueia o uso dos novos.

**Independent Test**: Com um app de cada agente, verificar que o acesso é negado a quem não é da área, que um segundo usuário recebe o aviso de ambiente em uso e que o desligamento por inatividade ocorre no prazo configurado.

**Acceptance Scenarios**:

1. **Given** um usuário fora da área do app, **When** ele tenta abrir o ambiente de qualquer agente, **Then** o acesso é negado como já ocorre hoje.
2. **Given** um ambiente aberto por uma pessoa, **When** outra tenta abrir o mesmo app, **Then** recebe o aviso de ambiente em uso, igual aos agentes atuais.
3. **Given** um ambiente sem atividade além do prazo configurado, **When** o prazo vence, **Then** ele é desligado e o trabalho permanece salvo.

---

### User Story 5 - Admin define o idioma do sistema (Priority: P2)

O admin escolhe o idioma do sistema em Configurações, em uma lista com pt-BR e inglês (en-US). O idioma vale para o Averitor, para a interface e as respostas da IA de todos os agentes (inclusive os baseados no code-server), de modo que a pessoa encontre tudo na mesma língua.

**Why this priority**: A interface dos agentes novos precisa acompanhar a língua do Averitor, e hoje o idioma está fixo em pt-BR, sem opção para o admin trocar.

**Independent Test**: O admin troca o idioma em Configurações, abre um app com cada agente novo e confirma que o Averitor, a interface do agente e as respostas da IA estão no novo idioma.

**Acceptance Scenarios**:

1. **Given** a tela de Configurações, **When** o admin abre a escolha de idioma, **Then** vê a lista com pt-BR (padrão) e inglês (en-US).
2. **Given** um idioma novo salvo, **When** uma pessoa abre o Averitor, **Then** os textos do Averitor já aparecem no novo idioma.
3. **Given** um idioma novo salvo, **When** um ambiente com qualquer agente (Zoo Code, GitHub Copilot, OpenCode ou OpenHands) é aberto, **Then** a interface do agente e as respostas da IA estão no novo idioma.
4. **Given** uma troca de idioma, **When** ela é salva, **Then** um registro de auditoria mostra quem trocou, de qual idioma para qual e quando.

---

### Edge Cases

- A interface do novo agente tem login ou controle de acesso próprio: ela MUST NOT ficar acessível por outro caminho que contorne o login e a autorização do Averitor.
- O agente tenta executar algo fora do ambiente do app (outros apps, host, rede interna do servidor): isso MUST ser bloqueado, e o agente MUST NOT receber acesso ao controle de contêineres do servidor.
- O agente pede configuração de chave de IA ou de modelo na própria interface: a pessoa MUST NOT precisar (nem conseguir) ver ou alterar a chave do app.
- A pessoa tenta alterar as instruções da Receita para a IA (AGENTS.md) pela conversa: a alteração MUST ser impedida, como nos agentes atuais.
- O agente demora a ficar pronto ou falha ao iniciar: a pessoa vê uma mensagem simples com a opção de tentar de novo, e o admin recebe um alerta.
- A chave de IA do app aponta para um modelo incompatível com o agente (por exemplo, sem suporte às chamadas de ferramenta que o agente exige): o Averitor bloqueia a abertura do ambiente e mostra à pessoa uma mensagem simples de que o admin precisa ajustar a chave de IA, e avisa o admin no painel, em vez de deixar o agente falhar sem explicação.
- Troca de agente com o ambiente ligado: a troca só vale na próxima abertura; a janela em uso não é interrompida.
- Versão da Receita com outro agente aplicada a um app cujo ambiente está em uso: a aplicação não interrompe a janela aberta; vale só na próxima abertura.
- O app não funciona quando servido sob o endereço específico do ambiente (por exemplo, links ou recursos que assumem a raiz do site): a Receita MUST permitir definir como iniciar o app para funcionar nesse endereço; se ainda assim a página quebrar, a pessoa vê uma mensagem simples e a IA consegue corrigir o app.
- Atualização da versão do agente na imagem do ambiente: conversas e configurações já gravadas continuam utilizáveis ou, se não puderem, nada é apagado e a pessoa é avisada.
- Uso de memória e disco do ambiente com o novo agente maior que o dos atuais: o limite por ambiente continua valendo, e o estouro gera aviso, não perda de dados.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: O sistema MUST oferecer **OpenCode** e **OpenHands** como agentes escolhíveis na Receita, ao lado de Zoo Code e GitHub Copilot, na mesma lista e com descrição em linguagem simples, disponíveis desde a liberação da feature, sem etapa de habilitação à parte.
- **FR-002**: Cada agente novo MUST abrir somente com a própria interface, centrada na conversa; o ambiente desses agentes MUST NOT carregar nem oferecer o code-server. O admin MUST poder continuar escolhendo os agentes baseados na IDE (Zoo Code e GitHub Copilot) para quem precisa dela.
- **FR-003**: O sistema MUST manter o comportamento dos agentes atuais inalterado para Receitas e apps existentes, sem exigir migração manual; a única mudança visível neles é passarem a seguir o idioma do sistema (FR-025), que continua pt-BR enquanto o admin não o trocar.
- **FR-004**: O agente padrão de Receitas existentes e novas MUST continuar sendo o Zoo Code, a menos que o admin escolha outro.
- **FR-005**: O sistema MUST conectar o agente à chave de IA escolhida no app automaticamente, sem exigir que a pessoa digite endereço, modelo ou chave. Os agentes novos MUST funcionar com as chaves compatíveis com a API da OpenAI já cadastradas; para chaves Azure OpenAI e Foundry, o agente MUST funcionar ou a abertura MUST ser bloqueada conforme o FR-016, e o sistema MUST avisar o admin, antes de ele aplicar a troca de agente a um app, quando a chave desse app não for suportada pelo agente escolhido.
- **FR-006**: A chave de IA MUST NOT ser exibida à pessoa nem gravada em texto aberto em arquivos do app, em logs ou no repositório, e MUST aparecer mascarada ao admin, como já ocorre hoje.
- **FR-007**: As instruções da Receita para a IA (AGENTS.md) MUST ser aplicadas pelo agente novo a cada abertura e MUST continuar protegidas contra alteração dentro do ambiente.
- **FR-008**: A interface de cada agente novo MUST ser acessível somente por quem tem sessão no Averitor, pertence à área do app e respeita o bloqueio de edição simultânea e o acesso ao editor definidos pelo admin. Somente uma pessoa por vez MUST poder usar o agente de um app; quem tentar abrir enquanto ele está em uso recebe o aviso de ambiente em uso, sem ver nem enviar pedidos à conversa.
- **FR-009**: Os comandos que o agente executa MUST ficar confinados ao ambiente do próprio app; o agente MUST NOT ter acesso ao controle de contêineres do servidor, a outros apps ou ao plano de controle do Averitor.
- **FR-010**: Os arquivos do app, o estado do agente e o histórico da conversa MUST ficar no armazenamento persistente do app e sobreviver a pausa, desligamento por inatividade e reinício do servidor, retomando exatamente o estado deixado.
- **FR-011**: O ambiente com o agente novo MUST nascer desligado e ser desligado por inatividade, segundo as mesmas regras e o mesmo prazo dos agentes atuais; a atividade da pessoa na interface do agente MUST contar como atividade. O uso real do app na janela da prévia (qualquer requisição do navegador ao app, registrada no máximo a cada 5 segundos) MUST contar como atividade; uma janela de prévia aberta sem uso MUST NOT manter o ambiente ligado além do prazo normal de inatividade.
- **FR-012**: Cada agente MUST ter uma imagem de ambiente padrão publicada pelo Averitor, escolhida automaticamente a partir do agente da Receita, sem o admin informar a imagem; o campo opcional "Imagem do ambiente" da Receita MUST continuar podendo substituí-la. Adicionar um agente MUST NOT aumentar o tamanho nem o tempo de inicialização dos ambientes que usam outro agente.
- **FR-013**: O sistema MUST manter o fluxo existente de arquivos para o repositório (identidade de quem enviou, registro de envios e publicação) funcionando do mesmo jeito para as alterações feitas pelos agentes novos. A interface de conversa MUST mostrar um resumo em linguagem simples do que a IA alterou e MUST oferecer um botão para a pessoa confirmar o envio ao repositório, na barra fina do Averitor que já existe acima da interface do ambiente (ao lado do "Voltar"), sem inserir nada dentro da interface do agente; o sistema MUST NOT enviar alterações ao repositório automaticamente. Se o envio falhar porque o repositório mudou por outro caminho, o sistema MUST avisar em linguagem simples, e a IA MUST oferecer mesclar as alterações com a versão mais recente; o resultado da mesclagem MUST ser mostrado em resumo e só MUST ser enviado depois da confirmação da pessoa. O sistema MUST NOT sobrescrever o conteúdo do repositório sem essa confirmação. Quando o repositório tiver avançado por outro caminho, o envio MUST ser recusado sem mesclagem automática e o trabalho da pessoa MUST ficar preservado no ambiente. Depois do envio, a barra do Averitor MUST mostrar um aviso simples do andamento e do resultado da publicação (na fila, construindo, no ar ou falhou); em caso de falha, a IA MUST receber o erro da publicação para ajudar a corrigir. Para isso, o Averitor MUST registrar o resultado do último envio e o erro da última publicação em arquivos do ambiente, e as instruções adicionais à IA MUST mandá-la consultar esses arquivos a cada mensagem da pessoa (oferecer mesclar quando o repositório avançou e propor a correção quando a publicação falhou), e um botão na barra MUST oferecer o pedido pronto para a pessoa colar na conversa. O registro técnico completo e as ações de gestão da publicação MUST seguir a liberação por app da spec 002, sem ampliar o que a pessoa vê.
- **FR-014**: Trocar o agente de uma Receita MUST criar uma nova versão da Receita, sem alterar os apps existentes até o admin aplicá-la, seguindo o fluxo atual de versões. O admin MUST poder aplicar a nova versão a um app, a vários ou a todos os apps da Receita de uma vez; a troca MUST valer na próxima abertura de cada app aplicado, preservar arquivos e repositório e gerar registro de auditoria por app com autor, Receita, agente anterior, agente novo e data. A troca MUST NOT interromper janelas já abertas.
- **FR-015**: O estado (conversa e configuração) de cada agente MUST ser mantido separadamente e MUST NOT ser apagado ao trocar de agente.
- **FR-016**: O sistema MUST informar o admin, em linguagem simples, quando o agente falhar ao iniciar, com alerta no painel. Quando o modelo da chave de IA do app for detectado como incompatível com o agente escolhido, o sistema MUST bloquear a abertura do ambiente, mostrar à pessoa uma mensagem simples de que o admin precisa ajustar a chave de IA e alertar o admin no painel; sem incompatibilidade detectada, o ambiente abre normalmente.
- **FR-017**: Todos os textos novos (nomes, descrições, mensagens e avisos), inclusive os gerados no servidor (mensagem de commit e instruções adicionais à IA), MUST usar o mecanismo de internacionalização, com pt-BR completo como base; um texto do Averitor ausente no idioma escolhido MUST cair para pt-BR, nunca ficar em branco. O idioma da interface e da resposta dos agentes segue o FR-025; o texto da interface própria de um agente sem tradução no idioma do sistema segue o idioma do produto e MUST ser registrado como exceção documentada (FR-027).
- **FR-018**: O plano de controle do Averitor MUST continuar consumindo menos de 512 MB sem ambientes ligados; os novos agentes MUST NOT acrescentar processo residente ao plano de controle.
- **FR-019**: Adicionar ou atualizar a versão de um agente MUST NOT exigir mudança em Receitas ou apps existentes que usem outro agente.
- **FR-020**: Ações novas de configuração (escolha ou troca de agente) MUST ser exclusivas do perfil admin; o perfil user MUST NOT poder escolher ou trocar o agente.
- **FR-021**: A política de aprovação definida na Receita MUST valer também para OpenCode e OpenHands, aplicada ao que cada agente suporta; qualquer ação que o agente não consiga submeter a essa política MUST ficar bloqueada, nunca liberada por padrão. A pessoa MUST NOT conseguir ampliar a política pela interface do agente.
- **FR-022**: A barra fina do Averitor acima da interface dos dois agentes novos MUST oferecer um botão "Ver o app" que abre o app em execução no ambiente em uma janela nova, para a pessoa testá-lo antes de salvar e publicar. A janela da prévia MUST usar um endereço específico daquele ambiente, no mesmo endereço do Averitor (sem domínio separado), que encaminha para a porta em que o app responde; MUST exigir a mesma sessão, o mesmo pertencimento à área e o mesmo bloqueio de edição do ambiente, MUST NOT ser pública nem acessível a quem não pode usar o ambiente, e só MUST funcionar enquanto o ambiente estiver ligado. O app da prévia MUST NOT receber a sessão do Averitor e MUST NOT conseguir usar a API do Averitor em nome da pessoa. Se o app não estiver em execução ou falhar ao iniciar, a pessoa MUST ver uma mensagem simples em vez de uma página de erro técnica.
- **FR-023**: Ao clicar em "Ver o app", o sistema MUST iniciar o app automaticamente, usando como iniciar o app e a porta em que ele responde, definidos na Receita, quando ele ainda não estiver em execução. A IA MUST poder iniciar o app por conta própria durante a conversa, sujeita à política de aprovação (FR-021). Iniciar o app MUST ser idempotente: se ele já estiver rodando, seja iniciado pela IA ou pelo botão, o botão só abre a janela, sem segunda instância nem conflito de porta. Se a Receita não definir como iniciar o app e ele não estiver rodando, o sistema MUST orientar a pessoa, em linguagem simples, a pedir à IA que o inicie. A Receita padrão MUST vir com o comando e a porta do app inicial que ela cria; as demais Receitas MUST ficar sem esses valores até o admin preenchê-los, sem alterar Receitas já personalizadas.
- **FR-024**: O sistema MUST registrar na auditoria as ações executadas pela IA nos agentes novos, com app, pessoa que estava usando o ambiente e data. O registro dos arquivos alterados MUST ser sempre feito, em todos os agentes novos; o registro dos comandos executados MUST ser feito quando o agente permitir captura confiável, e cada agente sem essa captura MUST ter a lacuna documentada e visível para o admin. O texto da conversa MUST ficar visível somente para quem usa o ambiente e MUST NOT ser exibido ao admin nem gravado na auditoria; o registro de comandos MUST NOT conter segredos (chave de IA, tokens).
- **FR-025**: O sistema MUST oferecer ao admin, em Configurações, a escolha do idioma do sistema em uma lista com os idiomas entregues, pt-BR (padrão) e inglês (en-US), exclusiva do perfil admin; adicionar um idioma depois MUST exigir apenas um novo catálogo de textos, sem mudar Receitas ou apps existentes. O idioma escolhido MUST valer para o Averitor, para a interface e a resposta da IA de todos os agentes (Zoo Code, GitHub Copilot, OpenCode e OpenHands, incluindo o code-server) e MUST ser aplicado na próxima abertura de cada ambiente; a IA MUST responder nesse idioma, mesmo que as instruções da Receita estejam escritas em outro; a troca MUST NOT interromper janelas já abertas e MUST gerar registro de auditoria com autor, idioma anterior, idioma novo e data.
- **FR-026**: As variáveis de ambiente que o app precisa para rodar na prévia MUST ser definidas pela própria pessoa que usa o ambiente, orientada pela IA nos agentes novos como já ocorre nos atuais. O Averitor MUST NOT colocar no ambiente valores ou segredos da publicação (produção). Os valores definidos pela pessoa MUST ficar somente no ambiente daquele app, MUST NOT ir para o repositório e MUST NOT aparecer na auditoria nem em logs.
- **FR-027**: A interface própria de cada agente novo MUST ser exibida em tema escuro e MUST ter a acessibilidade WCAG 2.1 nível AA (navegação por teclado e contraste) verificada com ferramenta automática a cada versão adotada do agente. Se a versão do agente não permitir tema escuro, o agente MUST NOT ser liberado. Cada lacuna de acessibilidade que o Averitor não conseguir corrigir MUST ficar registrada como exceção documentada, com o agente e a versão afetados, e MUST ser revista a cada atualização da versão do agente; os elementos controlados pelo Averitor (botões "Ver o app" e "Salvar no repositório", avisos e mensagens) MUST cumprir integralmente Material Design em tema escuro e WCAG 2.1 AA.

### Key Entities

- **Agente de código**: A ferramenta de IA com que a pessoa conversa no ambiente (Zoo Code, GitHub Copilot, OpenCode, OpenHands). Tem nome, descrição para o admin, tipo de interface (IDE ou conversa) e requisitos próprios (por exemplo, recursos mínimos e compatibilidade de modelo).
- **Receita**: Já existente; passa a referenciar um agente de código entre os quatro disponíveis, uma imagem de ambiente que substitui a padrão do agente (opcional) e como iniciar o app (comando e porta) para a prévia.
- **Estado do agente**: Conversa, configurações e histórico do agente dentro de um app; mantido por agente e persistido com o app.
- **Idioma do sistema**: Configuração única da instalação, escolhida pelo admin entre os idiomas entregues; vale para o Averitor, para a interface e a resposta da IA de todos os agentes.
- **Registro de auditoria**: Já existente; ganha o evento de troca de agente com autor, origem, destino e data, e as ações da IA (comandos e arquivos alterados) nos agentes novos.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Uma pessoa sem experiência técnica abre um app com o agente novo e conclui um pedido simples de alteração (por exemplo, trocar um texto da tela) em até 3 minutos, sem instruções além das exibidas na tela.
- **SC-002**: O admin aplica a nova versão da Receita com outro agente a um app em até 1 minuto e a troca vale na abertura seguinte, sem nenhuma perda de arquivo em 100% dos testes.
- **SC-003**: Em testes de acesso, 100% das tentativas de abrir o ambiente de um agente novo sem sessão, fora da área ou contornando o bloqueio de edição são negadas.
- **SC-004**: Em testes de isolamento, 0 comandos executados pelo agente alcançam o host, outros apps ou o plano de controle.
- **SC-005**: O ambiente com o agente novo fica pronto para uso em até 60 segundos depois da abertura, em um servidor de referência.
- **SC-006**: O consumo de memória do plano de controle sem ambientes ligados permanece abaixo de 512 MB depois da feature.
- **SC-007**: 100% das Receitas e dos apps existentes abrem e funcionam sem nenhuma ação manual depois da liberação.
- **SC-008**: Em um teste com pessoas da área que usam o fluxo atual, pelo menos 80% preferem ou consideram mais simples a interface de conversa do que a IDE para tarefas de alteração simples.
- **SC-009**: Em até 10 segundos depois de clicar em "Ver o app", com o app em execução, a prévia abre em janela nova; em testes de acesso, 100% das tentativas de abrir a prévia sem sessão ou fora da área são negadas.
- **SC-010**: Depois de o admin trocar o idioma do sistema, 100% dos textos do Averitor e da interface de todos os agentes que têm tradução aparecem no novo idioma na próxima abertura, e a IA responde nesse idioma.

## Assumptions

- Os dois agentes novos têm interface web própria e podem rodar no mesmo tipo de contêiner de ambiente que já existe, atrás do mesmo caminho de acesso do editor, que exige sessão e área.
- OpenCode entra primeiro (história P1) e OpenHands depois (P2); cada um pode ser liberado separadamente.
- Abrir arquivos e editar código fora da conversa não faz parte desta feature; o terminal separado do Averitor continua disponível, quando liberado pelo admin.
- O agente usa a chave de IA já cadastrada no app (API compatível com a da OpenAI); suporte a outros tipos de provedor de IA fica fora do escopo.
- O modelo escolhido no app precisa suportar as chamadas de ferramenta exigidas pelos agentes; o Averitor bloqueia a abertura quando detecta incompatibilidade (FR-016), sem escolher modelo por conta própria.
- Fica fora do escopo nesta feature: edição visual da tela, controle de uso e de gasto da IA (não há limite de passos ou teto além do que cada agente já traz por padrão), um formulário dedicado para a pessoa preencher variáveis de ambiente (o fluxo orientado pela IA continua como hoje) e um modo simplificado único que unifique todos os agentes. Podem virar specs futuras. A prévia do app entra no escopo, mas abre em janela nova (FR-022); um painel de prévia ao lado da conversa fica fora do escopo.
- Os requisitos de recursos (memória e disco) dos ambientes com os agentes novos serão medidos no planejamento e podem exigir limites por Receita.
- As versões dos agentes ficam fixas na imagem do ambiente, e atualizá-las segue o procedimento já existente de atualização da imagem.
- Dependência: o mecanismo atual de Receita (campo de agente), de proxy do editor, de desligamento por inatividade, de auditoria e de chaves de IA por app é reaproveitado sem mudança de contrato para os agentes atuais.
