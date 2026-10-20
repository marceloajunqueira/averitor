import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import { pageStyles, tableStyles } from '../components/ui';
import { t } from '../i18n';
import { centralApi, type CentralAuditRow } from './api';

/** Auditoria da central: toda ação de super admin, com quem, quando, o quê e o motivo. */
@customElement('central-audit-page')
export class CentralAuditPage extends LitElement {
  static override styles = [pageStyles, tableStyles];

  @state() private items: CentralAuditRow[] = [];
  @state() private action = '';
  @state() private error = '';
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.items = (await centralApi.audit('', this.action)).items ?? [];
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private label(action: string): string {
    const key = `central.audit.${action}`;
    const text = t(key);
    return text === key ? action : text;
  }

  override render() {
    return html`
      <h1>${t('central.audit.title')}</h1>
      <div class="toolbar">
        <input
          class="filter search"
          type="search"
          aria-label=${t('central.audit.filter')}
          placeholder=${t('central.audit.filter')}
          .value=${this.action}
          @change=${(e: Event) => {
            this.action = (e.target as HTMLInputElement).value;
            void this.load();
          }}
        />
      </div>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.loading
        ? html`<p class="muted">${t('app.loading')}</p>`
        : this.items.length === 0
          ? html`<p class="muted">${t('central.audit.empty')}</p>`
          : html`<div class="wrap"><table>
              <thead>
                <tr>
                  <th>${t('central.audit.when')}</th>
                  <th>${t('central.audit.who')}</th>
                  <th>${t('central.audit.what')}</th>
                  <th>${t('central.reason')}</th>
                </tr>
              </thead>
              <tbody>
                ${this.items.map(
                  (r) => html`<tr>
                    <td>${new Date(r.at).toLocaleString()}</td>
                    <td>${r.actor}</td>
                    <td>${this.label(r.action)}</td>
                    <td>${r.reason ?? ''}</td>
                  </tr>`,
                )}
              </tbody>
            </table></div>`}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-audit-page': CentralAuditPage;
  }
}
