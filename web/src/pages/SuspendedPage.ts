import { LitElement, css, html } from 'lit';
import { customElement } from 'lit/decorators.js';
import '@material/web/button/text-button.js';
import { t } from '../i18n';

/** O que o tenant suspenso (ou em remoção) mostra a quem tem conta: só o aviso e a saída. */
@customElement('suspended-page')
export class SuspendedPage extends LitElement {
  static override styles = css`
    :host {
      display: grid;
      place-items: center;
      min-height: 100vh;
      padding: 24px;
    }
    main {
      max-width: 420px;
      display: grid;
      gap: 16px;
      background: var(--md-sys-color-surface-container-high);
      border-radius: var(--averitor-radius);
      padding: 32px;
    }
    h1 {
      margin: 0;
      font-weight: 400;
      font-size: 1.75rem;
    }
    p {
      margin: 0;
      color: var(--md-sys-color-on-surface-variant);
    }
  `;

  override render() {
    return html`<main role="alert">
      <h1>${t('suspended.title')}</h1>
      <p>${t('suspended.body')}</p>
      <md-text-button @click=${() => this.dispatchEvent(new CustomEvent('logout', { bubbles: true, composed: true }))}
        >${t('suspended.logout')}</md-text-button
      >
    </main>`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'suspended-page': SuspendedPage;
  }
}
