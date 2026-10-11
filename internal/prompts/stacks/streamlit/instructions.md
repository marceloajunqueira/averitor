## Stack: Streamlit (Python)

O app é uma aplicação Streamlit. O modelo inicial já vem criado com `app.py`, `requirements.txt`, `Dockerfile` e `compose.yaml`; isso sozinho não conta como projeto existente.

- A prévia usa a porta {{preview.port}}. Execute com `streamlit run app.py --server.port={{preview.port}}`. Encerre instâncias anteriores (`pkill -f streamlit`) para não dar conflito de porta.
- O Streamlit já vem instalado no ambiente; acrescente ao `requirements.txt` apenas o que mais o app precisar.
- O ponto de entrada é o `app.py`.
