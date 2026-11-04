# Feature Specification: Backup dos apps publicados (volumes persistentes e variáveis)

**Feature Branch**: `007-published-app-backup`

**Created**: 2026-11-04

**Status**: Draft

**Input**: User description: "Eu gostaria de abrir uma feature nova para o backup dos apps publicados. O backup do Coolify não vai funcionar, ele salva a imagem e não os persistant volumes e também não tem como salvar no Google drive. Outra questão é que a feature do averitor vai funcionar somente quando a publicação for gerenciada pelo Averitor. Hoje temos somente a integração com o Coolify, o que ele precisa salvas são os persistant volumes e as variáveis de ambiente para poder restaurar. Uma questão que talvez seja um problema é o acesso as pastas dos volumes persistentes, se estiver no mesmo servidor eu consigo dar acesso na pasta do coolify manualmente, mas se o coolify estiver em um servidor diferente ai não sei como seria feito o acesso."

## Contexto

O Averitor já faz backup do **ambiente de edição** de cada app (código e dados do workspace), do **próprio Averitor** e já envia esses arquivos para a pasta do servidor ("Averitor Padrão"), Google Drive ou S3/B2/R2 (specs anteriores). O que **não** é protegido hoje é o app **depois de publicado**: os **dados que ele grava em produção** (volumes persistentes: bancos SQLite, uploads, arquivos gerados) e as **variáveis de ambiente** configuradas no destino de publicação.

O backup nativo do Coolify não resolve: guarda a imagem/configuração e não o conteúdo dos volumes persistentes, e não grava no Google Drive. Sem esses dados, um app publicado que perca o servidor ou o volume não pode ser restaurado, mesmo com o código no Git.

Esta funcionalidade só vale para apps cuja **publicação é gerenciada pelo Averitor** (app vinculado a um destino de publicação cadastrado). Hoje o único destino suportado é o Coolify; apps publicados por fora do Averitor ficam fora do escopo. Nesta versão, o backup dos volumes cobre o destino de publicação **no mesmo servidor do Averitor**; destino em **outro servidor** fica para uma versão futura (as variáveis, por virem pela integração, continuam protegidas nos dois casos).

## Clarificações

### Session 2026-11-04

- Q: Como o Averitor acessa o conteúdo dos volumes persistentes quando o Coolify roda em outro servidor? → A: Nesta versão só o mesmo servidor; servidor remoto fica para depois (variáveis cobertas nos dois casos).
- Q: Durante o backup dos volumes, o app continua rodando ou é pausado? → A: Continua rodando, sem pausa (cópia consistente de falhas).
- Q: Ao restaurar, variáveis atuais ausentes no backup são removidas ou mantidas? → A: Removidas (espelha o backup).
- Q: Quem pode listar, baixar e restaurar os backups? → A: Somente administradores (contêm segredos).
- Q: O backup vem ligado ou desligado por padrão? → A: Ligado por padrão para todo app publicado; o administrador pode desligar por app.
- Q: Qual o limite de tamanho dos volumes e o que ocorre ao atingi-lo? → A: Limite global configurável (padrão 5 GB por app); ao passar, o app não pode ser ligado, reiniciado nem republicado (o app em execução não é derrubado) para forçar o pedido de mais espaço.
- Q: Como organizar as pastas no destino (Averitor Padrão e integração externa)? → A: Mesma configuração de destino, com subpastas separadas: `workspaces/` para os backups dos workspaces e `apps/` para os dos apps publicados; o backup do próprio Averitor fica na raiz; no multi-tenant a raiz é a pasta do tenant (pelo slug), com `apps/` e `workspaces/` dentro.
- Q: Incluir o monitoramento de armazenamento, memória e processamento dos apps publicados na tela de Operações? → A: Sim, junto desta funcionalidade, para apps com publicação gerenciada pelo Averitor (mesma cobertura de servidor dos volumes).
- Q (ajustes da análise): Como tratar agente antigo, limite versus deploy direto do Coolify, layout local, latência do monitoramento e histórico? → A: Agente antigo segue compatível; o limite vale para ações pelo Averitor (deploy direto no Coolify não é bloqueado); layout local sem pasta de tenant; SC-010 em 2 minutos; histórico de execuções por 90 dias.
- Q: Quem aumenta o limite? → A: Super admin da central (ou administrador no standalone), com valor padrão global e exceções por tenant e por app.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Backup automático dos dados e variáveis do app publicado (Priority: P1)

