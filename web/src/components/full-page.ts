import { css, html, type TemplateResult } from 'lit';
import { get } from '../api/client';
import type { MyApp } from '../api/types';
import { t } from '../i18n';
import { icon } from './icons';

/**
 * Páginas de tela cheia (editor e terminal): ocupam toda a área ao lado do menu e abaixo da barra do topo, sem a
 * largura máxima do conteúdo, e levam um cabeçalho com o botão de voltar e o nome do app.
 */
export const fullPageStyles = css`
  :host {
    position: fixed;
    z-index: 1;
    top: var(--shell-top, 64px);
    left: var(--shell-left, 0px);
    right: 0;
    bottom: 0;
    display: flex;
    flex-direction: column;
    background: var(--md-sys-color-surface);
  }
  header {
    display: flex;
    align-items: center;
    gap: 6px;
    flex: none;
    flex-wrap: wrap;
    position: relative;
    min-height: 32px;
    padding: 0 12px 0 4px;
    background: var(--md-sys-color-surface-container-low);
    border-bottom: 1px solid var(--md-sys-color-outline-variant);
  }
  header .back {
    display: inline-grid;
    place-items: center;
    width: 28px;
    height: 28px;
    border: 0;
    border-radius: 50%;
    background: none;
    color: var(--md-sys-color-on-surface-variant);
    cursor: pointer;
  }
  header .back:hover,
  header .back:focus-visible {
    background: color-mix(in srgb, var(--md-sys-color-on-surface) 10%, transparent);
  }
  header h1 {
    margin: 0;
    font-size: 0.8rem;
    font-weight: 400;
    color: var(--md-sys-color-on-surface-variant);
  }
  header .actions {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    justify-content: flex-end;
    min-width: 0;
    gap: 0 4px;
    margin-left: auto;
  }
  .body {
    flex: 1;
    min-height: 0;
    position: relative;
  }
`;

/** Cabeçalho discreto: um botão de voltar pequeno, o nome do app e, à direita, as ações do ambiente (se houver). */
export function pageHeader(
  appName: string,
  onBack: () => void,
  actions: TemplateResult[] = [],
): TemplateResult {
  return html`<header>
    <button class="back" aria-label=${t('editor.back')} title=${t('editor.back')} @click=${onBack}>
      ${icon('back', 16)}
    </button>
    ${appName ? html`<h1>${appName}</h1>` : ''}
    ${actions.length ? html`<div class="actions">${actions}</div>` : ''}
  </header>`;
}

/** Nome do app, para o cabeçalho; vazio se não for possível descobrir. */
export async function fetchAppName(id: string): Promise<string> {
  try {
    const list = await get<MyApp[]>('/api/v1/my/apps');
    return list.find((a) => a.id === id)?.name ?? '';
  } catch {
    return '';
  }
}

/** Volta para a página anterior; sem histórico, vai para o início. */
export function goBack(fallback: () => void): void {
  if (history.length > 1) history.back();
  else fallback();
}
