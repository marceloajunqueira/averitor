import { withBase } from './base';

/** Roteador mínimo por History API; as páginas se registram com um padrão e um elemento. */
export interface Route {
  pattern: string;
  tag: string;
  adminOnly?: boolean;
  /** Carrega o módulo da página sob demanda (páginas pesadas, como o terminal). */
  load?: () => Promise<unknown>;
}

export interface Match {
  route: Route;
  params: Record<string, string>;
}

const routes: Route[] = [];

export function registerRoute(route: Route): void {
  routes.push(route);
}

export function matchRoute(path: string): Match | undefined {
  const parts = path.split('?')[0]!.split('/').filter(Boolean);
  for (const route of routes) {
    const pat = route.pattern.split('/').filter(Boolean);
    if (pat.length !== parts.length) continue;
    const params: Record<string, string> = {};
    const ok = pat.every((seg, i) => {
      if (seg.startsWith(':')) {
        params[seg.slice(1)] = decodeURIComponent(parts[i]!);
        return true;
      }
      return seg === parts[i];
    });
    if (ok) return { route, params };
  }
  return undefined;
}

export function navigate(path: string): void {
  history.pushState({}, '', withBase(path));
  window.dispatchEvent(new PopStateEvent('popstate'));
}
