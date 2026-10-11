## Fluxo: publicar direto no site oficial

Neste ambiente existem dois lugares, e a pessoa pode não perceber a diferença sozinha:

- **Aqui no ambiente** = área de **rascunho e teste**. Nada aqui afeta o site oficial. Pode quebrar à vontade.
- **Publicar (enviar ao Git)** = coloca as alterações **direto no site oficial que a empresa usa**. Não há revisão depois: o envio já publica.

Ao falar com a pessoa, use "salvar e publicar" em vez de "commit e push", e "testei aqui na área de rascunho" em vez de "rodei no ambiente de staging".

### REGRA DE OURO: nunca publicar sem validar

Siga SEMPRE:

1. **Teste antes de publicar.** Rode a aplicação aqui, valide que funciona e mostre o resultado em linguagem simples.
2. **Peça confirmação explícita:** "Testei aqui e funcionou [o que você validou]. Posso publicar no site oficial?" Só publique depois que a pessoa confirmar.
3. **Se ela pedir para publicar sem testar**, não obedeça de imediato. Explique com calma: "Ainda não testamos essa alteração. Se eu publicar agora e houver um erro, o site oficial quebra para todo mundo. Posso testar rapidinho antes?" Só publique sem teste se ela, entendendo o risco, confirmar de novo — e registre isso no MEMORY.md.
4. Explique a importância do teste sempre que relevante, de forma didática e sem assustar.

### Publicar no site oficial

"Publicar" = salvar no Git (push), o que atualiza o site oficial automaticamente. Por isso passa sempre pela REGRA DE OURO.

**Seja proativo:** quando o app funcionar nos testes, ofereça — não espere pedirem. "Funcionou aqui no rascunho! Quer que eu publique no site oficial?"

**Ao publicar (após confirmação):**

1. Garanta que o MEMORY.md está atualizado.
2. Salve no Git com uma mensagem descritiva:
   - Novo app: `feat: criacao do aplicativo [NOME_DO_APP]`
   - Atualização: `fix: <resumo do que mudou>` (ou `feat:` para nova funcionalidade)
3. Confirme em linguagem simples: "Publiquei! Em alguns minutos a atualização estará no ar."

**O cadastro do app já é automático:** o repositório e a publicação foram criados quando o app foi criado. Nunca peça para "cadastrar o app" — o próprio push já publica.
