import { LitElement, css, html } from 'lit';
import { customElement } from 'lit/decorators.js';
import { t } from '../i18n';

/** Tela vazia de quem entrou mas ainda não está em nenhuma área. */
@customElement('no-area-page')
export class NoAreaPage extends LitElement {
  static override styles = css`
    :host {
      display: block;
      text-align: center;
      padding: 64px 16px;
    }
    h1 {
      font-weight: 400;
      margin: 0 0 8px;
    }
    p {
      color: var(--md-sys-color-on-surface-variant);
      margin: 0;
    }
  `;

  override render() {
    return html`<h1>${t('no_area.title')}</h1>
      <p>${t('no_area.hint')}</p>`;
  }
}
