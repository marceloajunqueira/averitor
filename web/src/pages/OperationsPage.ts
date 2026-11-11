import { LitElement, css, html, nothing, svg } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import type { Operations, QueueStats, Sample, WorkspaceOps } from '../api/types';
import '../components/PublishedOpsSection';
import '../components/QuotaCard';
import { icon, type IconName } from '../components/icons';
import { meter, meterStyles } from '../components/meter';
import { filterSelect, iconButton, pageStyles, tabStyles } from '../components/ui';
import { workspaceStateLabel, workspaceStateTone } from '../components/workspace-state';
import { t } from '../i18n';
import { registerRoute } from '../router';

const mb = (b: number) => `${Math.round(b / (1024 * 1024))} MB`;
const pct = (v: number) => `${v.toLocaleString('pt-BR', { maximumFractionDigits: 1 })}%`;
const gb = (b: number) => (b / 1024 ** 3).toLocaleString('pt-BR', { maximumFractionDigits: 1 });
const size = (b: number) => (b >= 1024 ** 3 ? `${gb(b)} GB` : mb(b));

type Sort = 'default' | 'memory' | 'disk' | 'cpu';
const TABS = ['workspaces', 'published'] as const;
type Tab = (typeof TABS)[number];

/** Uso de CPU do ambiente em % do limite da Receita (100% = o limite inteiro; sem limite conhecido, de 1 CPU). */
const cpuPercent = (w: WorkspaceOps) =>
  (w.cpuMillis / (w.cpuLimitMillis > 0 ? w.cpuLimitMillis : 1000)) * 100;