O administrador quer ter certeza de que os dados de produção do app publicado e a sua configuração são copiados periodicamente para um lugar seguro, sem precisar fazer nada manualmente.

**Why this priority**: É o motivo da funcionalidade. Sem a cópia dos volumes persistentes e das variáveis não existe restauração possível, e o backup do Coolify não cobre isso.

**Independent Test**: Publicar um app com um volume persistente contendo arquivos conhecidos e algumas variáveis de ambiente (uma delas secreta); disparar o backup; verificar que aparece um backup concluído no destino configurado contendo todos os arquivos do volume e todas as variáveis, e que o conteúdo secreto não fica legível em texto claro.

**Acceptance Scenarios**:

1. **Given** um app publicado com publicação gerenciada pelo Averitor, com volume(s) persistente(s) e variáveis, **When** chega o horário do backup agendado, **Then** o sistema copia o conteúdo de todos os volumes persistentes e todas as variáveis do app e registra um backup concluído com data, tamanho e destino.
2. **Given** um app publicado cujo volume persistente está no mesmo servidor do Averitor, **When** o backup é executado, **Then** o conteúdo do volume é copiado sem que a pessoa precise liberar acesso manual a pastas.
3. **Given** um app publicado cujo destino de publicação está em outro servidor, **When** o backup é executado, **Then** apenas as variáveis são copiadas e o app aparece como "só variáveis" com o motivo (volumes de servidor remoto ainda não suportados).
4. **Given** variáveis marcadas como secretas, **When** o backup é gravado em qualquer destino (pasta, Drive ou S3), **Then** o arquivo não expõe esses valores em texto claro.
5. **Given** um app publicado sem volumes persistentes, **When** o backup é executado, **Then** apenas as variáveis são copiadas e o backup é registrado como concluído (sem erro por "não haver volumes").

---

### User Story 2 - Restaurar o app publicado a partir de um backup (Priority: P1)

Depois de uma falha (volume apagado, servidor perdido, alteração indevida), quem administra quer restaurar os dados e as variáveis do app publicado a partir de um backup escolhido, a partir do próprio Averitor.

**Why this priority**: Um backup que não pode ser restaurado não protege nada; os dados e as variáveis são salvos justamente "para poder restaurar".

**Independent Test**: Com um backup existente, apagar os arquivos do volume e alterar uma variável do app publicado; restaurar o backup pela tela do Averitor; confirmar que os arquivos voltaram idênticos, as variáveis voltaram aos valores do backup e o app volta a funcionar.

**Acceptance Scenarios**:

1. **Given** um backup concluído de um app publicado, **When** o administrador escolhe restaurar e confirma, **Then** os volumes persistentes voltam ao conteúdo do backup e as variáveis do app no destino de publicação voltam aos valores do backup.
2. **Given** uma restauração em andamento, **When** ela termina, **Then** o app é reiniciado e a pessoa vê o resultado (sucesso ou o motivo da falha).
3. **Given** que a restauração vai sobrescrever dados atuais, **When** o administrador pede para restaurar, **Then** o sistema pede confirmação explícita e guarda antes uma cópia de segurança do estado atual (para desfazer), como nos backups de apps existentes.
4. **Given** um destino de publicação novo ou recriado (app apagado e republicado), **When** o administrador restaura um backup, **Then** o app é recomposto com os dados e variáveis do backup no novo destino.

---

### User Story 3 - Acompanhar e configurar os backups dos apps publicados (Priority: P2)

O administrador quer ver, na área de backups já existente, a situação dos backups dos apps publicados (último sucesso, falhas, tamanho), disparar um backup na hora e decidir quais apps entram, usando os mesmos destinos (Averitor Padrão, Google Drive, S3) e a mesma política de agendamento e retenção já usados nos demais backups.

**Why this priority**: Dá visibilidade e controle; o backup em si (US1) já protege os dados mesmo com configuração padrão.

**Independent Test**: Abrir Governança → Backups, ver o app publicado listado com a data do último backup, disparar um backup manual e ver o novo item aparecer; desativar o backup de um app e confirmar que ele deixa de ser copiado.

**Acceptance Scenarios**:

