# Feature Specification: Gestão da publicação pelo portal do Averitor

**Feature Branch**: `002-publishing-management`

**Created**: 2026-10-07

**Status**: Draft

**Input**: User description: "Continuar com o Self-hosted, mas o administrador deve poder gerenciar toda a publicação do app (variáveis de ambiente, domínio, autenticação) pelo portal do Averitor, sem entender do Coolify. Isso poderia ser liberado para os usuários da área, igual à liberação do terminal. Incluir nos logs de auditoria os push para o repositório e um progresso da build do app, com acesso ao log de erro caso ocorra. No futuro isso será interno, mas para o MVP tudo continua consumindo do Coolify."

## Contexto

Na v1 (spec 001), o Averitor cria o app no destino de publicação (Coolify) e depois o admin precisa entrar no próprio Coolify para preencher variáveis de ambiente, acompanhar builds e ver erros; a proteção de login dos apps é feita fora do Averitor (túnel do Cloudflare). Esta feature traz essa gestão para o portal do Averitor: **o destino de publicação continua sendo o motor (no MVP, o Coolify), mas ninguém precisa conhecê-lo ou acessá-lo**. A mesma experiência deve poder, no futuro, ser atendida por uma publicação interna do Averitor, sem mudança para o admin nem para a área.

## Clarifications

### Session 2026-10-07

- Q: Quem de fora da empresa (sem conta no provedor de login dos apps) pode abrir um app protegido, e como entraria? → A: Ninguém; somente quem tem conta no provedor de login dos apps, em domínio de e-mail autorizado. Convidados externos ficam fora do escopo; para abrir um app a qualquer pessoa, o admin usa a opção de app público.
- Q: Um app tornado público deve ficar público por tempo indeterminado ou ter um prazo máximo? → A: Por tempo indeterminado: permanece público até o admin voltar para protegido, com a ação auditada e o estado "Público" sempre visível.
- Q: O login para abrir os apps é o mesmo login do Averitor? → A: Não necessariamente. Os apps ficam em uma espécie de intranet e o admin configura o domínio (regra existente); o provedor de login dos apps é configurado pelo admin e pode ser diferente do login do Averitor (por exemplo, Google ou Microsoft 365, enquanto o Averitor entra pelo Gitea). A identidade é associada por e-mail verificado, e quem só usa apps não precisa de conta no Averitor.
- Q: A organização pode usar mais de um provedor de login para abrir os apps ao mesmo tempo ou um só? → A: Um único provedor por organização (Google, Microsoft 365 ou outro compatível), valendo para todos os apps; o desenho deve permitir ampliar depois.
- Q: Como a auditoria identifica quem fez um envio quando a conta do repositório não está ligada a um usuário do Averitor? → A: Registra-se o usuário da conta que fez o envio, conforme informado pelo provedor do repositório, e o autor do commit (nome e e-mail) como informação separada; se o e-mail da conta corresponder a um usuário do Averitor, exibe-se o nome dele; senão, exibe-se o login do repositório marcado como "fora do Averitor".
- Q: O portal deve gerenciar domínios do app? → A: Não. O endereço do app segue a regra já implementada da Receita (prefixo + nome do app + sufixo configurado); a gestão de domínios e os domínios próprios ficam fora desta feature (a história de domínios e os requisitos FR-023 e FR-024 foram removidos).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Gerenciar variáveis de ambiente e segredos pelo portal (Priority: P1)

O admin abre o app no Averitor, vê as variáveis de ambiente que o app declarou no repositório, preenche os valores que faltam, adiciona outras e marca quais são segredos, sem abrir o Coolify. Depois de salvar, aplica as mudanças com um clique e o app passa a usar os novos valores.

**Why this priority**: É a etapa manual mais frequente e mais propensa a erro hoje; sem ela o app não funciona de verdade e o admin continua dependendo do Coolify.

**Independent Test**: Um app declara duas variáveis no repositório. O admin preenche uma delas no portal, aplica e confirma que o app em execução passa a receber o valor, sem nunca acessar o Coolify.

**Acceptance Scenarios**:

