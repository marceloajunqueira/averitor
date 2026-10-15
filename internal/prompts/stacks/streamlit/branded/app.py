import glob

import streamlit as st

logos = glob.glob("brand/logo.*")

st.set_page_config(page_title="Novo aplicativo", page_icon=logos[0] if logos else None)

if logos:
    st.image(logos[0], width=160)
st.title("Novo aplicativo")
st.write("Este é o modelo inicial. Converse com o assistente para construir a ferramenta.")