1. **Given** apps publicados com e sem backup, **When** o administrador abre a tela de backups, **Then** vê para cada app publicado o último backup concluído, o último erro (se houver) e o destino usado.
2. **Given** um app publicado, **When** o administrador clica em "fazer backup agora", **Then** um backup é executado e aparece na lista ao concluir.
3. **Given** um app com backup desativado, **When** chega o horário agendado, **Then** nada é copiado para ele.
4. **Given** um app cujos volumes passaram do limite de tamanho, **When** alguém tenta ligar, reiniciar ou republicar o app **pelo Averitor**, **Then** a ação é recusada com o motivo e a indicação de a quem pedir aumento, e o app em execução permanece no ar.
5. **Given** uma falha em um backup (destino inacessível, servidor fora do ar), **When** isso acontece, **Then** o administrador é alertado com o motivo, a falha de um app não impede o backup dos demais, e o último backup bom continua disponível.

---

### User Story 4 - Cobertura clara do que é e do que não é protegido (Priority: P3)

Quem administra precisa saber, antes de depender do backup, quando ele **não** pode ser feito: app publicado fora do Averitor, destino de publicação sem acesso aos volumes, volumes grandes demais, etc.

**Why this priority**: Evita falsa sensação de segurança; é um aviso, não bloqueia o valor central.

**Independent Test**: Cadastrar um app cujo destino não permite acesso aos volumes e confirmar que a tela mostra "sem cobertura" com o motivo e o que fazer, em vez de mostrar um backup aparentemente saudável.

**Acceptance Scenarios**:

1. **Given** um app cujos volumes não podem ser lidos (por exemplo, destino em outro servidor), **When** o administrador vê a lista, **Then** o app aparece como "só variáveis" ou "sem cobertura" com o motivo.
2. **Given** um app publicado por fora do Averitor, **When** o administrador vê a lista, **Then** esse app não aparece como protegido por esta funcionalidade.

---

### User Story 5 - Monitorar o consumo dos apps publicados na tela de Operações (Priority: P2)

O administrador quer ver, na tela de Operações que já mostra os ambientes de edição, quanto cada app publicado gerenciado pelo Averitor consome de **armazenamento**, **memória** e **processamento**, e se está ligado, para perceber um app pesado ou perto do limite de volumes antes de virar problema.

**Why this priority**: Complementa o limite de volumes (US3) com visibilidade do consumo; entrega valor sozinha, mas depende da mesma descoberta dos apps no servidor.

**Independent Test**: Com um app publicado rodando no mesmo servidor, abrir Operações e ver o app listado com estado, memória, processamento e armazenamento atualizados; gerar carga e ver os valores mudarem; parar o app e ver estado "parado" com memória e processamento zerados.

**Acceptance Scenarios**:

1. **Given** apps publicados gerenciados pelo Averitor no mesmo servidor, **When** o administrador abre Operações, **Then** vê, para cada app, estado, memória em uso, processamento em uso e armazenamento (tamanho dos dados persistentes) com o limite de volumes ao lado, e a hora da última medição.
2. **Given** um app parado, **When** o administrador abre Operações, **Then** o app aparece como parado, com memória e processamento zerados e o último armazenamento medido.
3. **Given** um app cujo destino está em outro servidor (ou não é encontrado neste servidor), **When** o administrador abre Operações, **Then** o app aparece como "sem monitoramento" com o motivo, sem valores inventados.
4. **Given** um app com armazenamento acima de 80% (e de 100%) do limite, **When** o administrador abre Operações, **Then** o app é destacado com a faixa correspondente (como nas cotas da central).
5. **Given** o histórico de consumo, **When** o administrador consulta o histórico de um app, **Then** vê a evolução de memória, processamento e armazenamento nos últimos 7 dias (mesma retenção das métricas de operação).

---

### Edge Cases

