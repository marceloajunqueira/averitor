import { LitElement, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import { pageStyles, tableStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { centralApi, type SuperAdmin } from './api';

/** Super admins da central: os fixos (variável de ambiente) e os cadastrados por outros super admins. */
@customElement('central-super-admins-page')
export class CentralSuperAdminsPage extends LitElement {
  static override styles = [pageStyles, tableStyles];

  @property() self = '';
  @state() private items: SuperAdmin[] = [];
  @state() private email = '';
  @state() private name = '';
  @state() private error = '';
  @state() private busy = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.items = await centralApi.superAdmins();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async add(): Promise<void> {
    this.busy = true;
    try {
      await centralApi.addSuperAdmin(this.email, this.name);
      this.email = this.name = '';
      this.error = '';
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private async removeAdmin(email: string): Promise<void> {
    try {
      await centralApi.removeSuperAdmin(email);
      this.error = '';
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  override render() {
    return html`
      <h1>${t('central.admins.title')}</h1>
      <p class="hint">${t('central.admins.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="card">
        ${textField(t('central.admins.email'), this.email, (v) => (this.email = v), { type: 'email' })}
        ${textField(t('central.admins.name'), this.name, (v) => (this.name = v))}
        <div class="toolbar">
          <md-filled-button ?disabled=${this.busy || !this.email.trim()} @click=${() => void this.add()}
            >${t('central.admins.add')}</md-filled-button
          >
        </div>
      </div>
      <div class="wrap">
        <table>
          <thead>
            <tr>
              <th>${t('central.admins.email')}</th>
              <th>${t('central.admins.name')}</th>
              <th>${t('central.admins.source')}</th>
              <th class="actions"></th>
            </tr>
          </thead>
          <tbody>
            ${this.items.map(
              (a) => html`<tr>
                <td>${a.email}</td>
                <td>${a.displayName}</td>
                <td>${t(`central.admins.source_${a.source}`)}</td>
                <td class="actions">
                  ${a.source === 'registered'
                    ? html`<md-text-button @click=${() => void this.removeAdmin(a.email)}>${t('central.admins.remove')}</md-text-button>`
                    : nothing}
                </td>
              </tr>`,
            )}
          </tbody>
        </table>
      </div>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-super-admins-page': CentralSuperAdminsPage;
  }
}
