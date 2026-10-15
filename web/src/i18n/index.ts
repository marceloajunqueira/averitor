import ptBR from './pt-BR.json';

type Catalog = Record<string, string>;
type Params = Record<string, string | number>;

const catalogs: Record<string, Catalog> = { 'pt-BR': ptBR };
const fallbackLocale = 'pt-BR';
let current = fallbackLocale;

/** Idiomas com catálogo carregado. */
export function availableLocales(): string[] {
  return Object.keys(catalogs);
}

/** Escolhe o idioma: o pedido, se existir; senão o prefixo do idioma; senão pt-BR. */
export function setLocale(locale: string): string {
  const exact = availableLocales().find((l) => l.toLowerCase() === locale.toLowerCase());
  const prefix = availableLocales().find(
    (l) => l.split('-')[0] === locale.split('-')[0]?.toLowerCase(),
  );
  current = exact ?? prefix ?? fallbackLocale;
  document.documentElement.lang = current;
  return current;
}

export function currentLocale(): string {
  return current;
}

const defaultLocale = 'en-US';

/** Idioma inicial de quem ainda não escolheu um: o primeiro idioma do navegador com catálogo; senão inglês. */
export function detectLocale(preferred?: readonly string[]): string {
  const wanted =
    preferred ??
    (typeof navigator === 'undefined'
      ? []
      : navigator.languages?.length
        ? navigator.languages
        : [navigator.language]);
  const locales = availableLocales();
  for (const w of wanted) {
    const lower = w.toLowerCase();
    const found =
      locales.find((l) => l.toLowerCase() === lower) ??
      locales.find((l) => l.split('-')[0]?.toLowerCase() === lower.split('-')[0]);
    if (found) return found;
  }
  return defaultLocale;
}

/** Traduz uma chave; ausente no idioma atual cai em pt-BR e, por fim, na própria chave. */
export function t(key: string, params?: Params): string {
  const text = catalogs[current]?.[key] ?? catalogs[fallbackLocale]?.[key] ?? key;
  if (!params) return text;
  return text.replace(/\{(\w+)\}/g, (_, name: string) => String(params[name] ?? `{${name}}`));
}

/** Registra um catálogo adicional (novos idiomas são só um arquivo JSON). */
export function registerCatalog(locale: string, catalog: Catalog): void {
  catalogs[locale] = catalog;
}