- Volume em uso durante a cópia (arquivos mudando, bancos SQLite abertos): o app nunca é pausado; a cópia é consistente de falhas (equivalente a uma queda de energia), e o app restaurado deve conseguir abrir seus dados como após uma queda. Escrita muito intensa no instante da cópia pode, raramente, exigir recuperação do banco pelo próprio app.
- Servidor do destino de publicação fora do ar ou inacessível no horário do backup: falha registrada, alerta, nova tentativa no próximo ciclo; nenhum backup parcial é apresentado como bom.
- Volume acima do limite de tamanho do app (FR-022): o app em execução **não** é derrubado, mas não pode ser ligado, reiniciado nem republicado até o limite subir ou o volume diminuir; a pessoa vê o motivo e a quem pedir mais espaço. O backup do volume desse app é pulado com alerta (as variáveis continuam sendo copiadas) e o app aparece como "só variáveis" com o motivo "acima do limite".
- Restaurar um backup cujo volume excede o limite atual do app (por exemplo, limite reduzido depois): a restauração é recusada com o motivo, antes de sobrescrever qualquer dado.
- Variáveis que contêm valores multilinha, vazios ou caracteres especiais: restauradas exatamente como estavam.
- Variável existente no destino mas ausente no backup na restauração: é removida (as variáveis ficam exatamente como no backup); a confirmação da restauração lista o que será removido, e a cópia de segurança prévia guarda os valores atuais para desfazer.
- App apagado do Averitor: backups externos já feitos não são apagados (mesma regra dos backups de apps existentes).
- Dois backups do mesmo app ao mesmo tempo (agendado e manual): apenas um executa por vez.
- Destino de armazenamento (Drive/S3) indisponível: o backup local é mantido e o envio externo é reportado como falho, como nos backups atuais.
- Restauração para um app com volumes diferentes dos do backup (volume adicionado ou removido depois): o sistema informa as diferenças antes de confirmar.
- Tenant com slug alterado ou apps com o mesmo nome em tenants diferentes: os backups de um tenant nunca aparecem na pasta de outro; mudar o slug não deve perder o acesso aos backups já feitos.
- Disco do servidor sem espaço livre suficiente para o arquivo temporário do backup: o backup é recusado antes de começar, com mensagem clara e alerta, sem afetar o app nem os demais backups.

## Requirements *(mandatory)*

### Functional Requirements