1. **Given** um app que declara variáveis no repositório, **When** o admin abre a tela de publicação do app, **Then** vê cada variável com o estado "sem valor" ou "preenchida" e pode informar o valor.
2. **Given** um valor marcado como segredo, **When** qualquer pessoa o consulta depois de salvo, **Then** o valor aparece mascarado e nunca em texto aberto, nem para o admin.
3. **Given** variáveis alteradas, **When** o admin escolhe aplicar, **Then** o app é reiniciado com os novos valores e o resultado (sucesso ou falha) é exibido; enquanto não aplicar, a tela informa que há mudanças pendentes.
4. **Given** variáveis obrigatórias sem valor, **When** uma publicação é disparada, **Then** o Averitor avisa quais faltam e a publicação não é tentada com uma configuração que não pode funcionar.
5. **Given** que o repositório passa a declarar uma variável nova, **When** o envio chega, **Then** a variável aparece como "sem valor" e o admin é avisado no painel de alertas.
6. **Given** uma variável removida do repositório, **When** o admin vê a lista, **Then** ela aparece como "não usada mais" e pode ser excluída por ele.

---

### User Story 2 - Acompanhar a publicação e ver o erro quando falha (Priority: P1)

A cada envio de código, o portal mostra o progresso da publicação em etapas simples (na fila, baixando o código, construindo, iniciando, verificando, no ar) e, se falhar, mostra em qual etapa e permite abrir o registro de erro completo, sem acessar o Coolify.

**Why this priority**: Hoje, quando algo quebra, só o Coolify mostra o motivo. Sem ver o erro, o admin e a área não conseguem corrigir (nem pedir à IA que corrija).

**Independent Test**: O admin envia um código com erro de construção; o portal mostra a etapa "construindo" como falha e o registro com o erro; ele corrige, envia de novo e acompanha até "no ar".

**Acceptance Scenarios**:

1. **Given** um envio ao repositório, **When** a publicação começa, **Then** o portal mostra o progresso por etapas com horário de cada uma, atualizado sem precisar recarregar a página.
2. **Given** uma publicação com falha, **When** o admin abre o app, **Then** vê em linguagem simples qual etapa falhou e pode abrir o registro técnico completo da build, com opção de copiar.
3. **Given** uma publicação em andamento, **When** o admin abre o registro, **Then** vê o texto da build chegando em tempo quase real.
4. **Given** uma falha, **When** ela é registrada, **Then** um alerta aparece no painel do admin com o app e a etapa que falhou.
5. **Given** que a nova versão falha, **When** havia uma versão anterior no ar, **Then** o portal informa que a versão anterior continua em uso.
6. **Given** um app em execução, **When** o admin pede os registros do app, **Then** vê as últimas linhas de saída do app, em ordem, com tamanho limitado.
7. **Given** qualquer registro exibido, **When** ele contém valores de segredos configurados, **Then** esses valores são ocultados.

---

### User Story 3 - Auditar os envios ao repositório e as publicações (Priority: P1)

Cada envio de código ao repositório do app e cada publicação resultante ficam registrados na trilha de auditoria, ligando quem enviou, o que foi enviado e o que aconteceu com a publicação.

**Why this priority**: É requisito de governança: o admin precisa saber quem mudou o código de um app e o que foi para o ar, inclusive quando o envio vem de fora do editor do Averitor.

**Independent Test**: Duas pessoas enviam código ao mesmo app, uma pelo editor e outra direto no repositório; o admin filtra a auditoria por esse app e vê os dois envios, com autor, data e o resultado da publicação de cada um.

**Acceptance Scenarios**:

