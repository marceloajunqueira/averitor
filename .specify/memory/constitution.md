<!--
Sync Impact Report
- Version change: 1.2.1 → 1.3.0 (MINOR: princípio ampliado e orientação nova, spec 004)
- Modified principles: V (a chave real de um provedor de IA não é entregue ao ambiente de edição; todo
  tráfego de IA dos ambientes passa pelo proxy da plataforma, que mede o consumo por app e pessoa);
  VII (dois modos de instalação, standalone e multi-tenant, com o mesmo código e a mesma estrutura de
  dados; segregação dos dados e dos segredos por tenant)
- Modified sections: Restrições Técnicas e Operacionais (perfil super admin, só na plataforma; porte de
  referência com até 20 tenants na instalação multi-tenant)
- Added sections: none; Removed sections: none
- Templates: nenhum modelo alterado
- Follow-up TODOs: medir a memória do plano de controle com 50 tenants cadastrados antes da entrega
- Histórico: 1.2.1 (2026-10-09) foi:
- Version change: 1.2.0 → 1.2.1 (PATCH: esclarecimento de redação na exceção da spec 003)
- Modified principles: II (a exceção das interfaces de terceiros embutidas passa a dizer que o texto
  da interface própria segue o idioma do produto quando não há tradução no idioma do sistema, e
  que isso também é registrado como exceção documentada; a regra de i18n continua valendo para
  todo texto controlado pelo Averitor)
- Added sections: none; Removed sections: none
- Templates: nenhum modelo alterado
- Follow-up TODOs: none
- Histórico: 1.2.0 (2026-10-09) foi:
- Version change: 1.1.0 → 1.2.0 (MINOR: orientação ampliada por exceção restrita, spec 003)
- Modified principles: II (exceção: interfaces de terceiros embutidas no ambiente, como o editor e
  os agentes de código, ficam sujeitas a tema escuro e a exceções de acessibilidade documentadas)
- Modified sections: Restrições Técnicas e Operacionais (idioma padrão pt-BR, com escolha do admin
  entre os idiomas entregues)
- Added sections: none; Removed sections: none
- Templates: nenhum modelo alterado
- Follow-up TODOs: none
- Histórico: 1.1.0 (2026-10-08) foi:
- Version change: 1.0.0 → 1.1.0 (MINOR: orientação ampliada por exceções restritas, spec 002)
- Modified principles: II (exceção: gestão limitada da publicação liberável a membros da área);
  IV (verificação de acesso por gateway separado do plano de controle); V (nada é público por
  padrão; app público por decisão explícita do admin)
- Added sections: none; Removed sections: none
- Templates: nenhum modelo alterado
- Follow-up TODOs: none
- Histórico: 1.0.0 (2026-09-29) foi:
- Modified principles: placeholders [PRINCIPLE_1..5] replaced by 7 concrete principles:
  I. Leveza em Primeiro Lugar; II. Simplicidade para Não Técnicos;
  III. Provisionamento Nativo, Genérico e Idempotente; IV. Desacoplamento por Contrato;
  V. Segurança e Governança por Padrão; VI. O Trabalho do Usuário Nunca se Perde;
  VII. Self-Hosted e Pronto para Multi-Tenant
- Added sections: Restrições Técnicas e Operacionais; Fluxo de Desenvolvimento e Qualidade
- Removed sections: none
- Templates: plan/spec/tasks templates read this file at runtime; no template files modified
- Follow-up TODOs: none
-->
# Averitor Constitution

## Core Principles

### I. Leveza em Primeiro Lugar

- O plano de controle do Averitor, sem ambientes ligados e com a carga máxima da versão
  vigente cadastrada, MUST consumir menos de 512 MB de memória.
- Toda nova dependência, serviço auxiliar ou processo residente MUST ter justificativa
  explícita no plano (seção Complexity Tracking) e medição do impacto em memória.
- Funcionalidades fora do fluxo principal (Receita → repositório → ambiente → IA → publicação)
  MUST NOT ser adicionadas sem uma especificação aprovada.
- Ambientes de edição MUST ficar desligados quando ninguém os usa (TTL) e nascer desligados.

Justificativa: o sistema anterior consumia cerca de 3 GB ocioso; a leveza é a razão de existir
do Averitor e condição para ser self-hosted em servidores modestos.

### II. Simplicidade para Não Técnicos

- Toda tela do perfil user MUST usar linguagem não técnica, indicar o próximo passo possível e
  expor apenas as ações permitidas a esse perfil.
