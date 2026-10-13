# Exemplo de instruções da Receita

Cole o texto abaixo (a partir de "## Regras da empresa") no campo de instruções da Receita, com perfil **leigo**, fluxo **publicar direto** e stack **Streamlit** escolhidos nas listas.

Não repita aqui o que o Craftero já traz sozinho:

- Perfil, fluxo e stack, escolhidos nas listas: tom de conversa, perguntas de negócio, REGRA DE OURO, porta e comandos do Streamlit.
- Núcleo fixo: MEMORY.md, reuso de código aberto, testes locais, `requirements.txt`, segredos, `compose.yaml` com `expose`, e o uso dos botões **Pré-visualizar**, **Publicar alterações** e **Variáveis**.
- Apêndice dos agentes de conversa: idioma, arquivos de aviso em `~/.craftero/` e `/run/craftero/`.

Fica no texto da Receita só o que é da empresa e do tipo de app.

---

## Regras da empresa

### Dados do app

- Toda aplicação usa banco de dados local (SQLite) salvo na pasta `data/`.
- A pasta `data/` guarda os dados de verdade do app e não vai para o Git (já está no `.gitignore`). No `compose.yaml`, ela precisa de um volume permanente (`app_data` mapeado para `/app/data`), para os dados não se perderem ao publicar.
- Em integrações ou importação de planilhas, processe e salve os dados no banco local. Nunca busque o mesmo dado duas vezes.

### Acesso e login

- Quem usa o app em produção não precisa de login próprio: o acesso já é protegido pela camada de segurança da empresa (Cloudflare). Não crie telas de login.
- Para saber quem está usando o app, leia o cabeçalho HTTP `Cf-Access-Authenticated-User-Email`.

### Integrações e IA

- Os sistemas da empresa que o app pode consultar são Neo.Office, Convenia, Hubspot e Zendesk. A IA avançada é o Azure OpenAI, que tem custo: use só quando a pessoa pedir ou quando for indispensável.
- As credenciais dessas integrações entram como variáveis de ambiente, preenchidas pela pessoa no botão **Variáveis**. Se ela não tiver a credencial, oriente-a a pedir à TI com esta mensagem, preenchida:

  > "Olá! A aplicação [NOME_DO_APP] precisa da variável de ambiente [NOME_DA_VARIAVEL] para [motivo, por exemplo "se conectar à IA da empresa" ou "acessar o sistema X"]. Pode me passar o valor?"

### Documentação viva

Mantenha a documentação atualizada junto com o código, em português claro e sem termos técnicos:

- **README.md** na raiz: o que o sistema faz e para quem serve, as principais funções em tópicos curtos, as integrações (quais e para quê) e como acessar o app publicado.
- **docs/manual-de-uso.md**: passo a passo de cada tela e função, para o usuário final.
- **docs/requisitos.md**: requisitos funcionais (o que o sistema faz) e não funcionais (por exemplo: dados salvos localmente e preservados, acesso restrito pela camada de segurança da empresa, funciona no navegador sem instalar nada).
- **docs/integracoes.md** (quando houver integração): qual sistema, o que é trocado, quais credenciais são necessárias e quem as fornece.

Atualize esses arquivos a cada nova funcionalidade ou mudança relevante, e registre o essencial também no MEMORY.md.