1. **Given** um envio ao repositório do app, **When** o Averitor é avisado, **Then** a auditoria registra quem fez o envio (conforme o provedor do repositório), data e hora, ramificação, identificador curto e mensagem do commit (sem o conteúdo do código), o autor do commit (nome e e-mail) e a quantidade de commits.
2. **Given** um envio feito fora do editor do Averitor (direto no GitHub ou no Gitea), **When** ele chega ao repositório, **Then** também é registrado e identificado como "fora do ambiente de edição"; se a conta não corresponder a nenhum usuário do Averitor, aparece o login do repositório marcado como "fora do Averitor".
3. **Given** uma publicação disparada por um envio, **When** ela termina, **Then** a auditoria registra o resultado (sucesso ou falha) e liga a entrada ao envio de origem e ao registro da build.
4. **Given** a trilha de auditoria, **When** o admin filtra por app, por pessoa, por tipo de evento e por período, **Then** vê somente os eventos pedidos, incluindo envios e publicações.
5. **Given** eventos de gestão da publicação (variáveis, acesso, reinício, volta de versão, liberação para a área), **When** ocorrem, **Then** cada um gera registro com autor e data, sem expor valores de segredos.
6. **Given** o prazo de retenção da auditoria (12 meses por padrão), **When** ele passa, **Then** os registros de envios e publicações seguem a mesma regra de retenção dos demais.

---

### User Story 4 - Definir quem acessa o app publicado (Priority: P2)

Por padrão, o app publicado exige login pelo provedor de login dos apps (por exemplo, Google ou Microsoft 365, que pode ser diferente do login do Averitor) e só abre para os membros da área e para os admins. O admin pode conceder acesso a pessoas específicas de fora da área, pelo e-mail, e, se necessário, tornar um app público depois de confirmar de forma explícita.

**Why this priority**: Substitui a proteção feita hoje fora do Averitor e é o que mantém os apps como intranet; fica atrás dos itens que tornam o app funcional.

**Independent Test**: O admin concede acesso a uma pessoa fora da área e ela abre o app; remove a pessoa e, no prazo de revogação, ela perde o acesso; sem login, o app nunca é exibido.

**Acceptance Scenarios**:

1. **Given** um app novo, **When** ninguém configura nada, **Then** ele é protegido: só membros da área e admins conseguem abri-lo, após login no provedor de login dos apps.
2. **Given** uma pessoa sem sessão, **When** abre o endereço do app, **Then** é levada ao login do provedor dos apps e, ao concluir com acesso, volta à página que pediu.
3. **Given** uma pessoa autenticada sem autorização para aquele app, **When** tenta abri-lo, **Then** vê uma tela de acesso negado em linguagem simples, sem conteúdo do app.
4. **Given** uma pessoa de fora da área, **When** o admin concede acesso ao app, **Then** ela abre esse app (e somente esse), sem precisar de conta no Averitor e sem que uma conta seja criada nele.
5. **Given** uma pessoa removida da área ou do acesso ao app, **When** o prazo de revogação passa, **Then** ela perde o acesso mesmo com sessão aberta.
6. **Given** que o admin escolhe tornar o app público, **When** confirma a ação (com aviso claro de que qualquer pessoa na internet poderá abri-lo), **Then** o app passa a abrir sem login, o estado "Público" fica visível na lista e na tela do app, sem prazo de expiração, e a ação é auditada.
7. **Given** um app público, **When** o admin volta o app para protegido, **Then** o login passa a ser exigido imediatamente para novos acessos.
8. **Given** qualquer outro perfil que não admin, **When** acessa a tela do app, **Then** não vê nem altera as opções de acesso e de exposição pública, mesmo com a gestão liberada para a área.
9. **Given** que o admin configurou o provedor de login dos apps com domínios de e-mail autorizados, **When** uma pessoa entra com uma conta de outro domínio, **Then** o acesso é negado, mesmo que a conta seja válida no provedor.
10. **Given** uma pessoa membro da área no Averitor, **When** ela entra no app com uma conta do provedor de login dos apps cujo e-mail verificado é o mesmo, **Then** ela é reconhecida como membro da área; se o e-mail for diferente ou não verificado, ela não é reconhecida e só entra se o admin tiver concedido acesso a esse e-mail.

---

### User Story 5 - Liberar a gestão da publicação para os membros da área (Priority: P2)

Assim como o terminal, o admin pode liberar, app a app, a gestão da publicação para os membros da área. Quando liberado, os membros veem a seção "Publicação" do app e podem cuidar de variáveis, republicação e registros; o que não foi liberado continua exclusivo do admin.

**Why this priority**: Reduz a fila de chamados para o admin, mas só faz sentido depois que os recursos existem.

