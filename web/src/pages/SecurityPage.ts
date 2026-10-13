import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get, post } from '../api/client';
import { icon } from '../components/icons';
import { activityBar, filterSelect, iconButton, pageStyles, statCard } from '../components/ui';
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
  scanning: boolean;
}

/** Resumo da varredura de segredos: cartões de estatística e uma linha fina por app, com os achados (sem o valor). */
@customElement('security-page')
export class SecurityPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
      .app {
        margin-bottom: 6px;
        padding: 6px 10px;
        border-radius: 12px;
        background: var(--md-sys-color-surface-container-high);
      }
      .line {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 6px 10px;
        min-height: 40px;
      }
      .appico {
        display: grid;
        place-items: center;
        flex: none;
        width: 32px;
        height: 32px;
        border-radius: 10px;
        background: var(--md-sys-color-secondary-container);
        color: var(--md-sys-color-on-secondary-container);
      }
      .main {
        flex: 1;
        min-width: 180px;
      }
      .title {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 4px 8px;
      }
      .title strong {
        font-weight: 500;
      }
      .sub {
        font-size: 0.78rem;
        color: var(--md-sys-color-on-surface-variant);
      }
      .actions {
        display: flex;
        align-items: center;
        flex: none;
      }
      .findings {
        margin: 4px 0 6px 42px;
        padding: 0;
        list-style: none;
        display: grid;
        gap: 2px;
        font-size: 0.85rem;
      }
      .next {
        margin: 0 0 6px 42px;
        font-size: 0.8rem;
      }
      .app md-linear-progress {
        margin: 2px 0 4px;
      }
    `,
  ];

  @state() private rows: Summary[] = [];
  @state() private filter = '';
  @state() private open: string[] = [];
  @state() private error = '';
  @state() private notice = '';
  @state() private loading = true;
  @state() private busy = false;
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => {
      if (this.rows.some((r) => r.scanning)) void this.load();
    }, 3000);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      this.rows = await get<Summary[]>('/api/v1/security');
      this.error = '';
      const open = this.rows.filter((r) => r.status === 'findings').reduce((n, r) => n + r.count, 0);
      window.dispatchEvent(new CustomEvent('craftero:security', { detail: open }));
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
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async rescanAll(): Promise<void> {
    this.busy = true;
    try {
      const res = await post<{ queued: number }>('/api/v1/security/scan');
      this.notice = t('security.queued', { n: res.queued });
      this.error = '';
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private toggle(id: string): void {
    this.open = this.open.includes(id) ? this.open.filter((x) => x !== id) : [...this.open, id];
  }

  private passes(r: Summary): boolean {
    return this.filter === '' || r.status === this.filter;
  }

  private tone(r: Summary): string {
    if (r.scanning) return 'busy';
    return r.status === 'findings' ? 'bad' : r.status === 'clean' ? 'ok' : 'idle';
  }

  private label(r: Summary): string {
    if (r.scanning) return t('security.scanning');
    if (r.status === 'findings') return t('security.findings', { n: r.count });
    return r.status === 'clean' ? t('security.clean') : t('security.never');
  }

  private renderStats() {
    const withFindings = this.rows.filter((r) => r.status === 'findings');
    const total = withFindings.reduce((n, r) => n + r.count, 0);
    const scanning = this.rows.filter((r) => r.scanning).length;
    const last = this.rows
      .map((r) => r.scannedAt ?? '')
      .filter(Boolean)
      .sort()
      .pop();
    const rules = new Map<string, number>();
    for (const r of withFindings)
      for (const f of r.findings) rules.set(f.ruleId, (rules.get(f.ruleId) ?? 0) + 1);
    const top = [...rules.entries()].sort((a, b) => b[1] - a[1])[0];
    return html`<div class="stats">
      ${statCard('error', t('security.stat.findings'), String(total), t('security.stat.findings_sub', { n: withFindings.length }))}
      ${statCard('shield', t('security.stat.clean'), String(this.rows.filter((r) => r.status === 'clean').length), t('security.stat.of_total', { total: this.rows.length }))}
      ${statCard('search', t('security.stat.never'), String(this.rows.filter((r) => r.status === 'never').length))}
      ${statCard('clock', t('security.stat.last'), last ? new Date(last).toLocaleString('pt-BR', { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }) : '—', scanning > 0 ? t('security.stat.scanning', { n: scanning }) : '')}
      ${top ? statCard('bug', t('security.stat.top_rule'), top[0], t('security.stat.top_rule_sub', { n: top[1] })) : nothing}
    </div>`;
  }

  private renderRow(r: Summary) {
    const expanded = this.open.includes(r.appId);
    return html`<div class="app">
      <div class="line">
        <span class="appico">${icon('shield', 18)}</span>
        <div class="main">
          <div class="title">
            <strong>${r.appName}</strong>
            <span class="chip">${r.areaName}</span>
            <span class="chip ${this.tone(r)}">${this.label(r)}</span>
          </div>
          ${r.scannedAt ? html`<div class="sub">${t('security.last_scan', { when: new Date(r.scannedAt).toLocaleString() })}</div>` : nothing}
        </div>
        <div class="actions">
          ${r.findings.length > 0 ? iconButton(expanded ? 'up' : 'down', expanded ? t('security.hide') : t('security.show'), () => this.toggle(r.appId), { caption: expanded ? t('security.hide') : t('security.show') }) : nothing}
          ${iconButton('sync', t('security.rescan'), () => void this.rescan(r), { caption: t('security.rescan_short'), disabled: r.scanning })}
        </div>
      </div>
      ${r.scanning ? activityBar(t('security.scanning')) : nothing}
      ${
        expanded && r.findings.length > 0
          ? html`<ul class="findings">
                ${r.findings.map((f) => html`<li>${t('security.finding', { file: f.file, line: f.line })} <span class="muted">(${f.ruleId})</span></li>`)}
              </ul>
              <p class="next muted">${t('security.next_step')}</p>`
          : nothing
      }
    </div>`;
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    const shown = this.rows.filter((r) => this.passes(r));
    return html`
      <div class="page-head">
        <h1>${t('security.title')}</h1>
        <md-filled-button
          ?disabled=${this.busy || this.rows.length === 0}
          @click=${() => void this.rescanAll()}
          ><span slot="icon">${icon('sync', 18)}</span>${t('security.scan_all')}</md-filled-button
        >
      </div>
      <p class="hint">${t('security.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.notice ? html`<p class="ok" role="status">${this.notice}</p>` : nothing}
      ${this.rows.length === 0 ? html`<p class="muted">${t('apps.empty')}</p>` : this.renderStats()}
      ${
        this.rows.length > 0
          ? html`<div class="filters">
              ${filterSelect(
                t('security.filter'),
                this.filter,
                [
                  ['', t('security.filter.all')],
                  ['findings', t('security.filter.findings')],
                  ['clean', t('security.filter.clean')],
                  ['never', t('security.filter.never')],
                ],
                (v) => (this.filter = v),
              )}
              <span class="count muted" role="status">${t('apps.count', { n: shown.length })}</span>
            </div>`
          : nothing
      }
      ${shown.map((r) => this.renderRow(r))}
    `;
  }
}

registerRoute({ pattern: '/admin/security', tag: 'security-page', adminOnly: true });
