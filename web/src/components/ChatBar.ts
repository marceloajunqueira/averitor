import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type { Changes, PreviewState, PublicationSimple, SaveResult, WorkspaceUsage } from '../api/types';
import { withBase } from '../base';
import { t } from '../i18n';
import { icon } from './icons';
import { meter, meterStyles } from './meter';
import './LocalEnvPanel';

const POLL_MS = 5000;
// o consumo do ambiente muda sozinho; a leitura é refeita neste intervalo
const USAGE_MS = 5000;
const mb = (b: number) => `${Math.round(b / (1024 * 1024))} MB`;
const POLL_MAX_MS = 10 * 60 * 1000;
// quanto espera a publicação do envio aparecer antes de avisar que ela não começou (o repositório não avisou o Averitor)
const START_MAX_MS = 2 * 60 * 1000;
// quantos commits o resumo do botão de publicar mostra; o resto vira "e mais N"
const COMMITS_SHOWN = 5;

type Phase = 'idle' | 'loading' | 'confirm' | 'saving' | 'restarting' | 'done';

/**
 * Ações do ambiente de um agente de conversa, na barra fina do editor: pré-visualizar, publicar alterações e o estado da
 * publicação. Nada é inserido dentro do iframe do agente.
 */
@customElement('chat-bar')
export class ChatBar extends LitElement {
  static override styles = [
    meterStyles,
    css`
    :host {
      display: flex;
      flex-wrap: wrap;
      justify-content: flex-end;
      align-items: center;
      gap: 0 4px;
      min-width: 0;
    }
    @media (max-width: 599px) {
      md-text-button {
        --md-text-button-container-height: 32px;
        --md-text-button-leading-space: 8px;
        --md-text-button-trailing-space: 8px;
        --md-text-button-with-leading-icon-leading-space: 6px;
        --md-text-button-with-leading-icon-trailing-space: 8px;
        --md-text-button-icon-size: 16px;
      }
    }
    .chip {
      display: inline-flex;
      align-items: center;
      padding: 2px 10px;
      border-radius: 999px;
      font-size: 0.75rem;
      border: 1px solid var(--md-sys-color-outline-variant);
      color: var(--md-sys-color-on-surface-variant);
    }
    .chip.live {
      color: var(--md-sys-color-primary);
      border-color: var(--md-sys-color-primary);
    }
    .chip.failed {
      color: var(--md-sys-color-error);
      border-color: var(--md-sys-color-error);
    }
    .panel {
      position: absolute;
      top: 100%;
      right: 12px;
      z-index: 5;
      width: min(440px, 92vw);
      max-height: 60vh;
      overflow: auto;
      box-sizing: border-box;
      padding: 16px;
      display: grid;
      gap: 12px;
      border-radius: 12px;
      border: 1px solid var(--md-sys-color-outline-variant);
      background: var(--md-sys-color-surface-container-high);
      color: var(--md-sys-color-on-surface);
    }
    .panel h2 {
      margin: 0;
      font-size: 1rem;
      font-weight: 500;
    }
    .panel ul {
      margin: 0;
      padding: 0;
      list-style: none;
      display: grid;
      gap: 4px;
      font-size: 0.85rem;
    }
    .panel li span {
      color: var(--md-sys-color-on-surface-variant);
      margin-left: 8px;
    }
    .panel .commits li {
      overflow: hidden;
      text-overflow: ellipsis;
      white-space: nowrap;
    }
    .panel .muted {
      margin: 0;
      font-size: 0.8rem;
      color: var(--md-sys-color-on-surface-variant);
    }
    .panel details summary {
      cursor: pointer;
      font-size: 0.85rem;
    }
    .panel details ul {
      max-height: 140px;
      overflow: auto;
      margin-top: 6px;
    }
    .panel .row {
      display: flex;
      flex-wrap: wrap;
      justify-content: flex-end;
      gap: 8px;
    }
    .error {
      color: var(--md-sys-color-error);
    }
    .sr {
      position: absolute;
      width: 1px;
      height: 1px;
      overflow: hidden;
      clip: rect(0 0 0 0);
      white-space: nowrap;
    }
    .usage {
      display: inline-flex;
      align-items: flex-start;
      gap: 12px;
      margin-right: 4px;
      padding: 3px 12px;
      border-radius: 999px;
      font-size: 0.75rem;
      background: var(--md-sys-color-surface-container-high);
    }
    .usage .meter {
      gap: 2px;
      min-width: 76px;
    }
    @media (max-width: 599px) {
      .usage {
        gap: 8px;
        padding: 3px 8px;
      }
      .usage .meter {
        min-width: 60px;
      }
    }
  `,
  ];