**Independent Test**: O admin libera a gestão da publicação em um app; um membro da área preenche uma variável e pede a republicação; em outro app, sem liberação, esse mesmo membro não vê a seção.

**Acceptance Scenarios**:

1. **Given** um app sem liberação, **When** um membro da área abre o Averitor, **Then** vê apenas o estado simples do app (por exemplo, "No ar", "Publicando", "Falhou") e nenhuma opção de gestão.
2. **Given** a liberação ligada pelo admin em um app, **When** um membro da área abre o app, **Then** vê a seção "Publicação" com as capacidades liberadas: variáveis e segredos, republicar/reiniciar/voltar versão e progresso e registros da build e do app.
3. **Given** a liberação ligada, **When** o membro altera uma variável ou aplica uma mudança, **Then** a ação funciona e é auditada com o nome dele.
4. **Given** a liberação ligada, **When** o membro consulta uma variável segredo, **Then** o valor nunca é exibido (pode apenas substituí-lo).
5. **Given** a liberação ligada, **When** o membro tenta alterar quem acessa o app, tornar o app público, excluir o app ou mexer em outro app, **Then** a opção não existe para ele e qualquer tentativa direta é negada.
6. **Given** o admin desliga a liberação, **When** o membro recarrega, **Then** a seção some imediatamente e as configurações permanecem como estavam.
7. **Given** um membro removido da área, **When** a remoção é salva, **Then** ele perde as capacidades de gestão da publicação.

---

### User Story 6 - Republicar, reiniciar e voltar à versão anterior (Priority: P2)

O admin (e os membros da área, quando liberado) podem pedir uma nova publicação do último código, reiniciar o app e voltar a uma versão anterior que funcionava, tudo pelo portal.

**Why this priority**: Resolve incidentes comuns (variável corrigida, app travado, versão ruim) sem acionar o Coolify.

**Independent Test**: Após duas publicações bem-sucedidas, o admin escolhe voltar à primeira e o app volta a responder com a versão antiga; a ação aparece na auditoria.

**Acceptance Scenarios**:

1. **Given** um app publicado, **When** o admin pede nova publicação, **Then** o último código do repositório é construído e publicado, com o progresso exibido.
2. **Given** um app em execução, **When** o admin pede reinício, **Then** o app é reiniciado e o portal informa o resultado.
3. **Given** um histórico de publicações, **When** o admin escolhe uma versão anterior bem-sucedida, **Then** o app passa a servir essa versão e a escolha é registrada como ação auditada.
4. **Given** uma publicação em andamento, **When** alguém pede outra, **Then** o portal impede duplicidade e informa que já há uma em andamento.
5. **Given** um histórico longo, **When** o admin abre a lista de publicações, **Then** vê data, versão do código, autor do envio, resultado e qual está ativa.

---

### Edge Cases

- O que acontece se o destino de publicação estiver indisponível? O portal mostra o estado "Publicação indisponível", não perde as alterações pendentes (variáveis) e permite aplicá-las quando voltar.
- O que acontece se a build for iniciada fora do portal (por exemplo, diretamente no Coolify)? O portal mostra o estado real quando consultar o destino, e a origem é marcada como "externa" quando houver diferença.
- O que acontece se alguém alterar variáveis ou acesso diretamente no destino? O portal indica "diferente do configurado" e permite reaplicar o que está no Averitor; o Averitor é a fonte de verdade.
- O que acontece com apps já criados antes desta feature? As configurações atuais (variáveis, proteção) são lidas do destino e exibidas; o estado de proteção é mostrado como "gerenciado fora do Averitor" até o admin escolher o modo, sem interrupção do app.
- O que acontece se o envio ao repositório chegar duplicado ou fora de ordem? A auditoria registra um evento por envio distinto, e a publicação serve o código mais recente.
- O que acontece com envios a ramificações que não são a publicada? Ficam registrados na auditoria, mas não disparam publicação.
- O que acontece se o registro de build for muito grande? É limitado em tamanho e prazo de retenção; o portal informa quando o início foi cortado e permite baixar o que foi guardado.
- O que acontece se uma pessoa liberada tenta usar valores com caracteres inválidos em um nome de variável? O portal recusa antes de salvar, com mensagem simples.
- O que acontece se o Averitor estiver fora do ar? Os apps publicados continuam respondendo; para apps protegidos, as sessões já válidas seguem funcionando até o fim da validade; novos logins e a gestão ficam indisponíveis até o retorno.
- O que acontece se uma pessoa sem conta no provedor de login dos apps (por exemplo, um cliente) tenta abrir um app protegido? Não consegue entrar e vê uma tela simples informando que o app é de uso interno; para abrir a externos, o admin precisa torná-lo público.
- O que acontece com um app público quando ele é movido de área? Continua público e o estado permanece visível; a mudança de área não altera a exposição.

