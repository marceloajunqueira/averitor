import { LitElement, css, html, nothing, svg, type TemplateResult } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import { cores, ofLimit, size } from '../components/format';
import { meter, meterStyles } from '../components/meter';
import { dialog, filterSelect, pageStyles, tableStyles, textField } from '../components/ui';
import { t } from '../i18n';
import {
  centralApi,
  type HostSample,
  type OpsServer,
  type OpsSort,
  type OpsTenant,
  type OpsUsage,
  type PlatformEnv,
  type QuotaItem,
} from './api';

const DEFAULT_REFRESH_S = 30;

/**
 * Operação da central (spec 006): um card por servidor (memória, CPU e disco, com o histórico de 24 h), o consumo de cada tenant e,
 * abrindo um tenant, os ambientes ligados dele, que podem ser desligados com motivo. Atualiza sozinha e para ao sair da tela.
 */
@customElement('central-operations-page')
export class CentralOperationsPage extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    meterStyles,
    css`
      .servers {
        display: grid;
        gap: 16px;
        grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
        margin-bottom: 24px;
      }
      .servers .card {
        margin: 0;
        display: grid;
        gap: 10px;
        align-content: start;
      }
      .chart {
        width: 100%;
        height: 80px;
      }
      .chart path {
        fill: none;
        stroke-width: 1.5;
      }
      .l-mem {
        stroke: var(--md-sys-color-primary);
      }
      .l-cpu {
        stroke: var(--md-sys-color-tertiary, #7d5260);
      }
      .l-disk {
        stroke: var(--md-sys-color-secondary);
      }
      .legend {
        display: flex;
        gap: 12px;
        font-size: 0.75rem;
        color: var(--md-sys-color-on-surface-variant);
      }
      td .meter {
        min-width: 130px;
      }
      tr.sub td {
        background: var(--md-sys-color-surface-container-low);
      }
      details summary {
        cursor: pointer;
        font-size: 0.8rem;
      }
    `,
  ];

  @state() private servers: OpsServer[] = [];
  @state() private tenants: OpsTenant[] = [];
  @state() private history: Record<string, HostSample[]> = {};
  @state() private loading = true;
  @state() private error = '';
  @state() private q = '';
  @state() private host = '';
  @state() private sort: OpsSort = 'tenant';
  @state() private open = new Set<string>();
  @state() private envs: Record<string, PlatformEnv[] | 'error'> = {};
  @state() private stopping: PlatformEnv | null = null;
  @state() private reason = '';
  @state() private busy = false;
  @state() private notice = '';
  private timer?: ReturnType<typeof setInterval>;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  override disconnectedCallback(): void {
    super.disconnectedCallback();
    if (this.timer) clearInterval(this.timer);
    this.timer = undefined;
  }

  private schedule(seconds: number): void {
    if (this.timer) return;
    this.timer = setInterval(() => void this.load(true), (seconds || DEFAULT_REFRESH_S) * 1000);
  }

  private async load(quiet = false): Promise<void> {
    try {
      const sort = this.sort;
      const r = await centralApi.operations({ tenant: this.q, host: this.host, sort, order: sort === 'tenant' ? 'asc' : 'desc' });
      this.servers = r.servers;
      this.tenants = r.tenants;
      this.error = '';
      this.schedule(r.refreshSeconds);
      void this.loadHistory(r.servers);
      await Promise.all([...this.open].map((id) => this.loadEnvs(id)));
    } catch (e) {
      // numa atualização automática o erro não apaga o que já está na tela
      if (!quiet || this.servers.length === 0) this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private async loadHistory(servers: OpsServer[]): Promise<void> {
    const out: Record<string, HostSample[]> = {};
    await Promise.all(
      servers.map(async (s) => {
        try {
          out[s.id] = (await centralApi.serverHistory(s.id, 24)).samples;
        } catch {
          out[s.id] = [];
        }
      }),
    );
    this.history = out;
  }

  private async loadEnvs(tenantId: string): Promise<void> {
    const tn = this.tenants.find((x) => x.id === tenantId);
    if (!tn) return;
    try {
      this.envs = { ...this.envs, [tenantId]: (await centralApi.environments(tn.slug)).items };
    } catch {
      this.envs = { ...this.envs, [tenantId]: 'error' };
    }
  }

  private toggle(id: string): void {
    const next = new Set(this.open);
    if (next.has(id)) next.delete(id);
    else {
      next.add(id);
      void this.loadEnvs(id);
    }
    this.open = next;
  }

  private async stop(): Promise<void> {
    const env = this.stopping;
    if (!env || !this.reason.trim()) return;
    this.busy = true;
    try {
      await centralApi.stopEnvironment(env.appId, this.reason.trim());
      this.notice = t('central.ops.stopped', { app: env.appName });
      this.stopping = null;
      this.reason = '';
      await this.loadEnvs(env.tenantId);
    } catch (e) {
      this.error = errorMessage(e);
      this.stopping = null;
    } finally {
      this.busy = false;
    }
  }

  private usage(label: string, u: OpsUsage): TemplateResult {
    if (!u.total) return html`<span class="muted">${label}: ${t('hosts.unknown')}</span>`;
    return meter({
      label,
      text: `${label}: ${t('central.ops.of_total', { used: size(u.used), total: size(u.total) })} · ${t('hosts.reserved', { n: size(u.reserved) })}`,
      fraction: u.used / u.total,
      showState: true,
    });
  }

  private cpu(s: OpsServer): TemplateResult {
    // cores 0 = agente antigo, sem leitura de CPU
    if (!s.cpu.cores) return html`<span class="muted">${t('central.ops.cpu')}: —</span>`;
    return meter({
      label: t('central.ops.cpu'),
      text: `${t('central.ops.cpu')}: ${Math.round(s.cpu.percent)}% · ${s.cpu.cores} ${t('quota.cores')}`,
      fraction: s.cpu.percent / 100,
      showState: true,
    });
  }

  private chart(h: HostSample[]): TemplateResult {
    if (h.length < 2) return html`<p class="muted">${t('central.ops.no_history')}</p>`;
    const w = 300;
    const hgt = 70;
    const t0 = Date.parse(h[0]!.ts);
    const span = Math.max(1, Date.parse(h[h.length - 1]!.ts) - t0);
    const line = (cls: string, pick: (x: HostSample) => number) =>
      svg`<path class=${cls} d=${h
        .map((x, i) => `${i ? 'L' : 'M'}${(((Date.parse(x.ts) - t0) / span) * w).toFixed(1)},${(hgt - Math.min(100, Math.max(0, pick(x))) * (hgt / 100)).toFixed(1)}`)
        .join(' ')} />`;
    const pct = (a: number, b: number) => (b > 0 ? (a * 100) / b : 0);
    const last = h[h.length - 1]!;
    const summary = t('central.ops.chart_summary', {
      mem: Math.round(pct(last.memUsed, last.memTotal)),
      cpu: Math.round(last.cpuPercent),
      disk: Math.round(pct(last.diskUsed, last.diskTotal)),
    });
    const step = Math.max(1, Math.floor(h.length / 12));
    const rows = h.filter((_, i) => i % step === 0);
    return html`<svg class="chart" viewBox="0 0 ${w} ${hgt}" role="img" aria-label=${summary} preserveAspectRatio="none">
        ${line('l-mem', (x) => pct(x.memUsed, x.memTotal))}${line('l-cpu', (x) => x.cpuPercent)}${line('l-disk', (x) => pct(x.diskUsed, x.diskTotal))}
      </svg>
      <div class="legend"><span>${t('central.ops.mem')}</span><span>${t('central.ops.cpu')}</span><span>${t('central.ops.disk')}</span></div>
      <details>
        <summary>${t('central.ops.history_table')}</summary>
        <table>
          <thead>
            <tr><th>${t('central.ops.time')}</th><th>${t('central.ops.mem')} %</th><th>${t('central.ops.cpu')} %</th><th>${t('central.ops.disk')} %</th></tr>
          </thead>
          <tbody>
            ${rows.map(
              (x) => html`<tr>
                <td>${new Date(x.ts).toLocaleTimeString()}</td>
                <td>${Math.round(pct(x.memUsed, x.memTotal))}</td>
                <td>${Math.round(x.cpuPercent)}</td>
                <td>${Math.round(pct(x.diskUsed, x.diskTotal))}</td>
              </tr>`,
            )}
          </tbody>
        </table>
      </details>`;
  }

  private serverCard(s: OpsServer): TemplateResult {
    const name = s.kind === 'local' ? t('hosts.local') : s.name;
    return html`<section class="card" aria-label=${name}>
      <header>
        <h2 class="grow">${name}</h2>
        <span class="chip ${s.state === 'available' ? '' : 'warn'}">${t(`hosts.state.${s.state}`)}</span>
      </header>
      ${s.protecting ? html`<p class="warning" role="status">${t('central.ops.protecting')}</p>` : nothing}
      ${this.usage(t('central.ops.mem'), s.memory)}${this.cpu(s)}${this.usage(t('central.ops.disk'), s.disk)}
      <p class="hint">${t('central.ops.server_counts', { running: s.running, tenants: s.tenants })}</p>
      ${this.chart(this.history[s.id] ?? [])}
    </section>`;
  }

  private cell(label: string, it: QuotaItem, fmt: (n: number) => string): TemplateResult {
    const limit = it.limit == null ? null : fmt(it.limit);
    return meter({
      label,
      text: ofLimit(fmt(it.used), limit),
      fraction: it.limit == null || it.limit <= 0 ? undefined : it.used / it.limit,
      showState: true,
    });
  }

  private renderEnvs(tn: OpsTenant) {
    const list = this.envs[tn.id];
    const cols = 7;
    if (list === undefined) return html`<tr class="sub"><td colspan=${cols} class="muted">${t('app.loading')}</td></tr>`;
    if (list === 'error') return html`<tr class="sub"><td colspan=${cols} class="error">${t('central.ops.envs_error')}</td></tr>`;
    if (list.length === 0) return html`<tr class="sub"><td colspan=${cols} class="muted">${t('central.ops.no_envs')}</td></tr>`;
    return list.map(
      (e) => html`<tr class="sub">
        <td>${e.appName}</td>
        <td>${t(`workspace.state.${e.state}`)}</td>
        <td>${e.hostName ? (e.hostId === 'local' ? t('hosts.local') : e.hostName) : '—'}</td>
        <td>${size(e.memBytes)}</td>
        <td>${cores(e.cpuMillis)} ${t('quota.cores')}</td>
        <td>${size(e.diskBytes)}</td>
        <td class="actions">
          <md-text-button @click=${() => ((this.stopping = e), (this.reason = ''))}>${t('central.ops.stop')}</md-text-button>
        </td>
      </tr>`,
    );
  }

  private renderTenants() {
    if (this.tenants.length === 0) return html`<p class="muted">${t('central.ops.no_tenants')}</p>`;
    return html`<div class="wrap">
      <table>
        <caption class="sr">
          ${t('central.ops.tenants_title')}
        </caption>
        <thead>
          <tr>
            <th scope="col">${t('central.tenants.name')}</th>
            <th scope="col">${t('central.ops.server')}</th>
            <th scope="col">${t('central.ops.mem')}</th>
            <th scope="col">${t('central.ops.cpu')}</th>
            <th scope="col">${t('central.ops.disk')}</th>
            <th scope="col">${t('quota.limit.running')}</th>
            <th scope="col"><span class="sr">${t('central.ops.envs')}</span></th>
          </tr>
        </thead>
        <tbody>
          ${this.tenants.map((tn) => {
            const u = tn.usage;
            const open = this.open.has(tn.id);
            return html`<tr>
                <td><a href=${`#/tenants/${encodeURIComponent(tn.id)}`}>${tn.name}</a></td>
                <td>${tn.hostId === 'local' ? t('hosts.local') : tn.hostName}</td>
                <td>${this.cell(t('central.ops.mem'), u.memory, size)}</td>
                <td>${this.cell(t('central.ops.cpu'), u.cpu, cores)}</td>
                <td>${this.cell(t('central.ops.disk'), u.disk, size)}</td>
                <td>${this.cell(t('quota.limit.running'), u.running, String)}</td>
                <td class="actions">
                  <md-text-button aria-expanded=${open ? 'true' : 'false'} @click=${() => this.toggle(tn.id)}
                    >${t(open ? 'central.ops.hide_envs' : 'central.ops.show_envs')}</md-text-button
                  >
                </td>
              </tr>
              ${open ? this.renderEnvs(tn) : nothing}`;
          })}
        </tbody>
      </table>
    </div>`;
  }

  private renderStop() {
    const e = this.stopping!;
    const close = () => (this.stopping = null);
    return dialog(
      t('central.ops.stop_title', { app: e.appName }),
      html`<p class="hint">${t('central.ops.stop_hint')}</p>${textField(t('central.reason'), this.reason, (v) => (this.reason = v), { required: true })}`,
      html`<md-text-button @click=${close}>${t('central.cancel')}</md-text-button>
        <md-filled-button ?disabled=${this.busy || !this.reason.trim()} @click=${() => void this.stop()}>${t('central.ops.stop')}</md-filled-button>`,
      close,
    );
  }

  override render() {
    return html`
      <h1>${t('central.ops.title')}</h1>
      ${this.notice ? html`<p role="status">${this.notice}</p>` : nothing}
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.loading
        ? html`<p class="muted" role="status">${t('app.loading')}</p>`
        : html`<h2>${t('central.ops.servers_title')}</h2>
            ${this.servers.length === 0 ? html`<p class="muted">${t('central.ops.no_servers')}</p>` : html`<div class="servers">${this.servers.map((s) => this.serverCard(s))}</div>`}
            <h2>${t('central.ops.tenants_title')}</h2>
            <div class="toolbar">
              <input
                class="filter search"
                type="search"
                aria-label=${t('central.ops.filter_tenant')}
                placeholder=${t('central.ops.filter_tenant')}
                .value=${this.q}
                @input=${(e: Event) => {
                  this.q = (e.target as HTMLInputElement).value;
                  void this.load();
                }}
              />
              ${filterSelect(
                t('central.ops.filter_server'),
                this.host,
                [['', t('central.ops.all_servers')], ...this.servers.map((s): [string, string] => [s.id, s.kind === 'local' ? t('hosts.local') : s.name])],
                (v) => {
                  this.host = v;
                  void this.load();
                },
              )}
              ${filterSelect(
                t('central.ops.sort'),
                this.sort,
                (['tenant', 'mem', 'cpu', 'disk'] as OpsSort[]).map((k): [string, string] => [k, t(`central.ops.sort.${k}`)]),
                (v) => {
                  this.sort = v as OpsSort;
                  void this.load();
                },
              )}
            </div>
            ${this.renderTenants()}`}
      ${this.stopping ? this.renderStop() : nothing}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-operations-page': CentralOperationsPage;
  }
}