  @property({ attribute: false }) appId = '';

  /** Intervalo do acompanhamento da publicação (ajustável nos testes). */
  static pollMs = POLL_MS;
  /** Espera pela publicação do envio antes do aviso de que ela não começou (ajustável nos testes). */
  static startMaxMs = START_MAX_MS;

  @state() private phase: Phase = 'idle';
  @state() private changes: Changes | null = null;
  @state() private message = '';
  @state() private messageKind: 'ok' | 'error' | 'conflict' = 'ok';
  @state() private pub: PublicationSimple | null = null;
  @state() private notice = '';
  @state() private copied = false;
  @state() private envOpen = false;
  /** A publicação do envio ainda não apareceu depois de START_MAX_MS. */
  @state() private stalled = false;
  @state() private usage: WorkspaceUsage | null = null;
  private pollTimer: number | undefined;
  private usageTimer: number | undefined;
  private pollUntil = 0;
  /**
   * Enquanto espera a publicação aberta pelo envio: o id da publicação mais recente antes dele. A anterior (já no ar ou
   * com falha) não pode ser mostrada como resultado do envio.
   */
  private awaiting: { before: string | undefined; stallAt: number } | null = null;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.loadInitial();
    void this.loadUsage();
    this.usageTimer = window.setInterval(() => void this.loadUsage(), USAGE_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.pollTimer);
    window.clearInterval(this.usageTimer);
    super.disconnectedCallback();
  }

  private async loadUsage(): Promise<void> {
    if (document.hidden) return;
    try {
      this.usage = await get<WorkspaceUsage>(`${this.base}/usage`);
    } catch {
      /* sem leitura: o balão some e o resto da barra segue funcionando */
    }
  }

  /** Balão com a memória e o disco do ambiente, no mesmo formato de medidor da tela de Operações. */
  private renderUsage() {
    const u = this.usage;
    if (!u) return nothing;
    const live = u.state === 'running'; // a memória só existe com o ambiente ligado; o disco fica
    const mem = live ? mb(u.memBytes) : '—';
    const memText = u.memLimitBytes > 0 ? `${mem} / ${mb(u.memLimitBytes)}` : mem;
    const diskText = u.diskLimitBytes > 0 ? `${mb(u.diskBytes)} / ${mb(u.diskLimitBytes)}` : mb(u.diskBytes);
    return html`<div class="usage" role="group" aria-label=${t('chat.usage')}>
      ${meter({
        ico: 'memory',
        label: t('operations.ws.mem'),
        text: memText,
        fraction: live && u.memLimitBytes > 0 ? u.memBytes / u.memLimitBytes : 0,
      })}
      ${meter({
        ico: 'disk',
        label: t('operations.ws.disk'),
        text: diskText,
        fraction: u.diskLimitBytes > 0 ? u.diskBytes / u.diskLimitBytes : 0,
        title: u.diskMeasuredAt ? t('operations.ws.disk_title', { when: new Date(u.diskMeasuredAt).toLocaleString() }) : '',
      })}
    </div>`;
  }

  private get base(): string {
    return `/api/v1/my/apps/${this.appId}`;
  }

  /** Uma vez, quando o ambiente fica pronto: o aviso do agente e o estado da publicação. */
  private async loadInitial(): Promise<void> {
    try {
      this.notice = (await get<Changes>(`${this.base}/changes`)).notice;
    } catch {
      /* sem aviso: a barra segue funcionando */
    }
    await this.refreshPublication();
  }

  private async fetchPublication(): Promise<PublicationSimple | null> {
    try {
      return await get<PublicationSimple>(`${this.base}/publication`);
    } catch {
      return null; // 404: o app ainda não foi publicado
    }
  }

  private async refreshPublication(): Promise<void> {
    const p = await this.fetchPublication();
    const w = this.awaiting;
    if (!w) {
      this.pub = p;
      return;
    }
    if (p?.id && p.id !== w.before) {
      this.awaiting = null;
      this.stalled = false;
      this.pub = p;
      return;
    }
    this.pub = { state: 'queued' };
    if (Date.now() > w.stallAt) this.stalled = true;
  }

  private watchPublication(before: string | undefined): void {
    window.clearInterval(this.pollTimer);
    this.awaiting = { before, stallAt: Date.now() + ChatBar.startMaxMs };
    this.stalled = false;
    this.pub = { state: 'queued' };
    this.pollUntil = Date.now() + POLL_MAX_MS;
    this.pollTimer = window.setInterval(() => {
      void this.refreshPublication().then(() => {
        const done = !this.awaiting && (this.pub?.state === 'live' || this.pub?.state === 'failed');
        if (done || Date.now() > this.pollUntil) window.clearInterval(this.pollTimer);
      });
    }, ChatBar.pollMs);
  }

  private viewApp(): void {
    window.open(withBase(`/preview/${this.appId}`), '_blank', 'noopener,noreferrer');
  }

  /** Reinicia o app da prévia para que ele releia as variáveis (o app só as lê ao iniciar). */
  private async restartApp(): Promise<void> {
    this.phase = 'restarting';
    this.message = '';
    try {
      const res = await post<PreviewState>(`${this.base}/preview/restart`);
      if (res.state === 'unconfigured') this.finish(t('chat.restart.unconfigured'), 'error');
      else if (res.state === 'failed') this.finish(t('chat.restart.failed'), 'error');
      else this.finish(t('chat.restart.done'), 'ok');
    } catch (e) {
      this.finish(errorMessage(e), 'error');
    }
  }

  private async startSave(): Promise<void> {
    this.phase = 'loading';
    this.message = '';
    try {
      this.changes = await get<Changes>(`${this.base}/changes`);
    } catch (e) {
      this.finish(errorMessage(e), 'error');
      return;
    }
    if (this.changes.count === 0 && this.changes.ahead === 0)
      this.finish(t('chat.save.nothing'), 'ok');
    else this.phase = 'confirm';
  }

  private async confirmSave(): Promise<void> {
    this.phase = 'saving';
    const before = (await this.fetchPublication())?.id;
    try {
      const res = await post<SaveResult>(`${this.base}/save`);
      if (res.result === 'pushed') {
        this.finish(t('chat.save.pushed'), 'ok');
        this.watchPublication(before);
      } else this.finish(t('chat.save.nothing'), 'ok');
    } catch (e) {
      if (e instanceof ApiError && e.code === 'repo.conflict')
        this.finish(t('chat.save.conflict'), 'conflict');
      else if (e instanceof ApiError && e.code === 'repo.unreachable')
        this.finish(t('chat.save.unreachable'), 'error');
      else this.finish(errorMessage(e), 'error');
    }
  }

  private finish(message: string, kind: 'ok' | 'error' | 'conflict'): void {
    this.message = message;
    this.messageKind = kind;
    this.phase = 'done';
  }

  private close(): void {
    this.phase = 'idle';
    this.message = '';
    this.copied = false;
  }

  private async copyPrompt(): Promise<void> {
    try {
      await navigator.clipboard.writeText(t('chat.conflict_prompt'));
      this.copied = true;
    } catch {
      this.copied = false;
    }
  }

  private onKey(e: KeyboardEvent): void {
    if (e.key === 'Escape') this.close();
  }

  /** Resumo curto do que será enviado: os commits da IA (até COMMITS_SHOWN) e, se houver, o commit das alterações soltas. */
  private renderCommits() {
    const ch = this.changes;
    if (!ch) return nothing;
    const subjects = ch.commits ?? [];
    const total = Math.max(ch.ahead, subjects.length) + (ch.loose ? 1 : 0);
    if (total === 0) return nothing;
    const shown = subjects.slice(0, COMMITS_SHOWN);
    const hidden = total - shown.length - (ch.loose ? 1 : 0);
    return html`<div>
      <p>${t('chat.save.commits', { n: total })}</p>
      <ul class="commits">
        ${ch.loose ? html`<li title=${t('chat.save.loose')}>${t('chat.save.loose')}</li>` : nothing}
        ${shown.map((s) => html`<li title=${s}>${s}</li>`)}
      </ul>
      ${hidden > 0 ? html`<p class="muted">${t('chat.save.commits_more', { n: hidden })}</p>` : nothing}
    </div>`;
  }

  private renderPanel() {
    if (this.phase === 'idle' && !this.notice) return nothing;
    const files = this.changes?.files ?? [];
    return html`<div
      class="panel"
      role="dialog"
      aria-label=${t('chat.save.title')}
      @keydown=${(e: KeyboardEvent) => this.onKey(e)}
    >
      ${
        this.notice && this.phase === 'idle'
          ? html`<p role="status">${t(`agent.notice.${this.notice}`)}</p>
              <div class="row">
                <md-text-button @click=${() => (this.notice = '')}
                  >${t('chat.notice.dismiss')}</md-text-button
                >
              </div>`
          : nothing
      }
      ${
        this.phase === 'loading' || this.phase === 'saving'
          ? html`<p role="status">${t('chat.save.saving')}</p>`
          : nothing
      }
      ${
        this.phase === 'restarting'
          ? html`<p role="status">${t('chat.restart.restarting')}</p>`
          : nothing
      }
      ${
        this.phase === 'confirm'
          ? html`<h2>${t('chat.save.title')}</h2>
              ${this.renderCommits()}
              <details>
                <summary>${t('chat.save.files', { n: this.changes?.count ?? 0 })}</summary>
                <ul>
                  ${files.map(
                    (f) =>
                      html`<li>${f.path}<span>${t(`chat.save.status.${f.status}`)}</span></li>`,
                  )}
                </ul>
              </details>
              <div class="row">
                <md-text-button @click=${() => this.close()}>${t('common.cancel')}</md-text-button>
                <md-filled-button @click=${() => void this.confirmSave()}
                  >${t('chat.save.confirm')}</md-filled-button
                >
              </div>`
          : nothing
      }
      ${
        this.phase === 'done'
          ? html`<p
                role=${this.messageKind === 'ok' ? 'status' : 'alert'}
                class=${this.messageKind === 'ok' ? '' : 'error'}
              >
                ${this.message}
              </p>
              <div class="row">
                ${
                  this.messageKind === 'conflict'
                    ? html`<md-outlined-button @click=${() => void this.copyPrompt()}
                        >${this.copied ? t('chat.save.copied') : t('chat.save.copy_prompt')}</md-outlined-button
                      >`
                    : nothing
                }
                <md-text-button @click=${() => this.close()}>${t('chat.close')}</md-text-button>
              </div>`
          : nothing
      }
    </div>`;
  }

  override render() {
    const busy = this.phase === 'loading' || this.phase === 'saving' || this.phase === 'restarting';
    return html`
      ${this.renderUsage()}
      <md-text-button @click=${() => this.viewApp()}
        ><span slot="icon">${icon('preview', 18)}</span>${t('chat.view_app')}</md-text-button
      >
      <md-text-button ?disabled=${busy} @click=${() => void this.restartApp()}
        ><span slot="icon">${icon('sync', 18)}</span>${t('chat.restart')}</md-text-button
      >
      <md-text-button ?disabled=${busy} @click=${() => void this.startSave()}
        ><span slot="icon">${icon('publish', 18)}</span>${t('chat.save')}</md-text-button
      >
      <md-text-button @click=${() => (this.envOpen = !this.envOpen)}
        ><span slot="icon">${icon('key', 18)}</span>${t('chat.env')}</md-text-button
      >
      ${
        this.stalled
          ? html`<span class="chip failed" role="status" title=${t('chat.pub.stalled_hint')}
              >${t('chat.pub.label', { state: t('chat.pub.stalled') })}</span
            >`
          : this.pub
            ? html`<span class="chip ${this.pub.state}" role="status"
                >${t('chat.pub.label', { state: t(`chat.pub.${this.pub.state}`) })}</span
              >`
            : nothing
      }
      ${this.renderPanel()}
      ${
        this.envOpen
          ? html`<local-env-panel
              .appId=${this.appId}
              @close=${() => (this.envOpen = false)}
            ></local-env-panel>`
          : nothing
      }
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'chat-bar': ChatBar;
  }
}