## Requirements *(mandatory)*

### Functional Requirements

**Gestão sem acessar o destino de publicação**

- **FR-001**: Todas as tarefas de gestão da publicação listadas nesta feature (variáveis, acesso, progresso e registros, republicar, reiniciar, voltar versão) DEVEM poder ser executadas inteiramente pelo portal do Averitor, sem que o admin precise acessar o destino de publicação.
- **FR-002**: A experiência e os textos do portal NÃO DEVEM depender de termos ou conceitos do destino de publicação; o mesmo comportamento DEVE ser possível com outro destino, inclusive uma publicação interna do Averitor no futuro, sem mudança para admins e usuários.
- **FR-003**: O Averitor DEVE ser a fonte de verdade da configuração de publicação (variáveis, acesso); ao detectar diferença no destino, DEVE sinalizar "diferente do configurado" e permitir reaplicar.
- **FR-004**: Quando o destino de publicação estiver indisponível, o portal DEVE manter as mudanças pendentes e informar o estado, sem perder dados nem apagar configurações.

**Variáveis de ambiente e segredos**

- **FR-005**: O Averitor DEVE listar, por app, as variáveis declaradas no repositório, os valores preenchidos e as variáveis sem valor, e permitir ao admin criar, alterar e excluir variáveis, marcando quais são segredos.
- **FR-006**: Valores de segredos DEVEM ser armazenados protegidos, DEVEM aparecer sempre mascarados (inclusive ao admin) e NÃO DEVEM aparecer a usuários, nem em registros, mensagens de erro ou na auditoria.
- **FR-007**: Mudanças em variáveis DEVEM ficar pendentes até o admin (ou o membro liberado) aplicá-las; aplicar DEVE reiniciar o app com os novos valores e informar o resultado.
- **FR-008**: O Averitor DEVE recusar disparar uma publicação com variáveis obrigatórias sem valor, informando quais faltam, e DEVE alertar o admin quando o repositório passar a declarar variáveis novas.
- **FR-009**: Nomes de variáveis DEVEM ser validados antes de salvar.

**Progresso da publicação e registros**

- **FR-010**: A cada envio que dispare publicação, o portal DEVE exibir o progresso em etapas legíveis (na fila, baixando o código, construindo, iniciando, verificando, no ar ou falhou), com horário de cada etapa, atualizado sem recarregar a página.
- **FR-011**: Em caso de falha, o portal DEVE indicar em linguagem simples qual etapa falhou e DEVE dar acesso ao registro técnico completo da build, com opção de copiar.
- **FR-012**: O portal DEVE exibir o registro da build em tempo quase real enquanto ela ocorre e DEVE permitir ver os registros de execução do app (últimas linhas, com tamanho e retenção limitados).
- **FR-013**: Valores de segredos configurados DEVEM ser ocultados em qualquer registro exibido.
- **FR-014**: Falhas de publicação e variáveis novas sem valor DEVEM gerar alertas no painel do admin existente.
- **FR-015**: O portal DEVE informar, quando uma nova versão falha, que a versão anterior segue em uso (se existir).
- **FR-016**: O estado simples da publicação ("No ar", "Publicando", "Falhou") DEVE ser visível a qualquer pessoa com acesso ao app na lista, mesmo sem a gestão liberada; os detalhes técnicos só aparecem ao admin e a quem tem a gestão liberada.

**Auditoria**

