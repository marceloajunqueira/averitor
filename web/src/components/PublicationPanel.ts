import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type {
  DriftResult,
  LogPage,
  PublicationItem,
  PublicationStage,
  PublicationSummary,
} from '../api/types';
import { icon } from './icons';
import { activityBar, pageStyles } from './ui';
import './AccessPanel';
import './EnvPanel';
import { t } from '../i18n';

type Tab = 'summary' | 'env' | 'history' | 'applog' | 'access';

const FLOW: PublicationStage[] = ['queued', 'fetching', 'building', 'starting', 'live'];
const POLL_MS = 3000;
const SLOW_EVERY = 5;

interface LogView {
  text: string;
  next: number;
  done: boolean;
  truncated: boolean;
  source: 'live' | 'stored';
  unavailable: boolean;
}

/** Gestão da publicação de um app: resumo e ações, variáveis, histórico com logs, logs do app e (admin) acesso. */
@customElement('publication-panel')
export class PublicationPanel extends LitElement {
  static override styles = [
    pageStyles,
    css`
      [role='tablist'] {
        display: flex;
        gap: 4px;
        flex-wrap: wrap;
        margin: 8px 0 16px;
        border-bottom: 1px solid var(--md-sys-color-outline-variant);
      }
      [role='tab'] {
        padding: 10px 16px;
        border: 0;
        border-bottom: 3px solid transparent;
        background: none;
        color: var(--md-sys-color-on-surface-variant);
        font: inherit;
        cursor: pointer;
      }
      [role='tab'][aria-selected='true'] {
        color: var(--md-sys-color-primary);
        border-bottom-color: var(--md-sys-color-primary);
      }
      [role='tab']:focus-visible {
        outline: 2px solid var(--md-sys-color-primary);
        outline-offset: -2px;
      }
      ul.stages {
        list-style: none;
        padding: 0;
        margin: 8px 0;
        display: grid;
        gap: 4px;
      }
      ul.stages li {
        display: flex;
        align-items: center;
        gap: 8px;
      }
      .head {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 8px 12px;
      }
      .pub {
        padding: 12px 14px;
        margin-bottom: 8px;
        border-radius: 12px;
        background: var(--md-sys-color-surface-container-high);
        display: grid;
        gap: 6px;
      }
      pre.log {
        margin: 0;
        padding: 12px 16px;
        max-height: 50vh;
        overflow: auto;
        border-radius: 12px;
        background: var(--md-sys-color-surface-container-highest);
        font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
        font-size: 0.82rem;
        line-height: 1.5;
        white-space: pre-wrap;
        overflow-wrap: anywhere;
      }
      .pinned {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 8px 16px;
        padding: 12px 16px;
        border-radius: 12px;
        background: var(--md-sys-color-tertiary-container);
        color: var(--md-sys-color-on-tertiary-container);
      }
      .mono {
        font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      }
    `,
  ];

  @property() appId = '';
  @property({ type: Boolean }) admin = false;

