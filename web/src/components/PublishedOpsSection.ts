import { LitElement, css, html, nothing, svg } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import type { PublishedOpsApp } from '../api/operations-published-types';
import type { Sample } from '../api/types';
import { t } from '../i18n';
import { bytesLabel } from './bytes';
import { icon } from './icons';
import { meter, meterStyles } from './meter';
import { iconButton, pageStyles } from './ui';

const STATE_CHIP: Record<string, string> = { running: 'ok', stopped: 'idle', unknown: 'idle' };

/**
 * Apps publicados na Operação (spec 007): estado, memória, processamento e armazenamento de cada app que o Averitor publica, com o limite
 * e o destaque a partir de 80% e 100%. App sem leitura aparece como "sem monitoramento" com o motivo, nunca com um valor antigo.
 */
@customElement('published-ops-section')
export class PublishedOpsSection extends LitElement {
  static override styles = [
    pageStyles,
    meterStyles,
    css`
      .grid {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
        gap: 10px;
      }
      .card {
        display: grid;
        gap: 8px;
        align-content: start;
        padding: 12px 14px;
        border-radius: 16px;
        background: var(--md-sys-color-surface-container-high);
      }
      .card.near {
        outline: 2px solid var(--md-sys-color-tertiary, #b26a00);
      }
      .card.over {
        outline: 2px solid var(--md-sys-color-error);
      }
      .head {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 6px 10px;
      }
      .title {
        display: grid;
        flex: 1 1 6rem;
        min-width: 0;
      }
      .title strong {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .small {
        font-size: 0.75rem;
      }
      .meta {
        display: grid;
        gap: 6px;
        font-size: 0.8rem;
      }
      .foot {
        display: flex;
        justify-content: flex-end;
      }
    `,
  ];

  @property({ attribute: false }) apps: PublishedOpsApp[] = [];
  @state() private selected = '';
  @state() private history: Sample[] = [];
  @state() private error = '';

  override willUpdate(changed: Map<string, unknown>): void {
    if (changed.has('apps') && this.selected) void this.loadHistory(this.selected);
  }

  private async loadHistory(appId: string): Promise<void> {
    const from = new Date(Date.now() - 7 * 24 * 3600 * 1000).toISOString();
    try {
      this.history = await get<Sample[]>(`/api/v1/operations/history?scope=published&appId=${encodeURIComponent(appId)}&from=${encodeURIComponent(from)}`);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async toggle(a: PublishedOpsApp): Promise<void> {
    this.selected = this.selected === a.appId ? '' : a.appId;
    this.history = [];
    if (this.selected) await this.loadHistory(this.selected);
  }

  private spark(label: string, pick: (s: Sample) => number, fmt: (v: number) => string) {
    const pts = this.history.filter((s) => pick(s) > 0);
    if (pts.length < 2) return nothing;
    const max = Math.max(...pts.map(pick));
    const w = 400;
    const h = 50;
    const path = pts.map((p, i) => `${(i / (pts.length - 1)) * w},${h - (pick(p) / max) * h}`).join(' ');
    return html`<div>
      <span class="muted small">${label} (${t('operations.max')}: ${fmt(max)})</span>
      <svg viewBox="0 0 ${w} ${h}" width="100%" height="50" role="img" aria-label=${label}>
        ${svg`<polyline fill="none" stroke="var(--md-sys-color-primary)" stroke-width="2" points=${path}></polyline>`}
      </svg>
    </div>`;
  }

  private card(a: PublishedOpsApp) {
    const live = a.monitoring === 'ok' && a.state === 'running';
    const monitored = a.monitoring === 'ok';
    const storage =
      a.storageBytes === null
        ? html`<span class="m small muted">${icon('disk', 16)}${t('operations.published.storage_never')}</span>`
        : meter({
            ico: 'disk',
            label: t('operations.published.storage'),
            text: `${bytesLabel(a.storageBytes)} / ${bytesLabel(a.storageLimitBytes)}`,
            fraction: a.storageLimitBytes > 0 ? a.storageBytes / a.storageLimitBytes : undefined,
            title: a.storageMeasuredAt ? t('operations.published.storage_title', { when: new Date(a.storageMeasuredAt).toLocaleString() }) : '',
            showState: true,
          });
    return html`<div class="card ${a.storageBand === 100 ? 'over' : a.storageBand === 80 ? 'near' : ''}" data-band=${a.storageBand}>
      <div class="head">
        <span class="chip idle" aria-hidden="true">${icon('publish', 18)}</span>
        <div class="title">
          <strong>${a.appName}</strong>
          <span class="muted small">${a.areaName}</span>
        </div>
        ${monitored
          ? html`<span class="chip ${STATE_CHIP[a.state] ?? 'idle'}">${t(`operations.published.state.${a.state}`)}</span>`
          : html`<span class="chip warn">${t('operations.published.no_monitoring')}</span>`}
      </div>
      ${monitored
        ? nothing
        : html`<p class="muted small" role="status">${t(`operations.published.reason.${a.monitoringReason || 'pending'}`)}</p>`}
      <div class="meta">
        ${monitored
          ? html`${meter({ ico: 'memory', label: t('operations.ws.mem'), text: live ? bytesLabel(a.memBytes) : '—' })}
            ${meter({ ico: 'speed', label: t('operations.ws.cpu'), text: live ? t('operations.published.cpu_millis', { n: a.cpuMillis }) : '—' })}`
          : nothing}
        ${storage}
      </div>
      <div class="foot">${iconButton('history', t('operations.history'), () => void this.toggle(a))}</div>
      ${this.selected === a.appId
        ? html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
          ${this.history.length < 2
            ? html`<p class="muted small">${t('operations.no_history')}</p>`
            : html`${this.spark(t('operations.published.mem_history'), (s) => s.memBytes, bytesLabel)}
              ${this.spark(t('operations.published.cpu_history'), (s) => s.cpuMillis, (v) => t('operations.published.cpu_millis', { n: v }))}`}`
        : nothing}
    </div>`;
  }

  override render() {
    if (this.apps.length === 0) return nothing;
    return html`<section aria-labelledby="pub-title">
      <h2 id="pub-title">${t('operations.published.title')}</h2>
      <p class="hint">${t('operations.published.hint')}</p>
      <div class="grid">${this.apps.map((a) => this.card(a))}</div>
    </section>`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'published-ops-section': PublishedOpsSection;
  }
}