- **FR-017**: A auditoria DEVE registrar cada envio ao repositório do app, com quem o fez (conforme o provedor do repositório), data e hora, ramificação, quantidade de commits, identificador curto e mensagem do último commit e o autor do commit (nome e e-mail) como informação separada, sem o conteúdo do código, incluindo envios feitos fora do ambiente de edição (identificados como tal); quando a conta corresponder, pelo e-mail, a um usuário do Averitor, DEVE exibir o nome dele, e caso contrário DEVE exibir o login do repositório marcado como "fora do Averitor". Nos envios feitos pelo ambiente de edição, o provedor enxerga apenas a identidade técnica do Averitor; aí a autoria DEVE ser a do detentor do bloqueio do editor no instante do envio, conferida com o e-mail do commit.
- **FR-018**: A auditoria DEVE registrar o resultado de cada publicação disparada, ligando-a ao envio de origem e ao registro da build.
- **FR-019**: A auditoria DEVE registrar mudanças de variáveis (nome e ação, nunca o valor), acesso, exposição pública, reinício, republicação, volta de versão e a liberação da gestão para a área, sempre com autor e data.
- **FR-020**: A trilha de auditoria DEVE permitir filtrar por app, pessoa, tipo de evento e período, e envios e publicações DEVEM seguir a mesma retenção configurada para a auditoria.
- **FR-021**: O Averitor DEVE validar a autenticidade dos avisos de envio recebidos do repositório, e envios a ramificações não publicadas DEVEM ser registrados sem disparar publicação.

**Endereço do app**

- **FR-022**: O endereço do app publicado DEVE continuar seguindo a regra existente da Receita (prefixo + nome do app + sufixo de domínio configurado pelo admin), e esta feature NÃO DEVE alterá-lo nem oferecer domínios próprios; o portal DEVE exibir esse endereço na tela do app.

**Acesso e autenticação dos apps publicados**

- **FR-025**: Por padrão, todo app publicado DEVE exigir login pelo provedor de login dos apps e autorização: só membros da área e admins conseguem abri-lo; pessoas não identificadas DEVEM ser levadas ao login e, ao concluir, voltar à página pedida.
- **FR-025a**: O admin DEVE poder configurar, para a organização, um único provedor de login dos apps, válido para todos os apps (por exemplo, Google, Microsoft 365 ou outro compatível), de forma independente do login do Averitor, restringindo os domínios de e-mail autorizados; a configuração DEVE ser validada ao salvar e seus segredos DEVEM aparecer mascarados.
- **FR-025b**: A associação entre a pessoa que entra no app e as áreas e concessões do Averitor DEVE ser feita pelo e-mail verificado informado pelo provedor de login dos apps (sem diferenciar maiúsculas); e-mail não verificado ou sem correspondência NÃO DEVE ser tratado como membro de área.
- **FR-026**: Uma pessoa identificada sem autorização DEVE ver uma tela de acesso negado sem qualquer conteúdo do app.
- **FR-027**: O admin DEVE poder conceder e retirar acesso ao app a pessoas específicas, identificadas pelo e-mail, que tenham conta no provedor de login dos apps (respeitados os domínios de e-mail autorizados); não há acesso de convidados externos sem essa conta; conceder acesso a um app NÃO DEVE exigir nem criar conta no Averitor, nem conceder acesso ao Averitor ou a outros apps.
- **FR-028**: A retirada de acesso DEVE ter efeito dentro de um prazo de revogação configurável pelo admin (padrão de 5 minutos), inclusive para sessões abertas.
- **FR-029**: O admin DEVE poder tornar um app público somente após confirmação explícita com aviso claro; o estado "Público" DEVE ficar visível na lista e na tela do app, o app DEVE permanecer público por tempo indeterminado (sem expiração automática) até o admin voltar para protegido, a ação DEVE ser auditada e voltar a protegido DEVE valer imediatamente para novos acessos.
- **FR-030**: Gerenciar quem acessa o app e a exposição pública são capacidades exclusivas do admin e NÃO DEVEM ser liberáveis aos membros da área.
- **FR-031**: Um app protegido NÃO DEVE ser alcançável por outro caminho que não passe pela verificação de acesso, e a identidade informada ao app, se houver, DEVE ser apenas a verificada (valores enviados pelo cliente DEVEM ser descartados).
- **FR-032**: Os apps protegidos DEVEM continuar acessíveis às pessoas com sessão já validada durante uma indisponibilidade do Averitor, até o fim da validade da sessão, e os apps públicos DEVEM continuar no ar.

