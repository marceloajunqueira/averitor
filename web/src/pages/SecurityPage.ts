import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get, post } from '../api/client';
import { pageStyles } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

interface Finding {
  ruleId: string;
  description: string;
  file: string;
  line: number;
}

interface Summary {
  appId: string;
  appName: string;
  areaName: string;
  status: 'clean' | 'findings' | 'never';
  scannedAt?: string;
  count: number;
  findings: Finding[];
}

/** Resumo da varredura de segredos por app: "Sem alertas" ou os achados (sem o valor do segredo), com a data. */
@customElement('security-page')
export class SecurityPage extends LitElement {
  static override styles = pageStyles;

  @state() private rows: Summary[] = [];
  @state() private error = '';
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.rows = await get<Summary[]>('/api/v1/security');
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private async rescan(row: Summary): Promise<void> {
    try {
      await post(`/api/v1/security/${row.appId}/scan`);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    return html`
      <h1>${t('security.title')}</h1>
      <p class="hint">${t('security.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.rows.length === 0 ? html`<p class="muted">${t('apps.empty')}</p>` : nothing}
      ${this.rows.map(
        (r) => html`
          <div class="card">
            <header>
              <h2 class="grow">${r.appName}</h2>
              <span class="chip">${r.areaName}</span>
              <span class="chip ${r.status === 'findings' ? 'warn' : ''}"
                >${r.status === 'findings' ? t('security.findings', { n: r.count }) : r.status === 'clean' ? t('security.clean') : t('security.never')}</span
              >
            </header>
            ${r.scannedAt ? html`<span class="muted">${t('security.last_scan', { when: new Date(r.scannedAt).toLocaleString() })}</span>` : nothing}
            ${
              r.findings.length > 0
                ? html`<ul>
                      ${r.findings.map((f) => html`<li>${t('security.finding', { file: f.file, line: f.line })} <span class="muted">(${f.ruleId})</span></li>`)}
                    </ul>
                    <p class="muted">${t('security.next_step')}</p>`
                : nothing
            }
            <div class="toolbar">
              <md-outlined-button @click=${() => void this.rescan(r)}
                >${t('security.rescan')}</md-outlined-button
              >
            </div>
          </div>
        `,
      )}
    `;
  }
}

registerRoute({ pattern: '/admin/security', tag: 'security-page', adminOnly: true });