- **FR-001**: O sistema MUST permitir backup dos **volumes persistentes** e das **variáveis de ambiente** de todo app cuja publicação é gerenciada pelo Averitor.
- **FR-002**: O sistema MUST fazer o backup automaticamente, segundo o agendamento e a retenção já usados nos backups de apps, sem ação manual da pessoa.
- **FR-003**: O sistema MUST permitir disparar um backup manual de um app publicado a qualquer momento.
- **FR-004**: O sistema MUST copiar e restaurar os volumes persistentes de apps cujo destino de publicação está no **mesmo servidor** do Averitor, sem exigir que a pessoa libere acesso manual a pastas. Para destino em **outro servidor**, o sistema MUST proteger as variáveis e MUST sinalizar que os volumes não são cobertos nesta versão (acesso a volumes remotos fica para uma versão futura).
- **FR-005**: O sistema MUST gravar o backup nos mesmos destinos dos demais backups (Averitor Padrão, Google Drive, S3/B2/R2), respeitando a escolha de armazenamento (local, externo ou ambos) já configurada.
- **FR-006**: O sistema MUST proteger o conteúdo do backup que inclui variáveis (especialmente as secretas) de modo que ele não fique legível em texto claro no destino, e MUST permitir restaurar com a chave do tenant, derivada da chave mestra da instalação (a mesma que protege os segredos do tenant).
- **FR-007**: O sistema MUST permitir **restaurar** um backup escolhido: devolver o conteúdo dos volumes persistentes e as variáveis do app no destino de publicação, e reiniciar o app. As variáveis MUST ficar exatamente como no backup: as que não estavam nele são removidas.
- **FR-008**: O sistema MUST exigir confirmação explícita antes de restaurar e MUST guardar uma cópia do estado atual antes de sobrescrever, permitindo desfazer.
- **FR-009**: O sistema MUST permitir restaurar em um destino de publicação recriado (app apagado e publicado de novo) a partir de um backup existente.
- **FR-010**: O sistema MUST registrar cada backup e cada restauração com data, app, tamanho, destino, situação (concluído, falhou, em andamento) e motivo da falha, e MUST manter esse histórico consultável pelo administrador por 90 dias.
- **FR-011**: O sistema MUST alertar o administrador quando um backup ou restauração falhar, sem interromper os backups dos demais apps, e MUST manter o último backup bom disponível.
- **FR-012**: O sistema MUST exibir, na área de backups existente, a situação dos apps publicados (último backup, último erro, destino, cobertura) e permitir ligar ou desligar o backup por app. O backup MUST vir **ligado por padrão** para todo app com publicação gerenciada pelo Averitor (inclusive os já publicados quando a funcionalidade é ativada).
- **FR-013**: O sistema MUST indicar claramente os apps **sem cobertura** (volumes inacessíveis, destino em outro servidor, publicado fora do Averitor) e o motivo, em vez de exibir um backup aparentemente saudável.
- **FR-014**: O sistema MUST executar no máximo um backup ou restauração por app por vez e limitar a carga simultânea, para não degradar o Averitor nem os apps em produção. O backup MUST NOT pausar nem reiniciar o app.
- **FR-015**: O sistema MUST aplicar a retenção configurada, apagando apenas backups antigos de apps publicados e nunca o último backup bom, e MUST manter no máximo as 3 cópias de segurança mais recentes feitas antes de restaurar, por app.
- **FR-016**: O sistema MUST restringir listar, baixar, fazer backup manual, ligar/desligar e restaurar esses backups somente a administradores (do tenant, ou da instalação no modo standalone), pois eles contêm segredos; membros comuns da área não têm acesso. MUST isolar os backups por tenant na instalação multi-tenant (mesma segregação dos backups de apps existentes).
- **FR-017**: O sistema MUST manter os backups de apps publicados existentes quando o app é apagado do Averitor (o destino externo não é limpo automaticamente).
- **FR-018**: O sistema MUST verificar a integridade do backup ao concluir (conferência do conteúdo gravado) e registrar o resultado.
- **FR-019**: Esta funcionalidade MUST ser aditiva: em instalações sem apps publicados ou sem destino de publicação, nada muda, e os backups de apps e do Averitor existentes continuam listados e restauráveis (a reorganização de pastas segue os FR-025 a FR-027).
- **FR-020**: Todo texto novo visível ao usuário MUST seguir o sistema de idiomas do produto (pt-BR padrão).
- **FR-021**: O sistema MUST medir o tamanho dos volumes persistentes de cada app a cada ciclo de backup e antes de ligar, reiniciar ou republicar o app, e exibi-lo ao administrador junto do limite aplicável.
- **FR-022**: O sistema MUST aplicar um **limite de tamanho de volumes por app**, com um valor padrão global da instalação (5 GB por app) e valores diferentes definíveis por tenant e por app. Quando o tamanho passa do limite, o sistema MUST recusar ligar, reiniciar e republicar o app **quando a ação é feita pelo Averitor** (interface, API, gancho de deploy do Averitor e retomada de tenant), sem derrubar o app que já está em execução, explicar o motivo e indicar a quem pedir aumento (contato definido pelo super admin ou administrador da instalação), e MUST pular o backup do volume com alerta.
- **FR-023**: Somente o super admin da central (na instalação multi-tenant) ou o administrador da instalação (no standalone) MUST poder definir o limite padrão e os limites por tenant e por app; administradores de tenant MUST NOT conseguir aumentar o próprio limite. Esse mesmo perfil define o contato mostrado na recusa. O acesso às telas e rotas de backup segue o FR-016.
- **FR-024**: O sistema MUST liberar o app para ligar novamente assim que o tamanho dos volumes volte a ficar dentro do limite (por redução do volume ou aumento do limite), sem passo adicional além de ligar o app.
- **FR-025**: O sistema MUST usar, para os backups de apps publicados, a **mesma configuração de destino** já existente (Averitor Padrão e a integração externa escolhida), sem nova conexão, e MUST organizar os arquivos em subpastas separadas dentro da pasta configurada: `workspaces/` para os backups dos workspaces (ambientes de edição) e `apps/` para os dos apps publicados, cada uma com uma subpasta por app. O backup do próprio Averitor MUST permanecer na raiz da pasta configurada.
- **FR-026**: Na instalação multi-tenant, a raiz de cada tenant MUST ser uma pasta com o **slug** do tenant, contendo `apps/` e `workspaces/` dentro dela nos destinos externos (Averitor Padrão da central e integração própria: Google Drive e S3/B2/R2). Na pasta local do servidor, os IDs de app são únicos na instalação, então o layout local é `backups/apps/<app>` e `backups/workspaces/<app>`, sem pasta de tenant.
- **FR-027**: A reorganização das pastas MUST NOT fazer perder nem tornar inacessível nenhum backup de workspace já existente: os backups anteriores à mudança continuam listados e restauráveis, e passam a seguir o novo layout (por migração ou por leitura do layout antigo, a definir no planejamento).
- **FR-028**: O sistema MUST exibir, na tela de Operações, os apps publicados com publicação gerenciada pelo Averitor, com estado (ligado, parado, desconhecido), memória em uso, processamento em uso, armazenamento dos dados persistentes, o limite de volumes aplicável e a hora da última medição, apenas para administradores.
- **FR-029**: O sistema MUST coletar o consumo desses apps no mesmo ritmo das métricas atuais de ambientes e MUST guardar o histórico com a retenção de métricas de operação (7 dias), sem processo residente novo e mantendo o plano de controle abaixo de 512 MB de memória (orçamento da constituição), inclusive com 50 apps publicados monitorados.
- **FR-030**: O sistema MUST marcar como "sem monitoramento", com o motivo, o app cujo consumo não pode ser lido (destino em outro servidor, app não encontrado neste servidor, destino sem suporte), e MUST NOT exibir valores estimados ou antigos como se fossem atuais.
- **FR-031**: O sistema MUST destacar na Operação o app com armazenamento a partir de 80% e de 100% do limite de volumes, e MUST alertar o administrador ao cruzar 100% (mesmo canal dos demais alertas).

