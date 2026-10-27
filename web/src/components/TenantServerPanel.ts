import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import { hostsApi, type HostView } from '../api/hosts';
import { centralApi, type MisplacedApp, type MovePreview, type TenantMove } from '../central/api';
import { t } from '../i18n';
import { meter, meterStyles } from './meter';
import { dialog, pageStyles, selectField, tableStyles, textField } from './ui';

const ACTIVE = ['queued', 'stopping', 'copying'];
const POLL_MS = 2000;

const size = (b: number): string => {
  if (b >= 1024 ** 3) return `${(b / 1024 ** 3).toLocaleString(undefined, { maximumFractionDigits: 1 })} GB`;
  return `${(b / 1024 ** 2).toLocaleString(undefined, { maximumFractionDigits: 0 })} MB`;
};

type Action = 'move' | 'reassign' | null;

/** Servidor de ambientes do tenant na central: onde ele está, mover o tenant inteiro e acompanhar a movimentação (spec 006). */
@customElement('tenant-server-panel')
export class TenantServerPanel extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    meterStyles,
    css`
      dl {
        display: grid;
        grid-template-columns: max-content 1fr;
        gap: 4px 16px;
        margin: 0 0 8px;
      }
      dt {
        color: var(--md-sys-color-on-surface-variant);
      }
      dd {
        margin: 0;
      }
      .status {
        display: grid;
        gap: 8px;
        margin: 12px 0;
      }
    `,
  ];

  @property() tenantId = '';
  @property() slug = '';
  @property() tenantState = '';
  @property() hostId = '';
  @property() hostName = '';
  @property({ attribute: false }) move?: TenantMove;
  @property({ attribute: false }) misplaced: MisplacedApp[] = [];

  @state() private hosts: HostView[] = [];
  @state() private live?: TenantMove;
  @state() private action: Action = null;
  @state() private to = '';
  @state() private preview?: MovePreview;
  @state() private text = '';
  @state() private busy = false;
  @state() private error = '';
  private timer?: ReturnType<typeof setInterval>;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.loadHosts();
  }

  override disconnectedCallback(): void {
    super.disconnectedCallback();
    this.stopPolling();
  }

  protected override willUpdate(changed: Map<string, unknown>): void {
    if (changed.has('move')) this.live = this.move;
  }

  protected override updated(changed: Map<string, unknown>): void {
    if (changed.has('move') || changed.has('live') || changed.has('hostId')) {
      if (this.live && ACTIVE.includes(this.live.state)) this.startPolling();
      else this.stopPolling();
    }
  }

  private startPolling(): void {
    if (this.timer) return;
    this.timer = setInterval(() => void this.poll(), POLL_MS);
  }

  private stopPolling(): void {
    if (this.timer) clearInterval(this.timer);
    this.timer = undefined;
  }

  private async poll(): Promise<void> {
    try {
      const was = this.live?.state;
      this.live = await centralApi.moveStatus(this.tenantId);
      if (was && was !== this.live.state && !ACTIVE.includes(this.live.state)) this.changed();
    } catch {
      /* a próxima leitura tenta de novo */
    }
  }

  private changed(): void {
    this.dispatchEvent(new CustomEvent('changed', { bubbles: true, composed: true }));
  }

  private async loadHosts(): Promise<void> {
    try {
      this.hosts = (await hostsApi.list()).hosts ?? [];
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private name(id: string): string {
    const h = this.hosts.find((x) => x.id === id);
    return h ? (h.kind === 'local' ? t('hosts.local') : h.name) : id;
  }

  private current(): HostView | undefined {
    return this.hosts.find((x) => x.id === this.hostId);
  }

  private destinations(): HostView[] {
    return this.hosts.filter((h) => h.id !== this.hostId && h.state === 'available');
  }

  private close = (): void => {
    this.action = null;
    this.to = '';
    this.preview = undefined;
    this.text = '';
    this.error = '';
  };

  private async pick(id: string): Promise<void> {
    this.to = id;
    this.preview = undefined;
    if (!id) return;
    try {
      this.preview = await centralApi.movePreview(this.tenantId, id);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async run(fn: () => Promise<unknown>): Promise<void> {
    this.busy = true;
    try {
      await fn();
      this.error = '';
      this.close();
      this.changed();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private async start(): Promise<void> {
    await this.run(async () => {
      this.live = await centralApi.startMove(this.tenantId, this.to);
    });
  }

  private canMove(): boolean {
    const idle = !this.live || !(ACTIVE.includes(this.live.state) || this.live.state === 'awaiting_cleanup');
    return idle && ['active', 'suspended'].includes(this.tenantState) && this.destinations().length > 0;
  }

  private renderMove(m: TenantMove) {
    const fraction = m.bytesTotal > 0 ? m.bytesCopied / m.bytesTotal : m.appsTotal === 0 ? 1 : 0;
    return html`<div class="status" role="status">
      <strong>${t(`central.server.state.${m.state}`, { n: m.position ?? 0 })}</strong>
      ${m.state === 'copying' || m.state === 'stopping'
        ? meter({
            label: t('central.server.progress'),
            text: t('central.server.progress_text', { done: size(m.bytesCopied), total: size(m.bytesTotal), apps: m.appsDone, all: m.appsTotal }),
            fraction,
          })
        : nothing}
      ${m.error && m.state === 'failed' ? html`<p class="error">${t('central.server.failed', { reason: m.error })}</p>` : nothing}
      ${m.apps.length > 0 && ACTIVE.includes(m.state)
        ? html`<ul>${m.apps.map((a) => html`<li>${a.appName || a.appId}: ${t(`central.server.app.${a.state}`)}</li>`)}</ul>`
        : nothing}
    </div>`;
  }

  private renderDialog() {
    const cancel = html`<md-text-button @click=${this.close}>${t('central.cancel')}</md-text-button>`;
    const dests = this.destinations();
    const pick = selectField(
      t('central.server.to'),
      this.to,
      [['', t('central.server.choose')], ...dests.map((h): [string, string] => [h.id, this.name(h.id)])],
      (v) => void this.pick(v),
    );
    const err = this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing;
    if (this.action === 'move') {
      const pv = this.preview;
      return dialog(
        t('central.server.move_title'),
        html`<p class="hint">${t('central.server.move_hint')}</p>
          ${pick}${err}
          ${pv
            ? html`<dl>
                  <dt>${t('central.server.apps')}</dt><dd>${t('central.server.apps_text', { n: pv.apps, running: pv.running })}</dd>
                  <dt>${t('central.server.size')}</dt><dd>${t('central.server.size_text', { data: size(pv.dataBytes), backups: size(pv.backupBytes) })}</dd>
                  <dt>${t('central.server.free')}</dt><dd>${size(pv.destFreeBytes)}</dd>
                  <dt>${t('central.server.queue')}</dt><dd>${pv.position === 1 ? t('central.server.starts_now') : t('central.server.position', { n: pv.position })}</dd>
                </dl>
                ${pv.misplaced.length > 0
                  ? html`<p class="warning" role="status">${t('central.server.misplaced_move', { n: pv.misplaced.length })}</p>`
                  : nothing}
                ${pv.ok ? nothing : html`<p class="error" role="alert">${t(`central.server.reason.${pv.reason ?? 'other'}`)}</p>`}`
            : nothing}`,
        html`${cancel}<md-filled-button ?disabled=${this.busy || !this.preview?.ok} @click=${() => void this.start()}
          >${t('central.server.move_confirm')}</md-filled-button
        >`,
        this.close,
      );
    }
    if (this.action === 'reassign') {
      return dialog(
        t('central.server.reassign_title'),
        html`<p class="hint">${t('central.server.reassign_hint')}</p>
          ${selectField(t('central.server.to'), this.to, [['', t('central.server.choose')], ...dests.map((h): [string, string] => [h.id, this.name(h.id)])], (v) => (this.to = v))}
          ${textField(t('central.tenant.confirm_slug', { slug: this.slug }), this.text, (v) => (this.text = v), { required: true })}${err}`,
        html`${cancel}<md-filled-button
          ?disabled=${this.busy || !this.to || this.text !== this.slug}
          @click=${() => void this.run(() => centralApi.reassignServer(this.tenantId, this.to, this.text))}
          >${t('central.server.reassign')}</md-filled-button
        >`,
        this.close,
      );
    }
    return nothing;
  }

  override render() {
    const m = this.live;
    const cur = this.current();
    const lost = cur?.state === 'lost';
    return html`<div class="card">
      <header>
        <h2 class="grow">${t('central.server.title')}</h2>
        ${cur ? html`<span class="chip ${cur.state === 'available' ? '' : 'warn'}">${t(`hosts.state.${cur.state}`)}</span>` : nothing}
      </header>
      <dl>
        <dt>${t('central.server.current')}</dt>
        <dd>${this.hostId === 'local' ? t('hosts.local') : this.hostName || this.name(this.hostId)}</dd>
      </dl>
      ${!this.action && this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.misplaced.length > 0
        ? html`<p class="warning" role="status">${t('central.server.misplaced', { n: this.misplaced.length })}</p>`
        : nothing}
      ${m && m.state !== 'done' && m.state !== 'canceled' ? this.renderMove(m) : nothing}
      <div class="toolbar">
        ${this.canMove()
          ? html`<md-outlined-button @click=${() => ((this.action = 'move'), void this.loadHosts())}>${t('central.server.move')}</md-outlined-button>`
          : nothing}
        ${m && ACTIVE.includes(m.state)
          ? html`<md-outlined-button ?disabled=${this.busy} @click=${() => void this.run(() => centralApi.cancelMove(this.tenantId))}>${t('central.server.cancel')}</md-outlined-button>`
          : nothing}
        ${m?.state === 'awaiting_cleanup'
          ? html`<md-filled-button ?disabled=${this.busy} @click=${() => void this.run(() => centralApi.confirmMoveCleanup(this.tenantId))}>${t('central.server.cleanup')}</md-filled-button>`
          : nothing}
        ${lost && this.destinations().length > 0
          ? html`<md-outlined-button @click=${() => (this.action = 'reassign')}>${t('central.server.reassign')}</md-outlined-button>`
          : nothing}
      </div>
      ${m?.state === 'awaiting_cleanup' ? html`<p class="hint">${t('central.server.cleanup_hint')}</p>` : nothing}
      ${this.renderDialog()}
    </div>`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'tenant-server-panel': TenantServerPanel;
  }
}
