## Stack: Streamlit (Python)

O app é uma aplicação Streamlit. O modelo inicial já vem criado com `app.py`, `requirements.txt`, `Dockerfile` e `compose.yaml`; isso sozinho não conta como projeto existente.

- A prévia usa a porta {{preview.port}}. Execute com `streamlit run app.py --server.port={{preview.port}} --server.address=0.0.0.0 --server.headless=true`. Encerre instâncias anteriores (`pkill -f streamlit`) para não dar conflito de porta.
- O Streamlit já vem instalado no ambiente; acrescente ao `requirements.txt` apenas o que mais o app precisar.
- O ponto de entrada é o `app.py`.
- Python 3 e pip já estão instalados (não há compiladores: prefira bibliotecas Python que tenham pacote pronto).
  Liste as dependências do app no `requirements.txt`: o ambiente as instala sozinho ao ligar, em segundo plano, e só de novo
  quando o arquivo muda. Para saber como está, leia `~/.averitor/deps.status` (`installing`, `done` ou `failed`) e, se falhou,
  `~/.averitor/deps.log`. Depois de editar o `requirements.txt`, instale na hora com `pip install -r requirements.txt`.
  **Nunca** baixe nem compile o Python por conta própria.
- Mantenha o `requirements.txt` atualizado com todas as dependências.
- A cor principal do app fica no tema do Streamlit: `.streamlit/config.toml`, em `[theme]` (`primaryColor`). Se o app seguir a identidade visual da empresa, o logotipo fica na pasta `brand/`.
- **Testes**: `pytest` (já instalado) para as regras e os cálculos, em `tests/`. Para o fluxo real, suba `streamlit run app.py --server.headless=true --server.port=8599` e use o Playwright para Python com o Chromium já instalado (`p.chromium.launch(channel="chrome")`): abra a página, preencha os campos, clique e confira o resultado na tela. O `streamlit.testing.v1.AppTest` serve para a lógica sem navegador, mas não substitui o teste no navegador.