  @state() private tab: Tab = 'summary';
  @state() private sum: PublicationSummary | null = null;
  @state() private error = '';
  @state() private notice = '';
  @state() private busy = false;
  @state() private history: PublicationItem[] = [];
  @state() private openLog = '';
  @state() private logs: Record<string, LogView> = {};
  @state() private appLog: { text: string; unavailable: boolean } | null = null;
  @state() private drift: DriftResult | null = null;
  @state() private rollback: PublicationItem | null = null;
  @state() private copied = false;
  private timer: number | undefined;
  private ticks = 0;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.reload();
    this.timer = window.setInterval(() => void this.tick(), POLL_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  override updated(changed: Map<string, unknown>): void {
    if (changed.has('appId') && changed.get('appId') !== undefined) void this.reload();
  }

  private get base(): string {
    return `/api/v1/apps/${this.appId}`;
  }

  private async tick(): Promise<void> {
    this.ticks++;
    const publishing = this.sum?.state === 'publishing';
    if (publishing || this.ticks % SLOW_EVERY === 0) await this.loadSummary();
    if (this.tab === 'history' && (publishing || this.ticks % SLOW_EVERY === 0))
      await this.loadHistory();
    if (this.openLog && !this.logs[this.openLog]?.done) await this.loadLog(this.openLog);
  }

  private async reload(): Promise<void> {
    await this.loadSummary();
    if (this.tab === 'history') await this.loadHistory();
  }

  private async loadSummary(): Promise<void> {
    if (!this.appId) return;
    try {
      this.sum = await get<PublicationSummary>(`${this.base}/publication`);
      this.error = '';
      const l = this.sum.latest;
      if (l?.state === 'failed' && !this.logs[l.id]) await this.loadLog(l.id);
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async loadHistory(): Promise<void> {
    try {
      this.history = await get<PublicationItem[]>(`${this.base}/publications?limit=30`);
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async loadLog(id: string): Promise<void> {
    const cur = this.logs[id];
    try {
      const page = await get<LogPage>(
        `${this.base}/publications/${id}/log?offset=${cur?.next ?? 0}`,
      );
      const text = page.source === 'stored' ? page.text : (cur?.text ?? '') + page.text;
      this.logs = {
        ...this.logs,
        [id]: {
          text,
          next: page.nextOffset,
          done: page.done,
          truncated: page.truncated,
          source: page.source,
          unavailable: false,
        },
      };
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) {
        this.logs = {
          ...this.logs,
          [id]: {
            text: '',
            next: 0,
            done: true,
            truncated: false,
            source: 'stored',
            unavailable: true,
          },
        };
      } else if (!cur) {
        this.error = errorMessage(e);
      }
    }
  }

  private async loadAppLog(): Promise<void> {
    try {
      const r = await get<{ text: string }>(`${this.base}/publication/app-log?lines=300`);
      this.appLog = { text: r.text, unavailable: false };
      this.error = '';
    } catch (e) {
      if (e instanceof ApiError && e.code === 'publication.capability_missing')
        this.appLog = { text: '', unavailable: true };
      else this.error = errorMessage(e);
    }
  }

  private async loadDrift(): Promise<void> {
    try {
      this.drift = await get<DriftResult>(`${this.base}/publication/drift`);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async run(fn: () => Promise<unknown>, notice = ''): Promise<boolean> {
    this.busy = true;
    this.notice = '';
    try {
      await fn();
      this.error = '';
      this.notice = notice;
      await this.loadSummary();
      if (this.tab === 'history') await this.loadHistory();
      return true;
    } catch (e) {
      this.error = errorMessage(e);
      return false;
    } finally {
      this.busy = false;
    }
  }

  private setTab(tab: Tab): void {
    this.tab = tab;
    if (tab === 'history') void this.loadHistory();
    if (tab === 'applog') void this.loadAppLog();
  }

  private toggleLog(id: string): void {
    this.openLog = this.openLog === id ? '' : id;
    if (this.openLog && !this.logs[id]) void this.loadLog(id);
  }

  private async copy(text: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(text);
      this.copied = true;
      window.setTimeout(() => (this.copied = false), 2000);
    } catch {
      this.copied = false;
    }
  }

  private when(iso?: string): string {
    return iso ? new Date(iso).toLocaleString() : '';
  }

  private short(sha?: string): string {
    return sha ? sha.slice(0, 8) : '';
  }

  override render() {
    const s = this.sum;
    if (!s)
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('publication.loading')}</p>`}`;
    const tabs: [Tab, string][] = [
      ['summary', 'publication.tab.summary'],
      ...(s.capabilities.envs ? [['env', 'publication.tab.env'] as [Tab, string]] : []),
      ['history', 'publication.tab.history'],
      ...(s.capabilities.appLogs ? [['applog', 'publication.tab.applog'] as [Tab, string]] : []),
      ...(this.admin ? [['access', 'publication.tab.access'] as [Tab, string]] : []),
    ];
    return html`
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.notice ? html`<p class="ok" role="status">${this.notice}</p>` : nothing}
      <div role="tablist" aria-label=${t('publication.title')}>
        ${tabs.map(
          ([id, label]) =>
            html`<button
              role="tab"
              id="tab-${id}"
              aria-selected=${this.tab === id ? 'true' : 'false'}
              aria-controls="panel-${id}"
              @click=${() => this.setTab(id)}
            >
              ${t(label)}
            </button>`,
        )}
      </div>
      <div role="tabpanel" id="panel-${this.tab}" aria-labelledby="tab-${this.tab}">
        ${this.tab === 'summary' ? this.renderSummary(s) : nothing}
        ${
          this.tab === 'env'
            ? html`<env-panel
                .appId=${this.appId}
                @applied=${() => void this.loadSummary()}
              ></env-panel>`
            : nothing
        }
        ${this.tab === 'history' ? this.renderHistory(s) : nothing}
        ${this.tab === 'applog' ? this.renderAppLog() : nothing}
        ${
          this.tab === 'access'
            ? html`<access-panel
                .appId=${this.appId}
                @changed=${() => void this.loadSummary()}
              ></access-panel>`
            : nothing
        }
      </div>
    `;
  }

  private renderSummary(s: PublicationSummary) {
    const publishing = s.state === 'publishing';
    const tone =
      s.state === 'live' ? 'ok' : s.state === 'failed' ? 'bad' : publishing ? 'busy' : 'idle';
    return html`
      <div class="head">
        <span class="chip ${tone}">${t(`publication.state.${s.state}`)}</span>
        ${
          s.visibility === 'public'
            ? html`<span class="chip warn">${t('publication.visibility.public')}</span>`
            : html`<span class="chip">${t(`publication.visibility.${s.visibility}`)}</span>`
        }
        ${
          s.gateway
            ? html`<span class="chip ${s.gateway.receivingTraffic ? 'ok' : 'idle'}"
                >${t(s.gateway.receivingTraffic ? 'publication.gateway.receiving' : 'publication.gateway.idle')}</span
              >`
            : nothing
        }
        ${
          s.address
            ? html`<a href=${s.address} target="_blank" rel="noopener noreferrer"
                >${icon('external', 14)} ${s.address}</a
              >`
            : nothing
        }
      </div>
      ${publishing ? activityBar(t('publication.state.publishing')) : nothing}
      ${
        s.pinnedCommit
          ? html`<div class="pinned" role="status">
              <span>${t('publication.pinned', { commit: this.short(s.pinnedCommit) })}</span>
              <md-filled-button
                ?disabled=${this.busy || publishing}
                @click=${() => void this.run(() => post(`${this.base}/publication/unpin`), t('publication.started'))}
                >${t('publication.unpin')}</md-filled-button
              >
            </div>`
          : nothing
      }
      ${
        s.pendingChanges > 0
          ? html`<p class="muted">${t('publication.pending_changes', { n: s.pendingChanges })}</p>`
          : nothing
      }
      <div class="toolbar">
        ${
          s.pinnedCommit
            ? nothing
            : html`<md-filled-button
                ?disabled=${this.busy || publishing}
                @click=${() => void this.run(() => post(`${this.base}/publication/deploy`), t('publication.started'))}
                >${t('publication.deploy')}</md-filled-button
              >`
        }
        ${
          s.capabilities.restart
            ? html`<md-outlined-button
                ?disabled=${this.busy || publishing}
                @click=${() => void this.run(() => post(`${this.base}/publication/restart`), t('publication.started'))}
                >${t('publication.restart')}</md-outlined-button
              >`
            : nothing
        }
        ${
          s.capabilities.envs
            ? html`<md-text-button @click=${() => void this.loadDrift()}
                >${t('publication.drift_check')}</md-text-button
              >`
            : nothing
        }
      </div>
      ${this.drift ? this.renderDrift(this.drift) : nothing}
      ${s.latest ? this.renderLatest(s.latest) : nothing}
      ${
        s.active && s.active.id !== s.latest?.id
          ? html`<p class="muted">
              ${t('publication.active')}: ${this.short(s.active.commit)} ·
              ${this.when(s.active.finishedAt)}
            </p>`
          : nothing
      }
    `;
  }

  private renderDrift(d: DriftResult) {
    return d.items.length === 0
      ? html`<p class="muted" role="status">${t('publication.drift_none')}</p>`
      : html`<div class="pub" role="status">
          <strong>${t('publication.drift_title')}</strong>
          <ul>
            ${d.items.map((i) => html`<li><span class="mono">${i.name}</span>: ${t(`publication.drift.${i.kind}`)}</li>`)}
          </ul>
        </div>`;
  }

  private renderLatest(p: PublicationItem) {
    const seen = new Set((p.stages ?? []).map((x) => x.stage));
    const running = p.state === 'queued' || p.state === 'running';
    const failed = p.state === 'failed';
    const flow = p.source === 'restart' ? (['starting', 'live'] as PublicationStage[]) : FLOW;
    return html`
      <h2>${t('publication.latest')}</h2>
      <div class="pub">
        <div class="head">
          <strong>${t(`publication.source.${p.source}`)}</strong>
          ${p.commit ? html`<span class="mono muted">${this.short(p.commit)}</span>` : nothing}
          <span class="muted">${this.when(p.startedAt)}</span>
          ${p.pushedBy ? html`<span class="muted">${t('publication.pushed_by', { name: p.pushedBy })}</span>` : nothing}
        </div>
        ${p.message ? html`<span class="muted">${p.message}</span>` : nothing}
        <ul class="stages" aria-label=${t('publication.tab.history')}>
          ${flow.map((st) => {
            const done =
              seen.has(st) && !(failed && p.failedStage === st) && (st !== p.stage || !running);
            const bad = failed && p.failedStage === st;
            const current = running && p.stage === st;
            return html`<li class=${bad ? 'error' : done ? 'ok' : current ? '' : 'muted'}>
              ${bad ? icon('error', 16) : done ? icon('check', 16) : current ? icon('sync', 16) : icon('history', 16)}
              ${t(`publication.stage.${st}`)}
            </li>`;
          })}
        </ul>
        ${
          failed
            ? html`<div class="warning" role="alert">
                  ${t('publication.failed_at', { stage: t(`publication.stage.${p.failedStage ?? p.stage}`) })}
                </div>
                ${this.renderLog(p.id)}`
            : nothing
        }
      </div>
    `;
  }

  private renderLog(id: string) {
    const l = this.logs[id];
    if (!l) return html`<p class="muted">${t('publication.loading')}</p>`;
    if (l.unavailable) return html`<p class="muted">${t('publication.log_unavailable')}</p>`;
    return html`
      ${l.truncated ? html`<span class="muted">${t('publication.log_truncated')}</span>` : nothing}
      ${l.source === 'stored' ? html`<span class="muted">${t('publication.log_stored')}</span>` : html`<span class="muted">${t('publication.log_live')}</span>`}
      <pre class="log" tabindex="0" aria-label=${t('publication.view_log')}>
${l.text || t('publication.log_empty')}</pre>
      <div class="toolbar">
        <md-text-button @click=${() => void this.copy(l.text)}
          >${t('publication.copy')}</md-text-button
        >
        ${this.copied ? html`<span class="ok" role="status">${t('publication.copied')}</span>` : nothing}
      </div>
    `;
  }

  private renderHistory(s: PublicationSummary) {
    if (this.history.length === 0)
      return html`<p class="muted">${t('publication.history_empty')}</p>`;
    return html`${this.history.map((p) => {
      const tone =
        p.state === 'success'
          ? 'ok'
          : p.state === 'failed'
            ? 'bad'
            : p.state === 'cancelled'
              ? 'idle'
              : 'busy';
      const stateLabel =
        p.state === 'cancelled' ? t('publication.cancelled') : t(`publication.${p.state}`);
      const canBack =
        s.capabilities.pinnedCommit && p.state === 'success' && Boolean(p.commit) && !p.active;
      return html`<div class="pub">
        <div class="head">
          <strong>${t(`publication.source.${p.source}`)}</strong>
          <span class="chip ${tone}">${stateLabel}</span>
          ${p.active ? html`<span class="chip ok">${t('publication.stage.live')}</span>` : nothing}
          ${p.commit ? html`<span class="mono muted">${this.short(p.commit)}</span>` : nothing}
          <span class="muted">${this.when(p.startedAt)}</span>
          ${p.pushedBy ? html`<span class="muted">${t('publication.pushed_by', { name: p.pushedBy })}</span>` : nothing}
        </div>
        ${p.message ? html`<span class="muted">${p.message}</span>` : nothing}
        ${
          p.state === 'failed' && p.failedStage
            ? html`<span class="error"
                >${t('publication.failed_at', { stage: t(`publication.stage.${p.failedStage}`) })}</span
              >`
            : nothing
        }
        <div class="toolbar">
          <md-text-button @click=${() => this.toggleLog(p.id)}
            >${this.openLog === p.id ? t('publication.hide_log') : t('publication.view_log')}</md-text-button
          >
          ${
            canBack
              ? html`<md-text-button ?disabled=${this.busy} @click=${() => (this.rollback = p)}
                  >${t('publication.rollback')}</md-text-button
                >`
              : nothing
          }
        </div>
        ${this.openLog === p.id ? this.renderLog(p.id) : nothing}
        ${this.rollback?.id === p.id ? this.renderRollback(p) : nothing}
      </div>`;
    })}`;
  }

  private renderRollback(p: PublicationItem) {
    return html`<div
      class="warning"
      role="alertdialog"
      aria-label=${t('publication.rollback_title')}
    >
      <strong>${t('publication.rollback_title')}</strong>
      <p>${t('publication.rollback_warning')}</p>
      <div class="toolbar">
        <md-filled-button
          ?disabled=${this.busy}
          @click=${async () => {
            if (
              await this.run(
                () =>
                  post(`${this.base}/publication/rollback`, { publicationId: p.id, confirm: true }),
                t('publication.started'),
              )
            ) {
              this.rollback = null;
              this.setTab('summary');
            }
          }}
          >${t('publication.confirm')}</md-filled-button
        >
        <md-text-button @click=${() => (this.rollback = null)}
          >${t('common.cancel')}</md-text-button
        >
      </div>
    </div>`;
  }

  private renderAppLog() {
    const l = this.appLog;
    return html`
      <p class="muted">${t('publication.applog_hint')}</p>
      <div class="toolbar">
        <md-outlined-button @click=${() => void this.loadAppLog()}
          >${t('publication.refresh')}</md-outlined-button
        >
        ${l && !l.unavailable ? html`<md-text-button @click=${() => void this.copy(l.text)}>${t('publication.copy')}</md-text-button>` : nothing}
        ${this.copied ? html`<span class="ok" role="status">${t('publication.copied')}</span>` : nothing}
      </div>
      ${
        !l
          ? html`<p class="muted">${t('publication.loading')}</p>`
          : l.unavailable
            ? html`<p class="muted">${t('publication.applog_unavailable')}</p>`
            : html`<pre class="log" tabindex="0" aria-label=${t('publication.tab.applog')}>
${l.text || t('publication.log_empty')}</pre>`
      }
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'publication-panel': PublicationPanel;
  }
}
