import { css, html, svg, type TemplateResult } from 'lit';
import { LOGOS } from './logos';

/** Estilo do selo do logotipo; entra nas páginas por pageStyles e na tela de login. */
export const logoStyles = css`
  .brand-logo {
    display: inline-grid;
    place-items: center;
    flex: none;
    width: var(--logo-size, 40px);
    height: var(--logo-size, 40px);
    border-radius: 12px;
    background: #ffffff;
    padding: calc(var(--logo-size, 40px) * 0.2);
  }
  .brand-logo svg {
    width: 100%;
    height: 100%;
  }
`;

/** Selo branco com o logotipo do serviço (cada marca mantém a própria cor, legível no tema escuro). */
export function brandLogo(key: string, size = 40): TemplateResult {
  const logo = LOGOS[key] ?? LOGOS.openid!;
  return html`<span
    class="brand-logo"
    style="--logo-size:${size}px"
    role="img"
    aria-label=${logo.title}
    >${svg`<svg viewBox="0 0 24 24" aria-hidden="true" focusable="false">${logo.paths.map(
      (p) => svg`<path d=${p.d} fill=${p.fill}></path>`,
    )}</svg>`}</span
  >`;
}

/** Nome do serviço de uma chave do catálogo de logotipos. */
export function brandName(key: string): string {
  return (LOGOS[key] ?? LOGOS.openid!).title;
}