### Key Entities

- **Backup de app publicado**: cópia de um app publicado num momento; contém o conteúdo dos volumes persistentes e as variáveis; atributos: app, data, tamanho, destino(s), situação, resultado da verificação, origem (agendado, manual, antes de restaurar).
- **Volume persistente**: área de dados do app em produção, mantida no servidor do destino de publicação; pertence a um app; pode ser vazio, não existir ou ser inacessível.
- **Variável do app publicado**: par nome/valor configurado no destino de publicação; pode ser secreta; faz parte do backup e é restaurada com ele.
- **Destino de publicação**: onde o app publicado roda (hoje o Coolify), no mesmo servidor do Averitor ou em outro; define por onde os volumes são acessados.
- **Configuração de backup do app publicado**: se o backup está ligado para o app (padrão: ligado) e a cobertura atual (completa, só variáveis, sem cobertura, com o motivo).
- **Limite de volumes do app**: tamanho máximo permitido para os volumes persistentes de um app; tem valor padrão global (5 GB) e exceções por tenant e por app; define se o app pode ser ligado.
- **Amostra de consumo do app publicado**: medição periódica de memória, processamento e armazenamento de um app publicado, com data; alimenta a tela de Operações e o histórico de 7 dias.
- **Restauração**: operação que devolve volumes e variáveis de um backup a um app publicado; registra a cópia de segurança do estado anterior.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Em um app publicado de teste com volumes e variáveis, 100% dos arquivos do volume e 100% das variáveis (inclusive secretas, multilinha e vazias) são restaurados idênticos aos do momento do backup.
- **SC-002**: O administrador consegue restaurar um app publicado a partir de um backup em até 5 minutos de interação (excluindo o tempo de cópia de dados), usando só a interface do Averitor.
- **SC-003**: Nenhum valor secreto das variáveis é legível em texto claro em qualquer destino (pasta, Drive, S3) em 100% dos backups verificados.
- **SC-004**: Em 100% dos apps com publicação gerenciada pelo Averitor, a tela de backups mostra a situação correta (protegido, só variáveis ou sem cobertura com motivo) — nenhum app aparece protegido sem backup bom recente.
- **SC-005**: Em até 15 minutos após uma falha de backup, o administrador é alertado com o motivo, e os backups dos demais apps seguem normalmente.
- **SC-006**: A execução do backup não derruba o app em produção e não aumenta em mais de 20% o tempo de resposta do app durante a cópia, medido em app de teste (app sem interrupção em 100% dos backups, pois o backup nunca pausa nem reinicia o app).
- **SC-007**: Para destino no mesmo servidor, a cobertura de volumes funciona sem nenhum passo manual de liberação de pastas; para destino em outro servidor, 100% dos casos aparecem como "só variáveis" com o motivo, nunca como protegidos por completo.
- **SC-008**: Em 100% dos casos em que os volumes de um app passam do limite, ligar, reiniciar ou republicar **pelo Averitor** é recusado com mensagem clara em até 5 segundos, o app em execução continua no ar, e ligar volta a funcionar em até 1 minuto após o limite subir ou o volume diminuir.
- **SC-009**: Em 100% dos backups gravados (Averitor Padrão, Drive e S3), os arquivos de workspaces ficam em `workspaces/`, os de apps publicados em `apps/` e o do Averitor na raiz; no multi-tenant, nos destinos externos, 0 arquivos de um tenant aparecem fora da pasta do seu slug (a pasta local do servidor usa a mesma estrutura `apps/` e `workspaces/`, sem pasta de tenant), e 100% dos backups de workspaces existentes continuam listados e restauráveis após a mudança.
- **SC-010**: Um app publicado no mesmo servidor aparece na tela de Operações com memória, processamento e armazenamento atualizados em no máximo 2 minutos após uma mudança de consumo, e 100% dos apps não monitoráveis aparecem como "sem monitoramento" com motivo.