- Toda criação e manutenção (apps, áreas, Receitas, conexões, marca) MUST ser exclusiva do
  perfil admin; o user MUST NOT ter autonomia de configuração.
  Exceção (spec 002): o admin MAY liberar, app a app, a gestão limitada da publicação
  (variáveis e segredos, republicar/reiniciar/voltar versão, progresso e logs) aos membros da
  área, como já ocorre com o terminal. Acesso ao app, exposição pública e exclusão continuam
  exclusivos do admin.
- Todo texto exibido MUST vir do mecanismo de internacionalização nativo (pt-BR completo como
  base); textos fixos no código são proibidos.
- Toda interface MUST seguir Material Design em tema escuro e atender à WCAG 2.1 nível AA.
  Exceção (spec 003): interfaces de terceiros embutidas no ambiente (o editor e os agentes de
  código) MUST ser exibidas em tema escuro e MUST ter cada lacuna de acessibilidade que o
  Averitor não puder corrigir registrada como exceção documentada (agente, versão e lacuna),
  revista a cada atualização da versão do agente. O texto da interface própria desses agentes
  que não tiver tradução no idioma do sistema segue o idioma do produto e MUST entrar no mesmo
  registro. Os elementos controlados pelo Averitor
  (barras, botões, avisos, mensagens e telas próprias) continuam sujeitos integralmente à regra.
- Campos com valores conhecidos (área, Receita, pasta) MUST ser escolhidos em lista, nunca
  digitados livremente.

Justificativa: o público final são colaboradores leigos; cada termo técnico ou opção extra
reduz a adoção e aumenta o suporte.

### III. Provisionamento Nativo, Genérico e Idempotente

- Criação de repositório, preparação do ambiente e configuração da publicação MUST ser etapas
  nativas da plataforma, implementadas uma única vez e parametrizadas pela Receita.
- Lógica de provisionamento MUST NOT ser duplicada em modelos, scripts por Receita ou
  arquivos de infraestrutura específicos de um app.
- Cada etapa MUST ser idempotente, registrar seu estado (pendente, em andamento, concluída,
  falhou) e poder ser retomada a partir do ponto de falha sem criar recursos duplicados.
- Valores de ambiente (domínios, organizações, endereços de serviços) MUST vir de configuração
  do admin, nunca de valores fixos no código ou nas Receitas.

Justificativa: a duplicação de scripts por template no sistema anterior era a principal fonte
de erros e retrabalho.

### IV. Desacoplamento por Contrato

- Provedores de repositório (Gitea, GitHub), destinos de publicação (Coolify) e provedores de
  identidade (OIDC) MUST ser integrados por meio de um contrato comum; adicionar um novo
  provedor MUST NOT exigir mudança em Receitas ou apps existentes.
- O ambiente de edição (IDE e assistente de IA) MUST ser substituível alterando apenas a
  configuração da Receita.
- Apps publicados MUST ser independentes do plano de controle do Averitor: o Averitor cria e
  prepara o app no destino de publicação e MUST NOT ficar no caminho de dados dele pelo plano de
  controle; os apps MUST continuar funcionando com o Averitor fora do ar e podem estar em outro
  servidor. A verificação de acesso MAY ser feita por um gateway (processo separado do plano de
  controle) que valide sessões sem consultar o plano de controle e mantenha o último estado
  conhecido, de modo que quem já tem sessão siga acessando com o plano de controle parado.
  Apps de destinos sem gateway continuam totalmente independentes.

Justificativa: a estrutura base (repositório + ambiente + publicação) é o ativo duradouro;
IDEs, provedores e infraestrutura de publicação mudam com o tempo.

### V. Segurança e Governança por Padrão

- Nada é público por padrão: ambientes de edição MUST exigir autenticação pelo provedor de
  identidade e autorização por área; todo app publicado novo MUST exigir login e autorização.
  O admin MAY tornar um app público, com confirmação explícita e auditoria, sem prazo de
  expiração (spec 002).
- Credenciais (chaves de IA, tokens de provedores) MUST ser armazenadas protegidas, MUST NOT
  aparecer na interface do user nem em logs, e MUST aparecer mascaradas ao admin.
- A chave real de um provedor de IA MUST NOT ser entregue a um ambiente de edição: todo tráfego
  de IA dos ambientes MUST passar pelo proxy da plataforma, que mede o consumo por app e pessoa
  (spec 004).
- As instruções da Receita para a IA (AGENTS.md) MUST ser protegidas contra alteração dentro
  do ambiente e reaplicadas a cada abertura.
- Ações de criação, alteração, exclusão e mudanças de acesso MUST gerar registro de auditoria
  com autor e data.
- Toda entrada vinda de fora (usuários, provedores, webhooks) MUST ser validada, seguindo as
  práticas do OWASP Top 10.

