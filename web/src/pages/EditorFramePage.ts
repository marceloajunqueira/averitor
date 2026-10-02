import { LitElement, css, html } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type { OpenResult, StartStatus } from '../api/types';
import { withBase } from '../base';
import { t } from '../i18n';
import { fetchAppName, fullPageStyles, goBack, pageHeader } from '../components/full-page';
import { navigate, registerRoute } from '../router';

const HEARTBEAT_MS = 15000;
const READY_POLL_MS = 2000;
const READY_TIMEOUT_MS = 120000;

type Phase = 'opening' | 'queued' | 'waiting' | 'ready' | 'closed' | 'error';

/**
 * Moldura do editor: abre o ambiente, espera ficar pronto, mostra o editor em um iframe do mesmo endereço
 * e envia o heartbeat de 15 s (com o sinal de atividade da pessoa) para o TTL e o bloqueio.
 */
@customElement('editor-frame-page')
export class EditorFramePage extends LitElement {
  static override styles = [
    fullPageStyles,
    css`
      iframe {
        display: block;
        width: 100%;
        height: 100%;
        border: 0;
        background: var(--md-sys-color-surface);
      }
      .notice {
        display: grid;
        place-items: center;
        height: 100%;
        text-align: center;
        padding: 24px;
        color: var(--md-sys-color-on-surface-variant);
      }
      .notice.error {
        color: var(--md-sys-color-error);
      }
      .notice > div {
        display: grid;
        gap: 16px;
        max-width: 480px;
      }
    `,
  ];

  @property({ attribute: false }) params: Record<string, string> = {};

  @state() private phase: Phase = 'opening';
  @state() private message = '';
  @state() private src = '';
  @state() private position = 0;
  @state() private appName = '';
  private open: OpenResult | null = null;
  private active = false;
  private timer: number | undefined;
  private unbind: (() => void) | undefined;
  private cancelled = false;

  private readonly onPageHide = () => this.sendClose();

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener('pagehide', this.onPageHide);
    void fetchAppName(this.params.id ?? '').then((n) => (this.appName = n));
    void this.start();
  }

  override disconnectedCallback(): void {
    this.cancelled = true;
    window.removeEventListener('pagehide', this.onPageHide);
    window.clearInterval(this.timer);
    this.unbind?.();
    this.sendClose();
    super.disconnectedCallback();
  }

  private async start(): Promise<void> {
    const id = this.params.id;
    try {
      const res = await post<OpenResult>(`/api/v1/my/apps/${id}/open`);
      this.open = { ...res, url: withBase(res.url) };
    } catch (e) {
      this.fail(e);
      return;
    }
    // o heartbeat começa já: a vez na fila pode demorar mais que o prazo da janela sem sinal
    this.timer = window.setInterval(() => void this.heartbeat(), HEARTBEAT_MS);
    if (this.open.started && !(await this.waitForStart(id))) return;
    this.phase = 'waiting';
    const base = this.open.url;
    const deadline = Date.now() + READY_TIMEOUT_MS;
    while (!this.cancelled && Date.now() < deadline) {
      try {
        await get(`${base}healthz`);
        break;
      } catch {
        await new Promise((r) => setTimeout(r, READY_POLL_MS));
      }
    }
    if (this.cancelled) return;
    if (Date.now() >= deadline) {
      window.clearInterval(this.timer);
      this.phase = 'error';
      this.message = t('editor.timeout');
      return;
    }
    const name = base.split('/').filter(Boolean)[1] ?? '';
    this.src = `${base}?folder=/home/coder/${encodeURIComponent(name)}&lang=pt-br`;
    this.phase = 'ready';
    await this.updateComplete;
    this.trackActivity();
  }

  /** Espera a vez na fila e a ligação do ambiente; falso se falhou (a mensagem já foi mostrada) ou a pessoa saiu. */
  private async waitForStart(id: string): Promise<boolean> {
    this.phase = 'waiting';
    while (!this.cancelled) {
      try {
        const st = await get<StartStatus>(`/api/v1/my/apps/${id}/status`);
        if (st.state === 'running') return true;
        this.position = st.position ?? 0;
        this.phase = st.state === 'queued' ? 'queued' : 'waiting';
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 0)) {
          this.fail(e);
          return false;
        }
      }
      await new Promise((r) => setTimeout(r, READY_POLL_MS));
    }
    return false;
  }

  /** Atividade da pessoa dentro do editor (mesmo endereço, então o iframe é acessível). */
  private trackActivity(): void {
    const frame = this.renderRoot.querySelector('iframe');
    const mark = () => {
      this.active = true;
    };
    const events = ['mousemove', 'keydown', 'mousedown', 'wheel', 'touchstart'];
    const attach = () => {
      const win = frame?.contentWindow;
      if (!win) return;
      try {
        events.forEach((ev) => win.addEventListener(ev, mark, { passive: true }));
      } catch {
        /* sem acesso ao iframe: o proxy ainda registra atividade pelas requisições */
      }
    };
    frame?.addEventListener('load', attach);
    attach();
    this.unbind = () => frame?.removeEventListener('load', attach);
  }

  private async heartbeat(): Promise<void> {
    if (!this.open) return;
    const active = this.active;
    this.active = false;
    try {
      const st = await post<{ open: boolean; reason?: string }>(`${this.open.url}_heartbeat`, {
        windowId: this.open.windowId,
        active,
      });
      if (!st.open && this.phase === 'ready') this.closed(st.reason ?? 'closed');
    } catch (e) {
      if (
        this.phase === 'ready' &&
        e instanceof ApiError &&
        (e.status === 404 || e.status === 409 || e.status === 503)
      )
        this.closed(e.status === 503 ? 'stopped' : 'closed');
    }
  }

  private closed(reason: string): void {
    window.clearInterval(this.timer);
    this.src = '';
    this.phase = 'closed';
    this.message = t(`editor.closed.${reason}`);
    this.open = null;
  }

  private sendClose(): void {
    if (!this.open) return;
    const blob = new Blob([JSON.stringify({ windowId: this.open.windowId })], {
      type: 'application/json',
    });
    navigator.sendBeacon(`${this.open.url}_close`, blob);
    this.open = null;
  }

  private fail(e: unknown): void {
    window.clearInterval(this.timer);
    this.phase = 'error';
    if (e instanceof ApiError && e.code === 'workspace.in_use') {
      this.message = t('error.workspace.in_use_by', { name: String(e.params.user ?? '') });
    } else {
      this.message = errorMessage(e);
    }
  }

  private back(): void {
    goBack(() => navigate('/'));
  }

  private renderBody() {
    switch (this.phase) {
      case 'opening':
        return html`<div class="notice">${t('editor.opening')}</div>`;
      case 'queued':
        return html`<div class="notice" role="status">
          ${t('editor.queued', { position: this.position })}
        </div>`;
      case 'waiting':
        return html`<div class="notice">${t('editor.waiting')}</div>`;
      case 'ready':
        return html`<iframe
          src=${this.src}
          title=${t('editor.title')}
          allow="clipboard-read; clipboard-write"
        ></iframe>`;
      default:
        return html`<div class="notice ${this.phase === 'error' ? 'error' : ''}">
          <div>
            <span role="alert">${this.message}</span>
            <md-text-button @click=${() => this.back()}>${t('editor.back')}</md-text-button>
          </div>
        </div>`;
    }
  }

  override render() {
    return html`${pageHeader(this.appName, t('editor.title'), () => this.back())}
      <div class="body">${this.renderBody()}</div>`;
  }
}

registerRoute({ pattern: '/open/:id', tag: 'editor-frame-page' });
