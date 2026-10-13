import { LitElement, css, html, nothing, svg } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import type { Operations, QueueStats, Sample, WorkspaceOps } from '../api/types';
import { icon, type IconName } from '../components/icons';
import { filterSelect, iconButton, pageStyles } from '../components/ui';
import { workspaceStateLabel, workspaceStateTone } from '../components/workspace-state';
import { t } from '../i18n';
import { registerRoute } from '../router';

const mb = (b: number) => `${Math.round(b / (1024 * 1024))} MB`;
const pct = (v: number) => `${v.toLocaleString('pt-BR', { maximumFractionDigits: 1 })}%`;
const gb = (b: number) => (b / 1024 ** 3).toLocaleString('pt-BR', { maximumFractionDigits: 1 });
const size = (b: number) => (b >= 1024 ** 3 ? `${gb(b)} GB` : mb(b));

type Sort = 'default' | 'memory' | 'disk' | 'cpu';

/** Uso de CPU do ambiente em % do limite da Receita (100% = o limite inteiro; sem limite conhecido, de 1 CPU). */
const cpuPercent = (w: WorkspaceOps) =>
  (w.cpuMillis / (w.cpuLimitMillis > 0 ? w.cpuLimitMillis : 1000)) * 100;

/** Painel de operação: estado, quem usa, ligados/máximo, início do TTL e consumo de cada ambiente. */
@customElement('operations-page')
export class OperationsPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
      .panels {
        display: grid;
        grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
        gap: 10px;
        margin-bottom: 20px;
      }
      .panel {
        display: grid;
        gap: 6px;
        align-content: start;
        padding: 12px 14px;
        border-radius: 16px;
        background: var(--md-sys-color-surface-container-high);
      }
      .panel h2 {
        margin: 0 0 2px;
        font-size: 0.95rem;
      }
      .prow {
        display: grid;
        grid-template-columns: 1fr auto;
        align-items: center;
        gap: 0 12px;
        font-size: 0.85rem;
      }
      .prow strong {
        font-weight: 500;
      }
      .prow .detail {
        grid-column: 1 / -1;
        font-size: 0.72rem;
        color: var(--md-sys-color-on-surface-variant);
      }
      .ws-grid {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
        gap: 10px;
      }
      .ws {
        display: grid;
        gap: 8px;
        align-content: start;
        padding: 12px 14px;
        border-radius: 16px;
        background: var(--md-sys-color-surface-container-high);
      }
      .ws-head {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 6px 10px;
      }
      .ws-head .chip {
        flex: none;
        max-width: 100%;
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
      .ws-title {
        display: grid;
        flex: 1 1 6rem;
        min-width: 0;
      }
      .ws-title strong {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .small {
        font-size: 0.75rem;
      }
      .ws-meta {
        display: flex;
        flex-wrap: wrap;
        gap: 4px 12px;
        font-size: 0.8rem;
      }
      .m {
        display: inline-flex;
        align-items: center;
        gap: 4px;
        color: var(--md-sys-color-on-surface-variant);
      }
      .bar {
        height: 4px;
        border-radius: 2px;
        background: color-mix(in srgb, var(--md-sys-color-on-surface) 12%, transparent);
        overflow: hidden;
      }
      .bar span {
        display: block;
        height: 100%;
        background: var(--md-sys-color-primary);
      }
      .ws-foot {
        display: flex;
        justify-content: flex-end;
      }
    `,
  ];

  @state() private ops: Operations | null = null;
  @state() private history: Sample[] = [];
  @state() private queue: QueueStats[] = [];
  @state() private selected = '';
  @state() private sort: Sort = 'default';
  @state() private error = '';
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => void this.load(), 5000);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      this.ops = await get<Operations>('/api/v1/operations');
      this.queue = await get<QueueStats[]>('/api/v1/queue');
      if (this.selected) await this.loadHistory(this.selected);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async loadHistory(workspaceId: string): Promise<void> {
    const from = new Date(Date.now() - 6 * 3600 * 1000).toISOString();
    this.history = await get<Sample[]>(
      `/api/v1/operations/history?scope=workspace&workspaceId=${workspaceId}&from=${encodeURIComponent(from)}`,
    );
  }

  private async select(w: WorkspaceOps): Promise<void> {
    this.selected = this.selected === w.workspaceId ? '' : w.workspaceId;
    this.history = [];
    if (this.selected) await this.loadHistory(this.selected);
  }

  private spark(): unknown {
    const pts = this.history.filter((s) => s.memBytes > 0);
    if (pts.length < 2) return html`<p class="muted">${t('operations.no_history')}</p>`;
    const max = Math.max(...pts.map((p) => p.memBytes));
    const w = 400;
    const h = 60;
    const path = pts
      .map((p, i) => `${(i / (pts.length - 1)) * w},${h - (p.memBytes / max) * h}`)
      .join(' ');
    return html`<div>
      <span class="muted"
        >${t('operations.memory_history')} (${t('operations.max')}: ${mb(max)})</span
      >
      <svg
        viewBox="0 0 ${w} ${h}"
        width="100%"
        height="60"
        role="img"
        aria-label=${t('operations.memory_history')}
      >
        ${svg`<polyline fill="none" stroke="var(--md-sys-color-primary)" stroke-width="2" points=${path}></polyline>`}
      </svg>
    </div>`;
  }

  private sorted(list: WorkspaceOps[]): WorkspaceOps[] {
    const key: Record<Sort, (w: WorkspaceOps) => number> = {
      default: () => 0,
      memory: (w) => w.memBytes,
      disk: (w) => w.diskBytes,
      cpu: cpuPercent,
    };
    return [...list].sort((a, b) => key[this.sort](b) - key[this.sort](a));
  }

  private workspace(w: WorkspaceOps) {
    const diskPct =
      w.diskLimitBytes > 0 ? Math.min(100, Math.round((w.diskBytes / w.diskLimitBytes) * 100)) : 0;
    const live = w.state === 'running'; // memória e CPU só existem com o ambiente ligado; o disco fica
    return html`<div class="ws">
      <div class="ws-head">
        <span class="appico">${icon('code', 18)}</span>
        <div class="ws-title">
          <strong>${w.appName}</strong>
          <span class="muted small">${w.areaName}</span>
        </div>
        <span class="chip ${workspaceStateTone(w.state, w.activity)}"
          >${workspaceStateLabel(w.state, w.activity)}</span
        >
      </div>
      <div class="ws-meta">
        <span class="m"
          ><span class="sr">${t('operations.ws.mem')}</span
          >${icon('memory', 16)}${live ? mb(w.memBytes) : '—'}</span
        >
        <span class="m"
          ><span class="sr">${t('operations.ws.cpu')}</span>${icon('speed', 16)}<span
            title=${t('operations.ws.cpu_title', { limit: (w.cpuLimitMillis || 1000) / 1000 })}
            >${live ? pct(cpuPercent(w)) : '—'}</span
          ></span
        >
        <span class="m"
          ><span class="sr">${t('operations.ws.disk')}</span>${icon('disk', 16)}${mb(w.diskBytes)} /
          ${mb(w.diskLimitBytes)}</span
        >
      </div>
      <div class="bar" role="presentation"><span style="width:${diskPct}%"></span></div>
      ${w.inUseBy ? html`<span class="m small">${icon('person', 16)}${t('my_apps.in_use_by', { name: w.inUseBy })}</span>` : nothing}
      ${w.ttlEndsAt ? html`<span class="m small muted">${icon('clock', 16)}${t('operations.ttl_ends', { when: new Date(w.ttlEndsAt).toLocaleString() })}</span>` : nothing}
      <div class="ws-foot">
        ${iconButton('history', t('operations.history'), () => void this.select(w))}
      </div>
      ${this.selected === w.workspaceId ? this.spark() : nothing}
    </div>`;
  }

  private row(ico: IconName, label: string, value: string, detail = '') {
    return html`<div class="prow">
      <span class="m">${icon(ico, 16)}${label}</span>
      <strong>${value}</strong>
      ${detail ? html`<span class="detail">${detail}</span>` : nothing}
    </div>`;
  }

  override render() {
    const o = this.ops;
    if (!o)
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`}`;
    const queueIcons: Record<string, IconName> = {
      provision: 'build',
      start: 'play',
      stop: 'stop',
      delete: 'trash',
    };
    const wsMem = o.workspaces.reduce((n, w) => n + (w.state === 'running' ? w.memBytes : 0), 0);
    const wsCpu = o.workspaces.reduce((n, w) => n + (w.state === 'running' ? w.cpuMillis : 0), 0);
    const wsDisk = o.workspaces.reduce((n, w) => n + w.diskBytes, 0);
    const share = (part: number, whole: number) => pct(whole > 0 ? (part / whole) * 100 : 0);
    return html`
      <div class="page-head"><h1>${t('operations.title')}</h1></div>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="panels">
        <section class="panel" aria-label=${t('operations.server')}>
          <h2>${t('operations.server')}</h2>
          ${
            o.server.hostTotalBytes > 0
              ? this.row(
                  'memory',
                  t('operations.ws.mem'),
                  `${gb(o.server.hostUsedBytes)} / ${gb(o.server.hostTotalBytes)} GB`,
                  t('operations.stat.memory_craftero', { size: mb(o.server.memBytes) }),
                )
              : this.row('memory', t('operations.ws.mem'), mb(o.server.memBytes))
          }
          ${
            o.server.hostCpus > 0
              ? this.row(
                  'speed',
                  t('operations.ws.cpu'),
                  pct(o.server.hostCpuPercent),
                  t('operations.stat.cpu_detail', {
                    cores: o.server.hostCpus,
                    craftero: pct(o.server.cpuMillis / (o.server.hostCpus * 10)),
                  }),
                )
              : this.row('speed', t('operations.ws.cpu'), pct(o.server.cpuMillis / 10))
          }
          ${
            o.server.hostDiskTotalBytes > 0
              ? this.row(
                  'disk',
                  t('operations.ws.disk'),
                  `${gb(o.server.hostDiskUsedBytes)} / ${gb(o.server.hostDiskTotalBytes)} GB`,
                )
              : nothing
          }
        </section>
        <section class="panel" aria-label=${t('operations.workspaces')}>
          <h2>${t('operations.workspaces')}</h2>
          ${this.row('play', t('operations.stat.running'), `${o.running}/${o.max}`)}
          ${this.row(
            'memory',
            t('operations.ws.mem'),
            size(wsMem),
            o.server.hostTotalBytes > 0
              ? t('operations.stat.ws_share', { pct: share(wsMem, o.server.hostTotalBytes) })
              : '',
          )}
          ${this.row(
            'speed',
            t('operations.ws.cpu'),
            pct(wsCpu / (o.server.hostCpus > 0 ? o.server.hostCpus * 10 : 10)),
          )}
          ${this.row(
            'disk',
            t('operations.ws.disk'),
            size(wsDisk),
            o.server.hostDiskTotalBytes > 0
              ? t('operations.stat.ws_share', { pct: share(wsDisk, o.server.hostDiskTotalBytes) })
              : '',
          )}
        </section>
        <section class="panel" role="group" aria-label=${t('operations.queue.title')}>
          <h2>${t('operations.queue.title')}</h2>
          ${this.queue.map((q) =>
            this.row(
              queueIcons[q.class] ?? 'build',
              t(`operations.queue.${q.class}`),
              `${q.running}/${q.limit}`,
              t('operations.stat.queued', { n: q.queued }),
            ),
          )}
        </section>
      </div>
      ${o.workspaces.length === 0 ? html`<p class="muted">${t('operations.empty')}</p>` : nothing}
      ${
        o.workspaces.length > 1
          ? html`<div class="filters">
              ${filterSelect(
                t('operations.sort'),
                this.sort,
                [
                  ['default', t('operations.sort.default')],
                  ['memory', t('operations.sort.memory')],
                  ['disk', t('operations.sort.disk')],
                  ['cpu', t('operations.sort.cpu')],
                ],
                (v) => (this.sort = v as Sort),
              )}
            </div>`
          : nothing
      }
      <div class="ws-grid">${this.sorted(o.workspaces).map((w) => this.workspace(w))}</div>
    `;
  }
}

registerRoute({ pattern: '/admin/operations', tag: 'operations-page', adminOnly: true });
