/** Prefixo sob o qual o servidor entrega o Averitor (vazio na raiz); vem da meta averitor-base. */
export const BASE: string =
  document.querySelector<HTMLMetaElement>('meta[name="averitor-base"]')?.content ?? '';

/** Põe o prefixo em caminhos absolutos do próprio Averitor (/api/..., /w/...). */
export const withBase = (path: string): string =>
  path.startsWith('/') && !path.startsWith('//') ? BASE + path : path;

/** Tira o prefixo do caminho do navegador, deixando o caminho das rotas. */
export const stripBase = (path: string): string =>
  BASE && path.startsWith(BASE) ? path.slice(BASE.length) || '/' : path;