Justificativa: os apps são construídos por leigos com ajuda de IA; a governança da empresa
depende de regras que o usuário e a IA não conseguem contornar.

### VI. O Trabalho do Usuário Nunca se Perde

- Todos os dados de um ambiente (arquivos, estado do editor, conversa com a IA, configurações)
  MUST ficar em armazenamento persistente próprio do app e sobreviver a pausa, desligamento
  por TTL e reinício do servidor.
- Retomar um ambiente MUST devolver exatamente o estado deixado, sem reinstalar ou recriar.
- Somente a exclusão explícita e confirmada pelo admin MAY apagar esses dados.
- Os dados persistentes MUST ficar em local único e documentado para o backup da empresa.

Justificativa: usuários leigos não entendem commits nem volumes; qualquer perda silenciosa
destrói a confiança na plataforma.

### VII. Self-Hosted e Pronto para Multi-Tenant

- O Averitor MUST poder ser instalado e operado pela empresa cliente sem depender de serviços
  hospedados pelo fornecedor do Averitor.
- Todo dado e toda configuração MUST pertencer a um tenant (a organização), mesmo quando houver
  um só. A instalação funciona em dois modos, definidos na instalação: *standalone* (um tenant,
  no domínio principal, em servidor dedicado; é o modo de qualquer instalação existente) e
  *multi-tenant* (vários tenants em subdomínios, com uma central de administração acima deles).
  Os dois modos MUST usar o mesmo código e a mesma estrutura de dados, e a conversão de
  standalone para multi-tenant MUST ser possível sem perda de dados (spec 004).
- Os dados de cada tenant MUST ficar segregados dos demais e da plataforma, e os segredos de cada
  tenant MUST ser protegidos por chave própria derivada da chave mestra da instalação.
- A marca (nome, logotipo, cores, textos) MUST ser configurável por organização sem alterar
  código.

Justificativa: o produto nasce para uso interno e precisa poder virar produto comercial
(self-hosted ou multi-tenant) sem reescrita.

## Restrições Técnicas e Operacionais

- A plataforma MUST funcionar atrás de túnel ou proxy reverso que exponha apenas tráfego web
  (TCP), sem exigir UDP ou conexões diretas.
- Porte de referência da v1: até 200 usuários, 500 apps e 20 ambientes ligados ao mesmo tempo
  em um único servidor e, no modo multi-tenant, até 20 tenants na mesma instalação; metas de
  desempenho MUST ser validadas nesse porte.
- Integrações da v1: Gitea (repositório e login), GitHub (repositório, com credencial da
  organização) e Coolify (publicação); modelos de IA via API compatível com OpenAI.
- Idioma padrão pt-BR; o admin MAY escolher outro entre os idiomas entregues pela plataforma
  (pt-BR e en-US na spec 003), e acrescentar um idioma MUST exigir apenas um novo catálogo de
  textos; perfis de tenant limitados a admin e user. Além deles existe, só na plataforma, o
  perfil super admin (no modo standalone, acumulado pelo admin da instalação).
- Retenções padrão: auditoria 12 meses (configurável); métricas de operação 7 dias.

## Fluxo de Desenvolvimento e Qualidade

- Todo trabalho MUST seguir o fluxo Spec Kit: especificação → esclarecimento → plano →
  tarefas → implementação; o plano MUST conter a verificação desta constituição.
- Cada etapa de provisionamento e cada adaptador de provedor MUST ter testes de integração
  que cubram sucesso, falha e retomada idempotente.
- O orçamento de memória do Princípio I MUST ser medido e registrado antes de cada entrega.
- Nenhuma entrega MAY conter textos de interface fora do mecanismo de internacionalização
  ou credenciais em código, configuração versionada ou logs.
- Revisões de código MUST verificar conformidade com os princípios acima.

## Governance

- Esta constituição prevalece sobre qualquer outra prática, especificação ou plano; conflitos
  MUST ser resolvidos alterando a especificação/plano ou emendando esta constituição.
- Emendas MUST ser feitas por alteração deste arquivo, com descrição do motivo, atualização do
  relatório de impacto e incremento de versão:
  MAJOR para remoção ou redefinição incompatível de princípio; MINOR para princípio ou seção
  nova ou orientação ampliada; PATCH para ajustes de redação.
- Todo plano (`/speckit-plan`) MUST executar a verificação de conformidade com esta
  constituição; violações MUST ser justificadas na seção Complexity Tracking do plano ou
  corrigidas antes das tarefas.
- A conformidade MUST ser revisada a cada nova especificação e antes de cada entrega.

**Version**: 1.3.0 | **Ratified**: 2026-09-29 | **Last Amended**: 2026-10-20
