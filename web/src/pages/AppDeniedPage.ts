import { LitElement, css, html } from 'lit';
import { customElement } from 'lit/decorators.js';
import { t } from '../i18n';
import { registerRoute } from '../router';

const REASONS = ['unavailable', 'login_failed', 'email_unverified', 'domain'];

/** Tela simples de acesso negado a um app publicado. Abre sem sessão do Averitor (quem só usa apps não precisa de conta). */
@customElement('app-denied-page')
export class AppDeniedPage extends LitElement {
  static override styles = css`
    :host {
      display: grid;
      place-items: center;
      min-height: 100vh;
      padding: 24px;
    }
    main {
      max-width: 440px;
      padding: 32px;
      border-radius: var(--averitor-radius);
      background: var(--md-sys-color-surface-container-high);
      display: grid;
      gap: 12px;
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
    const q = new URLSearchParams(location.search);
    const app = q.get('app') ?? '';
    const reason = q.get('reason') ?? '';
    const message = REASONS.includes(reason)
      ? t(`denied.reason.${reason}`)
      : app
        ? t('denied.app', { app })
        : t('denied.body');
    return html`<main role="alert">
      <h1>${t('denied.title')}</h1>
      <p>${message}</p>
    </main>`;
  }
}

registerRoute({ pattern: '/apps-auth/denied', tag: 'app-denied-page' });