## Assumptions

- A funcionalidade vale apenas para apps com publicação gerenciada pelo Averitor; hoje o único destino de publicação é o Coolify, mas a funcionalidade deve ser pensada para outros destinos no futuro.
- Os destinos de armazenamento, o agendamento, a retenção, os alertas e a segregação por tenant são os já existentes dos backups de apps; esta funcionalidade os reaproveita em vez de criar novos.
- O backup é feito com o app em execução, sem pausa (decisão da clarificação de 2026-11-04): a cópia é consistente de falhas, não necessariamente transacionalmente consistente para bancos de arquivo em escrita intensa. Pausa opcional por app fica para evolução futura.
- A chave de proteção dos backups é derivada da chave mestra da instalação **por tenant** (o mesmo mecanismo que protege os segredos de cada tenant); um tenant não abre o backup de outro. Guardar a chave mestra fora do servidor continua sendo responsabilidade da empresa.
- Backups de **imagem** do app não fazem parte do escopo: a imagem é reconstruída a partir do Git na publicação; só o que não está no Git (dados e variáveis) é copiado.
- Bancos de dados gerenciados como serviço próprio do destino de publicação (por exemplo, um PostgreSQL criado no Coolify) estão fora do escopo desta versão; o escopo são volumes persistentes de apps e suas variáveis.
- Não há migração de backups antigos; a funcionalidade começa a proteger a partir da ativação.
- Decisão (2026-11-04): volumes de destino em outro servidor ficam **fora do escopo** desta versão; o mecanismo de acesso (agente no servidor do Coolify ou SSH) será definido numa spec futura. Nesta versão a pasta dos volumes do Coolify no mesmo servidor é acessada pelo Averitor sem passos manuais da pessoa (a forma exata é decisão do planejamento).
- O limite de volumes (FR-022) só pode ser aplicado onde os volumes são medidos, isto é, destinos no mesmo servidor do Averitor; em destino de outro servidor não há medição nem bloqueio nesta versão. Ele é um limite próprio dos apps publicados, separado da cota de disco por tenant da spec 006.
- Os backups de workspaces existentes hoje ficam numa pasta por app na raiz da pasta configurada (e, no multi-tenant, numa subpasta do tenant por identificador); o novo layout `workspaces/`/`apps/` e a pasta do tenant por slug passam a valer também para eles (FR-025 a FR-027). Como migrar o que já existe e o que ocorre ao mudar o slug de um tenant é decisão do planejamento.
- O monitoramento (FR-028 a FR-031) cobre o consumo **do app publicado** e só funciona onde o Averitor alcança o servidor de publicação (mesmo servidor, nesta versão); não inclui a saúde do servidor do Coolify, disponibilidade (uptime) nem limites de memória e processamento configurados no Coolify, que continuam sendo geridos por ele. Processamento é mostrado em milésimos de núcleo, como nos ambientes de edição.
- Pushes no Git que acionam o deploy direto no Coolify não passam pelo Averitor e **não** são bloqueados pelo limite de volumes nesta versão (o Averitor não fica no caminho de dados dos apps); desligar o deploy automático acima do limite fica como evolução futura.
- Um agente de servidor de ambientes (spec 005) mais antigo continua funcionando: a central fala com ele no layout de pastas que ele conhece.
- Em uma instalação nova (perda do servidor do Averitor), a ordem de recuperação é: restaurar primeiro o backup do próprio Averitor (que traz os apps e as conexões) e só depois os backups dos apps publicados; a restauração do app publicado pressupõe que o app exista no Averitor.
