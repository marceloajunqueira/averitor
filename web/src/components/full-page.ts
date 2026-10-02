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
    gap: 12px;
    flex: none;
    min-height: 48px;
    padding: 0 16px 0 8px;
    background: var(--md-sys-color-surface-container);
    border-bottom: 1px solid var(--md-sys-color-outline-variant);
  }
  header h1 {
    margin: 0;
    font-size: 1rem;
    font-weight: 500;
  }
  header .kind {
    color: var(--md-sys-color-on-surface-variant);
    font-size: 0.85rem;
  }
  header md-text-button svg {
    margin-right: 4px;
  }
  .body {
    flex: 1;
    min-height: 0;
    position: relative;
  }
`;

/** Cabeçalho com o botão de voltar, o nome do app e o tipo da página ("Editor", "Terminal"). */
export function pageHeader(appName: string, kind: string, onBack: () => void): TemplateResult {
  return html`<header>
    <md-text-button @click=${onBack}>${icon('back', 18)}${t('editor.back')}</md-text-button>
    ${appName ? html`<h1>${appName}</h1>` : ''}
    <span class="kind">${kind}</span>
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
