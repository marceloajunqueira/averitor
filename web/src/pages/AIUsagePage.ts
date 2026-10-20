import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import { withBase } from '../base';
import { icon } from '../components/icons';
import { filterSelect, pageStyles, statCard, tableStyles } from '../components/ui';
import { currentLocale, t } from '../i18n';
import { registerRoute } from '../router';

interface Row {
  key: string;
  label: string;
  calls: number;
  errors: number;
  tokensIn: number;
  tokensOut: number;
  tokensCached: number;
  costMicros: number;
  estimatedCalls: number;
  avgLatencyMs: number;
  peakConcurrent: number;
}

interface Failure {
  at: string;
  app: string;
  user?: string;
  model: string;
  path: string;
  status: number;
  latencyMs: number;
  error: string;
  requestBytes: number;
  maxTokens: number;
  messages: number;
  tools: number;
  concurrent: number;
  limits?: string;
}

interface Usage {
  enabled: boolean;
  report: { groupBy: string; rows: Row[]; total: Row; failures: Failure[] };
}

const GROUPS = ['app', 'user', 'key', 'model', 'day', 'minute', 'keyminute'] as const;

const isoDay = (d: Date): string => d.toISOString().slice(0, 10);

/** Consumo de IA: quanto cada app, pessoa, chave e modelo gastou, e as últimas chamadas que falharam (e por quê). */
@customElement('ai-usage-page')
export class AIUsagePage extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    css`
      .stats {
        display: grid;
        grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
        gap: 12px;
        margin: 16px 0;
      }
      .num {
        text-align: right;
        font-variant-numeric: tabular-nums;
        white-space: nowrap;
      }
      td.err {
        color: var(--md-sys-color-on-surface-variant);
        max-width: 420px;
        overflow-wrap: anywhere;
      }
      .banner {
        display: flex;
        gap: 12px;
        align-items: flex-start;
        padding: 14px 16px;
        border-radius: 12px;
        background: var(--md-sys-color-secondary-container);
        color: var(--md-sys-color-on-secondary-container);
        margin: 12px 0;
      }
      input[type='date'] {
        min-height: 36px;
      }
      h2 {
        margin: 24px 0 8px;
      }
      .limits {
        margin-top: 4px;
        font-size: 0.8rem;
        font-family: ui-monospace, monospace;
        overflow-wrap: anywhere;
      }
    `,
  ];

  @state() private data: Usage | null = null;
  @state() private group: (typeof GROUPS)[number] = 'app';
  @state() private from = isoDay(new Date(Date.now() - 29 * 86400000));
  @state() private to = isoDay(new Date());
  @state() private error = '';
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private query(): string {
    return `?groupBy=${this.group}&from=${this.from}&to=${this.to}`;
  }

  private async load(): Promise<void> {
    this.loading = true;
    try {
      this.data = await get<Usage>(`/api/v1/ai/usage${this.query()}`);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private money(micros: number): string {
    return new Intl.NumberFormat(currentLocale(), {
      style: 'currency',
      currency: 'USD',
      minimumFractionDigits: 2,
      maximumFractionDigits: 4,
    }).format(micros / 1e6);
  }

  private n(v: number): string {
    return new Intl.NumberFormat(currentLocale()).format(v);
  }

  /** O que o pedido pedia: tamanho, mensagens, ferramentas e o teto de tokens de saída. */
  private requestText(f: Failure): string {
    if (f.requestBytes === 0) return '';
    const parts = [t('aiusage.req_size', { kb: this.n(Math.round(f.requestBytes / 1024)) })];
    if (f.messages > 0) parts.push(t('aiusage.req_messages', { n: this.n(f.messages) }));
    if (f.tools > 0) parts.push(t('aiusage.req_tools', { n: this.n(f.tools) }));
    if (f.maxTokens > 0) parts.push(t('aiusage.req_max', { n: this.n(f.maxTokens) }));
    return parts.join(' · ');
  }

  private renderRows(rows: Row[]) {
    if (rows.length === 0) return html`<p class="muted">${t('aiusage.empty')}</p>`;
    return html`<div class="wrap">
      <table>
        <thead>
          <tr>
            <th>${t(`aiusage.group.${this.group}`)}</th>
            <th class="num">${t('aiusage.calls')}</th>
            <th class="num">${t('aiusage.errors')}</th>
            <th class="num">${t('aiusage.tokens_in')}</th>
            <th class="num">${t('aiusage.tokens_out')}</th>
            <th class="num">${t('aiusage.tokens_cached')}</th>
            <th class="num">${t('aiusage.cost')}</th>
            <th class="num">${t('aiusage.estimated')}</th>
            <th class="num">${t('aiusage.latency')}</th>
            <th class="num">${t('aiusage.peak')}</th>
          </tr>
        </thead>
        <tbody>
          ${rows.map(
            (r) => html`<tr>
              <td>${r.label}</td>
              <td class="num">${this.n(r.calls)}</td>
              <td class="num">${r.errors > 0 ? html`<span class="chip warn">${this.n(r.errors)}</span>` : '0'}</td>
              <td class="num">${this.n(r.tokensIn)}</td>
              <td class="num">${this.n(r.tokensOut)}</td>
              <td class="num">${this.n(r.tokensCached)}</td>
              <td class="num">${this.money(r.costMicros)}</td>
              <td class="num">${this.n(r.estimatedCalls)}</td>
              <td class="num">${this.n(r.avgLatencyMs)} ms</td>
              <td class="num">${this.n(r.peakConcurrent)}</td>
            </tr>`,
          )}
        </tbody>
      </table>
    </div>`;
  }

  private renderFailures(list: Failure[]) {
    if (list.length === 0) return html`<p class="muted">${t('aiusage.no_failures')}</p>`;
    return html`<div class="wrap">
      <table>
        <thead>
          <tr>
            <th>${t('aiusage.when')}</th>
            <th>${t('aiusage.group.app')}</th>
            <th>${t('aiusage.group.user')}</th>
            <th>${t('aiusage.group.model')}</th>
            <th class="num">${t('aiusage.status')}</th>
            <th>${t('aiusage.request')}</th>
            <th class="num">${t('aiusage.concurrent')}</th>
            <th>${t('aiusage.reason')}</th>
          </tr>
        </thead>
        <tbody>
          ${list.map(
            (f) => html`<tr>
              <td class="num">${new Date(f.at).toLocaleString(currentLocale())}</td>
              <td>${f.app}</td>
              <td>${f.user ?? ''}</td>
              <td>${f.model}</td>
              <td class="num"><span class="chip warn">${f.status === 0 ? t('aiusage.no_response') : f.status}</span></td>
              <td class="err">${this.requestText(f)}</td>
              <td class="num">${f.concurrent > 0 ? this.n(f.concurrent) : ''}</td>
              <td class="err">
                ${f.error}
                ${f.limits ? html`<div class="limits"><strong>${t('aiusage.limits')}:</strong> ${f.limits}</div>` : nothing}
              </td>
            </tr>`,
          )}
        </tbody>
      </table>
    </div>`;
  }

  override render() {
    const d = this.data;
    return html`
      <h1>${t('aiusage.title')}</h1>
      <p class="hint">${t('aiusage.hint')}</p>
      ${this.group === 'minute' || this.group === 'keyminute' ? html`<p class="hint">${t('aiusage.minute_hint')}</p>` : nothing}
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${d && !d.enabled
        ? html`<div class="banner" role="status">${icon('error', 22)}<span>${t('aiusage.disabled')}</span></div>`
        : nothing}
      <div class="toolbar">
        <label>
          ${t('aiusage.from')}
          <input
            type="date"
            class="filter"
            .value=${this.from}
            max=${this.to}
            @change=${(e: Event) => {
              this.from = (e.target as HTMLInputElement).value;
              void this.load();
            }}
          />
        </label>
        <label>
          ${t('aiusage.to')}
          <input
            type="date"
            class="filter"
            .value=${this.to}
            min=${this.from}
            @change=${(e: Event) => {
              this.to = (e.target as HTMLInputElement).value;
              void this.load();
            }}
          />
        </label>
        ${filterSelect(
          t('aiusage.group_by'),
          this.group,
          GROUPS.map((g): [string, string] => [g, t(`aiusage.group.${g}`)]),
          (v) => {
            this.group = v as (typeof GROUPS)[number];
            void this.load();
          },
        )}
        <span class="grow"></span>
        <md-outlined-button href=${withBase(`/api/v1/ai/usage/export${this.query()}`)}
          >${t('aiusage.export')}</md-outlined-button
        >
      </div>
      ${this.loading && !d
        ? html`<p class="muted" role="status">${t('app.loading')}</p>`
        : d
          ? html`
              <div class="stats">
                ${statCard('speed', t('aiusage.calls'), this.n(d.report.total.calls), t('aiusage.errors_sub', { n: d.report.total.errors }))}
                ${statCard('memory', t('aiusage.tokens'), this.n(d.report.total.tokensIn + d.report.total.tokensOut), t('aiusage.tokens_sub', { in: this.n(d.report.total.tokensIn), out: this.n(d.report.total.tokensOut) }))}
                ${statCard('clock', t('aiusage.latency'), `${this.n(d.report.total.avgLatencyMs)} ms`)}
                ${statCard('key', t('aiusage.cost'), this.money(d.report.total.costMicros), d.report.total.estimatedCalls > 0 ? t('aiusage.estimated_sub', { n: d.report.total.estimatedCalls }) : '')}
              </div>
              ${this.renderRows(d.report.rows)}
              <h2>${t('aiusage.failures')}</h2>
              <p class="hint">${t('aiusage.failures_hint')}</p>
              ${this.renderFailures(d.report.failures)}
            `
          : nothing}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'ai-usage-page': AIUsagePage;
  }
}

registerRoute({ pattern: '/admin/ai-usage', tag: 'ai-usage-page', adminOnly: true });