**Liberação para a área e ações de publicação**

- **FR-033**: O admin DEVE poder, por app, liberar a gestão da publicação aos membros da área (mecanismo equivalente à liberação do terminal); a liberação DEVE abranger variáveis e segredos, republicar/reiniciar/voltar versão e progresso e registros da build e do app, e NÃO DEVE abranger acesso, exposição pública, exclusão do app nem outros apps.
- **FR-034**: Sem a liberação, a seção de publicação NÃO DEVE aparecer ao user; com a liberação, o user DEVE ver somente as capacidades liberadas, e a negativa DEVE valer também para chamadas diretas.
- **FR-035**: Desligar a liberação ou remover a pessoa da área DEVE ter efeito imediato, sem alterar as configurações existentes.
- **FR-036**: O admin e os membros liberados DEVEM poder pedir nova publicação do último código, reiniciar o app e voltar a uma versão anterior bem-sucedida; o portal DEVE impedir publicações simultâneas do mesmo app e mostrar o histórico (data, versão do código, autor do envio, resultado, versão ativa).

**Interface e qualidade**

- **FR-037**: As telas novas DEVEM usar o mecanismo de internacionalização (pt-BR completo), linguagem não técnica, Material Design em tema escuro e acessibilidade WCAG 2.1 AA.
- **FR-038**: Toda entrada vinda de fora (usuários, avisos do repositório, valores de variáveis) DEVE ser validada seguindo as práticas do OWASP Top 10.
- **FR-039**: A gestão da publicação NÃO DEVE aumentar o consumo de memória do plano de controle acima do limite da constituição (menos de 512 MB), e componentes novos residentes DEVEM ser justificados no plano.

### Key Entities *(include if feature involves data)*

- **Configuração de publicação do app**: Conjunto de variáveis e política de acesso de um app; o Averitor é a fonte de verdade.
- **Variável do app**: Nome, indicador de segredo, estado (declarada, preenchida, sem valor, não usada) e valor protegido.
- **Política de acesso do app**: Modo (protegido ou público), pessoas concedidas (por e-mail) além da área e prazo de revogação.
- **Provedor de login dos apps**: Configuração única da organização (tipo, domínios de e-mail autorizados, credenciais protegidas), independente do login do Averitor.
- **Liberação de gestão**: Permissão por app, concedida pelo admin, que habilita a seção de publicação aos membros da área.
- **Publicação**: Uma tentativa de colocar uma versão no ar, com origem (envio de código, pedido manual, reaplicação de variáveis), versão do código, etapas com horário, resultado, registro e indicação de ativa.
- **Envio ao repositório**: Evento de push com quem o fez (conta do repositório e, se houver, usuário do Averitor correspondente), autor do commit, ramificação, commits, mensagem, origem (editor ou externa) e a publicação resultante.
- **Registro (build e app)**: Texto com retenção e tamanho limitados, sem segredos, ligado a uma publicação ou ao app em execução.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: 100% das tarefas de gestão da publicação listadas (variáveis, acesso, acompanhar build, ver erro, republicar, reiniciar, voltar versão) podem ser concluídas sem acessar o destino de publicação.
- **SC-002**: Um admin consegue preencher variáveis pendentes de um app e vê-lo funcionando em menos de 3 minutos.
- **SC-003**: Quando uma publicação falha, o admin chega ao registro de erro em até 2 cliques a partir da lista de apps, e 90% das pessoas identificam a etapa que falhou sem ajuda.
- **SC-004**: O progresso da publicação aparece no portal em até 10 segundos após o envio ao repositório e atualiza sem recarregar.
- **SC-005**: 100% dos envios ao repositório dos apps, inclusive os feitos fora do editor, aparecem na auditoria com autor, data e resultado da publicação.
- **SC-006**: Nenhum segredo aparece em telas, registros, mensagens de erro ou auditoria, verificado por revisão automatizada de todas as saídas.
- **SC-007**: 100% das tentativas de abrir um app protegido sem autorização são negadas sem exibir conteúdo do app.
- **SC-008**: Uma retirada de acesso tem efeito em até 5 minutos para qualquer pessoa, inclusive com sessão aberta.
- **SC-009**: Com a liberação ligada, um membro da área conclui a troca de uma variável e a republicação em menos de 5 minutos sem ajuda do admin; sem a liberação, 0 ações de gestão ficam disponíveis a ele.
- **SC-010**: Voltar a uma versão anterior leva menos de 1 minuto da decisão até o app servir a versão antiga.

