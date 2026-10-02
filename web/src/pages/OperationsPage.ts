import { LitElement, html, nothing, svg } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import type { Operations, QueueStats, Sample, WorkspaceOps } from '../api/types';
import { pageStyles } from '../components/ui';
import { workspaceStateLabel } from '../components/workspace-state';
import { t } from '../i18n';
import { registerRoute } from '../router';

const mb = (b: number) => `${Math.round(b / (1024 * 1024))} MB`;

/** Painel de operação: estado, quem usa, ligados/máximo, início do TTL e consumo de cada ambiente. */
@customElement('operations-page')
export class OperationsPage extends LitElement {
  static override styles = pageStyles;

  @state() private ops: Operations | null = null;
  @state() private history: Sample[] = [];
  @state() private queue: QueueStats[] = [];
  @state() private selected = '';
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

  override render() {
    const o = this.ops;
    if (!o)
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`}`;
    return html`
      <h1>${t('operations.title')}</h1>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="toolbar">
        <span class="chip">${t('operations.running', { running: o.running, max: o.max })}</span>
        <span class="muted"
          >${t('operations.server')}: ${mb(o.server.memBytes)} · ${o.server.cpuMillis} m</span
        >
      </div>
      <div class="toolbar">
        ${this.queue.map(
          (q) =>
            html`<span class="chip" title=${t('operations.queue_hint')}
              >${t(`operations.queue.${q.class}`)}:
              ${t('operations.queue_state', { running: q.running, limit: q.limit, queued: q.queued })}</span
            >`,
        )}
      </div>
      ${o.workspaces.length === 0 ? html`<p class="muted">${t('operations.empty')}</p>` : nothing}
      ${o.workspaces.map(
        (w) => html`
          <div class="card">
            <header>
              <h2 class="grow">${w.appName}</h2>
              <span class="chip">${w.areaName}</span>
              <span class="chip">${workspaceStateLabel(w.state, w.activity)}</span>
            </header>
            ${w.inUseBy ? html`<span>${t('my_apps.in_use_by', { name: w.inUseBy })}</span>` : nothing}
            ${w.ttlEndsAt ? html`<span class="muted">${t('operations.ttl_ends', { when: new Date(w.ttlEndsAt).toLocaleString() })}</span>` : nothing}
            <span class="muted"
              >${t('operations.usage', { mem: mb(w.memBytes), cpu: w.cpuMillis, disk: mb(w.diskBytes), limit: mb(w.diskLimitBytes) })}</span
            >
            <div class="toolbar">
              <md-text-button @click=${() => void this.select(w)}
                >${t('operations.history')}</md-text-button
              >
            </div>
            ${this.selected === w.workspaceId ? this.spark() : nothing}
          </div>
        `,
      )}
    `;
  }
}

registerRoute({ pattern: '/admin/operations', tag: 'operations-page', adminOnly: true });