/** Painel de operação: estado, quem usa, ligados/máximo, início do TTL e consumo de cada ambiente. */
@customElement('operations-page')
export class OperationsPage extends LitElement {
  static override styles = [
    pageStyles,
    tabStyles,
    meterStyles,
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
      .panel .note {
        margin-top: 4px;
        padding-top: 6px;
        border-top: 1px solid var(--md-sys-color-outline-variant);
        font-size: 0.75rem;
        color: var(--md-sys-color-on-surface-variant);
      }
      .ws-group {
        margin-bottom: 20px;
      }
      .ws-group-title {
        margin: 0 0 8px;
        font-size: 1rem;
        font-weight: 500;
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
        display: grid;
        gap: 6px;
        font-size: 0.8rem;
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
  @state() private sort: Sort = 'memory';
  @state() private error = '';
  @state() private tab: Tab = 'workspaces';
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

  /** Setas, Home e End trocam de aba (padrão WAI-ARIA de abas). */
  private readonly tabKey = (e: KeyboardEvent): void => {
    const i = TABS.indexOf(this.tab);
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: TABS.length - 1 }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    this.tab = TABS[(next + TABS.length) % TABS.length]!;
    void this.updateComplete.then(() => this.renderRoot.querySelector<HTMLElement>(`#tab-${this.tab}`)?.focus());
  };

  private sorted(list: WorkspaceOps[]): WorkspaceOps[] {
    const key: Record<Sort, (w: WorkspaceOps) => number> = {
      default: () => 0,
      memory: (w) => w.memBytes,
      disk: (w) => w.diskBytes,
      cpu: cpuPercent,
    };
    // empate (ex.: desligados, todos com 0 de memória): o maior disco primeiro e, por fim, o nome
    return [...list].sort(
      (a, b) =>
        key[this.sort](b) - key[this.sort](a) || b.diskBytes - a.diskBytes || a.appName.localeCompare(b.appName),
    );
  }

  /** Ligado é o ambiente rodando ou ligando; o resto (parado, preparando, com erro) conta como desligado. */
  private static isOn(w: WorkspaceOps): boolean {
    return w.state === 'running' || w.state === 'starting';
  }

  private group(title: string, list: WorkspaceOps[]) {
    if (list.length === 0) return nothing;
    return html`<section class="ws-group" aria-label=${title}>
      <h2 class="ws-group-title">${title} <span class="muted">(${list.length})</span></h2>
      <div class="ws-grid">${this.sorted(list).map((w) => this.workspace(w))}</div>
    </section>`;
  }

  /** Medidor com o consumo e, quando há limite, uma barra com a fração usada (limitada a 100%). */
  private meter(ico: IconName, label: string, text: string, fraction: number, title = '') {
    return meter({ ico, label, text, fraction, title });
  }

  private workspace(w: WorkspaceOps) {
    const live = w.state === 'running'; // memória e CPU só existem com o ambiente ligado; o disco fica
    const memText = live
      ? `${mb(w.memBytes)}${w.memLimitBytes > 0 ? ` / ${mb(w.memLimitBytes)}` : ''}`
      : w.memLimitBytes > 0
        ? `— / ${mb(w.memLimitBytes)}`
        : '—';
    const memFraction = live && w.memLimitBytes > 0 ? w.memBytes / w.memLimitBytes : 0;
    const cpuLimit = (w.cpuLimitMillis || 1000) / 1000;
    const diskFraction = w.diskLimitBytes > 0 ? w.diskBytes / w.diskLimitBytes : 0;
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
        ${this.meter('memory', t('operations.ws.mem'), memText, memFraction)}
        ${this.meter(
          'speed',
          t('operations.ws.cpu'),
          live
            ? `${pct(cpuPercent(w))} / ${cpuLimit.toLocaleString('pt-BR')} CPU`
            : `— / ${cpuLimit.toLocaleString('pt-BR')} CPU`,
          live ? cpuPercent(w) / 100 : 0,
          t('operations.ws.cpu_title', { limit: cpuLimit }),
        )}
        ${this.meter(
          'disk',
          t('operations.ws.disk'),
          `${mb(w.diskBytes)} / ${mb(w.diskLimitBytes)}`,
          diskFraction,
          w.diskMeasuredAt
            ? t('operations.ws.disk_title', { when: new Date(w.diskMeasuredAt).toLocaleString() })
            : '',
        )}
      </div>
      ${w.inUseBy ? html`<span class="m small">${icon('person', 16)}${t('my_apps.in_use_by', { name: w.inUseBy })}</span>` : nothing}
      ${w.ttlEndsAt ? html`<span class="m small muted">${icon('clock', 16)}${t('operations.ttl_ends', { when: new Date(w.ttlEndsAt).toLocaleString() })}</span>` : nothing}
      <div class="ws-foot">
        ${iconButton('history', t('operations.history'), () => void this.select(w))}
      </div>
      ${this.selected === w.workspaceId ? this.spark() : nothing}
    </div>`;
  }

  private row(ico: IconName, label: string, value: string) {
    return html`<div class="prow">
      <span class="m">${icon(ico, 16)}${label}</span>
      <strong>${value}</strong>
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
    // as abas só existem com apps publicados; sem eles a tela é a de sempre
    const pubApps = o.publishedApps ?? [];
    const hasPub = pubApps.length > 0;
    // só valem os apps ligados e monitorados (sem valor antigo); o armazenamento soma as últimas medições
    const live = pubApps.filter((a) => a.monitoring === 'ok' && a.state === 'running');
    const pubMem = live.reduce((n, a) => n + a.memBytes, 0);
    const pubCpu = live.reduce((n, a) => n + a.cpuMillis, 0);
    const pubStorage = pubApps.reduce((n, a) => n + (a.storageBytes ?? 0), 0);
    const pubUnmonitored = pubApps.filter((a) => a.monitoring !== 'ok').length;
    const tab: Tab = hasPub ? this.tab : 'workspaces';
    const srv = o.server;
    const cores = srv && srv.hostCpus > 0 ? srv.hostCpus : 1;
    return html`
      <div class="page-head"><h1>${t('operations.title')}</h1></div>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="panels">
        ${srv
          ? html`<section class="panel" aria-label=${t('operations.server')}>
          <h2>${t('operations.server')}</h2>
          ${this.row(
            'memory',
            t('operations.ws.mem'),
            srv.hostTotalBytes > 0
              ? `${gb(srv.hostUsedBytes)} / ${gb(srv.hostTotalBytes)} GB`
              : mb(srv.memBytes),
          )}
          ${this.row('speed', t('operations.ws.cpu'), pct(srv.hostCpus > 0 ? srv.hostCpuPercent : srv.cpuMillis / 10))}
          ${
            srv.hostDiskTotalBytes > 0
              ? this.row(
                  'disk',
                  t('operations.ws.disk'),
                  `${gb(srv.hostDiskUsedBytes)} / ${gb(srv.hostDiskTotalBytes)} GB`,
                )
              : nothing
          }
          <div class="note">
            ${t('operations.stat.averitor', { mem: mb(srv.memBytes), cpu: pct(srv.cpuMillis / (cores * 10)) })}
          </div>
        </section>`
          : nothing}
        <section class="panel" aria-label=${t('operations.workspaces')}>
          <h2>${t('operations.workspaces')}</h2>
          ${this.row('play', t('operations.stat.running'), `${o.running}/${o.max}`)}
          ${this.row('memory', t('operations.ws.mem'), size(wsMem))}
          ${this.row('speed', t('operations.ws.cpu'), pct(wsCpu / (cores * 10)))}
          ${this.row('disk', t('operations.ws.disk'), size(wsDisk))}
        </section>
        ${hasPub
          ? html`<section class="panel" aria-label=${t('operations.published.title')}>
              <h2>${t('operations.published.title')}</h2>
              ${this.row('play', t('operations.stat.running'), `${live.length}/${pubApps.length}`)}
              ${this.row('memory', t('operations.ws.mem'), size(pubMem))}
              ${this.row('speed', t('operations.ws.cpu'), pct(pubCpu / (cores * 10)))}
              ${this.row('disk', t('operations.published.storage'), size(pubStorage))}
              ${pubUnmonitored > 0 ? html`<div class="note">${t('operations.published.unmonitored', { n: pubUnmonitored })}</div>` : nothing}
            </section>`
          : nothing}
        <section class="panel" role="group" aria-label=${t('operations.queue.title')}>
          <h2>${t('operations.queue.title')}</h2>
          ${this.queue.map((q) =>
            this.row(
              queueIcons[q.class] ?? 'build',
              t(`operations.queue.${q.class}`),
              `${q.running}/${q.limit}`,
            ),
          )}
        </section>
      </div>
      ${o.quota ? html`<quota-card .usage=${o.quota.usage}></quota-card>` : nothing}
      ${hasPub
        ? html`<div class="tabs" role="tablist" aria-label=${t('operations.title')} @keydown=${this.tabKey}>
        ${TABS.map(
          (k) =>
            html`<button
              role="tab"
              id=${`tab-${k}`}
              aria-selected=${tab === k ? 'true' : 'false'}
              aria-controls="panel"
              tabindex=${tab === k ? '0' : '-1'}
              @click=${() => (this.tab = k)}
            >
              ${t(`operations.tab.${k}`)}
            </button>`,
        )}
      </div>`
        : nothing}
      <div role="tabpanel" id="panel" aria-labelledby=${`tab-${tab}`}>
        ${tab === 'published'
          ? html`<published-ops-section .apps=${o.publishedApps ?? []}></published-ops-section>`
          : html`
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
      ${this.group(t('operations.group.on'), o.workspaces.filter((w) => OperationsPage.isOn(w)))}
      ${this.group(t('operations.group.off'), o.workspaces.filter((w) => !OperationsPage.isOn(w)))}
`}
      </div>
    `;
  }
}

registerRoute({ pattern: '/admin/operations', tag: 'operations-page', adminOnly: true });