## Assumptions

- O **MVP continua usando o Coolify** como motor de publicação, sempre por trás do contrato de destino de publicação; o contrato precisa crescer para cobrir variáveis, registros, histórico, reinício e volta de versão, mas isso é decisão do plano. Substituir o Coolify por uma publicação interna do Averitor é objetivo futuro e fica fora desta feature.
- O Averitor continua **self-hosted**: nenhum requisito desta feature depende de serviços hospedados pelo fornecedor.
- Por decisão do produto, a gestão da **autenticação** dos apps usa **login pelo provedor de login dos apps como padrão** (por exemplo, Google ou Microsoft 365, independente do login do Averitor, que hoje vem do Gitea), com lista de acesso gerida no Averitor e **opção de app público**, restrita ao admin e com confirmação explícita. Como o app pode estar em outro servidor, **como** a verificação de acesso é feita (no destino, em componente do Averitor ou em ambos) é decisão do plano, que deve preservar FR-031 e FR-032.
- Os apps rodam em uma espécie de intranet; o endereço segue a regra existente (domínio configurado pelo admin), e o proxy e os certificados continuam sob responsabilidade do destino de publicação, sem gestão nesta feature.
- O acesso a apps protegidos é restrito a quem tem conta no provedor de login dos apps e e-mail em domínio autorizado; convidados externos (por código no e-mail ou login aberto) ficam fora desta versão.
- A liberação para a área inclui variáveis e segredos, republicar/reiniciar/voltar versão e progresso/registros; **não inclui** autenticação e exposição pública, que ficam só com o admin, nem exclusão do app.
- Apps existentes não são alterados ao ativar a feature: as configurações atuais são lidas do destino, e a proteção aparece como "gerenciada fora do Averitor" até o admin escolher o modo.
- O prazo de revogação padrão (5 minutos) e a retenção de registros de build e de app são configuráveis pelo admin; a retenção da auditoria segue a regra existente (12 meses).
- O repositório continua declarando, na definição de publicação, as variáveis de ambiente e o volume persistente (orientação já dada pela Receita); o portal complementa com valores e variáveis extras.
- Os eventos de envio chegam ao Averitor pelo aviso do provedor do repositório (Gitea ou GitHub), já usado para a varredura de segredos; os dados do commit (autor, mensagem, ramificação) vêm desse aviso; a pessoa que fez o envio é a identificada pelo provedor do repositório, e o autor do commit é apenas informativo, pois pode ser alterado por quem envia; exceção: nos envios do ambiente de edição a pessoa é o detentor do bloqueio no instante do envio.
- **Impacto na constituição (a tratar no plano):** (1) o Princípio II diz que o user não tem autonomia de configuração; esta feature estende ao user liberado, app a app, a gestão limitada da publicação, na mesma linha da liberação do terminal, e exige emenda explícita; (2) o Princípio IV diz que apps publicados devem ser independentes do Averitor e que ele não fica no caminho de acesso; se a verificação de login passar por componente do Averitor, é preciso emenda restrita, com a mitigação do FR-032; (3) o Princípio I exige justificar e medir qualquer novo componente residente (FR-039); (4) o Princípio V diz que nada é público, e a opção de app público (decisão do produto, restrita ao admin, sem expiração) exige emenda explícita.
- Esta feature complementa a spec 001: para apps com a gestão ativada, a decisão de que a proteção de login é feita por infraestrutura fora do Averitor passa a ser configurável pelo portal.
