# Quickstart: validar Hosts de Ambientes

Pré-requisitos: uma central (multi-tenant ou standalone) com um domínio HTTPS para o proxy de IA (Domains do Coolify → porta 8090), e uma segunda VPS Linux com Docker e Coolify/proxy reverso que publique o domínio do agente.

1. **Compatibilidade**: atualizar uma instalação existente. Esperado: nenhum host novo exigido, nenhuma tela nova,
   ambientes existentes iguais; `GET /platform/hosts` mostra só o servidor local.
2. **Cadastrar** (US1): em Operação → Servidores, "Adicionar servidor" com nome e URL HTTPS do agente.
   Copiar o comando/compose e subi-lo na VPS (docker-socket-proxy + `averitor agent`, domínio no Domains do Coolify). "Testar conexão": Docker, arquitetura,
   memória, disco, imagem e permissões ok → "Ativar". Cadastrar o mesmo servidor de novo (ou o local) é recusado. Anotar o tempo total (meta: menos de 10 minutos, SC-001).
3. **Colocação** (US2): com o local ativo, abrir ambientes até passar do limite de segurança; os seguintes nascem no
   remoto sem a pessoa notar. Verificar que editor, terminal, prévia, janelas, IA (pelo proxy, sem chave real) e
   desligamento por inatividade funcionam no remoto. Desativar o local: novos ambientes só no remoto; os do local seguem.
4. **Sem capacidade**: desativar todos; abrir um ambiente novo → mensagem de "sem capacidade", alerta ao super admin,
   nada alterado.
5. **Queda** (US3): parar o agente (ou bloquear a porta). Em ≤ 2 min o host fica *indisponível*, os ambientes dele
   aparecem como indisponíveis, os de outros hosts e o painel seguem normais; religar → volta sozinho e reconcilia.
6. **Isolamento** (FR-012): dois tenants no mesmo host; de dentro de um ambiente tentar alcançar o do outro e o agente:
   falha.
7. **Regras** (US5): restringir o tenant A ao host X; novos ambientes dele só no X; os já colocados em outro ficam e
   aparecem marcados.
8. **Backups** (US6): backup manual, restauração e diário no remoto; lista igual; uma queda não impede os dos outros hosts.
9. **Esvaziar e mover** (US7): pôr em esvaziamento, mover um ambiente desligado ao outro host; conferir contagem e tamanho,
   abrir no destino, confirmar a limpeza da origem. Interromper um movimento no meio: o original segue intacto.
10. **Perdido**: declarar o host perdido (nome + motivo); ambientes passam a *perdido*; um start posterior os recria do
    Git em outro host. Anotar o tempo até o ambiente recriado abrir (meta: menos de 5 minutos, SC-012).
11. **Remoção de tenant** com ambientes em dois hosts: pastas apagadas nos dois.
12. **Capacidade** (SC-008): com o local no limite, acrescentar um host do mesmo tamanho e confirmar que cabem pelo menos 90% mais ambientes ligados ao mesmo tempo.
13. **Desempenho**: 10 agentes falsos cadastrados, central sem ambientes ligados: memória do Averitor < 512 MB e custo
    da verificação medido.
