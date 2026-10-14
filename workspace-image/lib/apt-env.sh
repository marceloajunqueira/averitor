# Faz valer o que o craftero-apt instalou em ~/.local/apt/root (programas e bibliotecas), sem root.
# Carregado por BASH_ENV (todo bash não interativo, como os comandos da IA), pelo ~/.bashrc (terminais) e pelo início da
# prévia. Os caminhos são lidos a cada carga, então pacotes instalados depois também valem em processos novos.
# Só POSIX: roda também no sh.
_r="${HOME:-/home/craftero}/.local/apt/root"
if [ -d "$_r" ]; then
  _l=""
  for _d in "$_r"/usr/lib "$_r"/usr/lib/*-linux-gnu "$_r"/lib/*-linux-gnu; do
    [ -d "$_d" ] && _l="$_l:$_d"
  done
  case ":${LD_LIBRARY_PATH:-}:" in
    *":$_r/usr/lib:"*) ;;
    *) export LD_LIBRARY_PATH="${_l#:}${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}" ;;
  esac
  case ":$PATH:" in
    *":$_r/usr/bin:"*) ;;
    *) export PATH="$_r/usr/bin:$PATH" ;;
  esac
  # driver manager do ODBC: lê odbcinst.ini e odbc.ini daqui (a IA grava o odbcinst.ini do driver que instalou)
  [ -d "${HOME:-/home/craftero}/.local/apt/etc" ] && export ODBCSYSINI="${HOME:-/home/craftero}/.local/apt/etc"
fi
unset _r _l _d
true
