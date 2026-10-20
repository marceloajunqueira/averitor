import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import { pageStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { centralApi } from './api';

/** Provedor de login (OIDC) da central; o segredo nunca volta da API. */
@customElement('central-login-page')
export class CentralLoginConfigPage extends LitElement {
  static override styles = pageStyles;

  @state() private issuer = '';
  @state() private clientId = '';
  @state() private secret = '';
  @state() private hasSecret = false;
  @state() private enabled = false;
  @state() private error = '';
  @state() private notice = '';
  @state() private busy = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const c = await centralApi.loginConfig();
      this.issuer = c.issuer ?? '';
      this.clientId = c.clientId ?? '';
      this.hasSecret = c.hasSecret;
      this.enabled = c.enabled;
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async save(): Promise<void> {
    this.busy = true;
    this.notice = '';
    try {
      const c = await centralApi.saveLoginConfig({
        issuer: this.issuer,
        clientId: this.clientId,
        clientSecret: this.secret || undefined,
        enabled: this.enabled,
      });
      this.hasSecret = c.hasSecret;
      this.secret = '';
      this.error = '';
      this.notice = t('central.login.saved');
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private async test(): Promise<void> {
    this.notice = '';
    try {
      await centralApi.testLogin();
      this.error = '';
      this.notice = t('central.login.test_ok');
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  override render() {
    return html`
      <h1>${t('central.login.title')}</h1>
      <p class="hint">${t('central.login.hint', { url: `${location.origin}/central/auth/callback` })}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.notice ? html`<p role="status">${this.notice}</p>` : nothing}
      <div class="card">
        ${textField(t('central.login.issuer'), this.issuer, (v) => (this.issuer = v), { required: true })}
        ${textField(t('central.login.client_id'), this.clientId, (v) => (this.clientId = v), { required: true })}
        ${textField(t('central.login.secret'), this.secret, (v) => (this.secret = v), {
          type: 'password',
          supporting: this.hasSecret ? t('central.login.secret_kept') : '',
        })}
        <label>
          <input type="checkbox" .checked=${this.enabled} @change=${(e: Event) => (this.enabled = (e.target as HTMLInputElement).checked)} />
          ${t('central.login.enabled')}
        </label>
        <div class="toolbar">
          <md-filled-button ?disabled=${this.busy} @click=${() => void this.save()}>${t('central.save')}</md-filled-button>
          <md-outlined-button ?disabled=${!this.hasSecret} @click=${() => void this.test()}>${t('central.login.test')}</md-outlined-button>
        </div>
      </div>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-login-page': CentralLoginConfigPage;
  }
}
