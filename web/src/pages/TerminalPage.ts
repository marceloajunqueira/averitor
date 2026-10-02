import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import xtermCss from '@xterm/xterm/css/xterm.css?inline';
import { LitElement, css, html, unsafeCSS } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type { OpenResult, StartStatus } from '../api/types';
import { fetchAppName, fullPageStyles, goBack, pageHeader } from '../components/full-page';
import { withBase } from '../base';
import { t } from '../i18n';
import { navigate } from '../router';

/** Terminal do ambiente por WebSocket (xterm.js). Não usa o bloqueio do editor e conta como janela para o TTL. */
@customElement('terminal-page')
export class TerminalPage extends LitElement {
  static override styles = [
    unsafeCSS(xtermCss),
    fullPageStyles,
    css`
      :host {
        background: #000;
      }
      .body {
        background: #000;
      }
      #term {
        height: 100%;
        padding: 8px;
        box-sizing: border-box;
      }
      .notice {
        display: grid;
        place-items: center;
        height: 100%;
        color: var(--md-sys-color-on-surface-variant);
        background: var(--md-sys-color-surface);
        text-align: center;
        padding: 24px;
      }
    `,
  ];

  @property({ attribute: false }) params: Record<string, string> = {};
  @state() private message = '';
  @state() private connecting = true;
  @state() private position = 0;
  @state() private appName = '';
  private cancelled = false;
  private term: Terminal | undefined;
  private socket: WebSocket | undefined;
  private observer: ResizeObserver | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void fetchAppName(this.params.id ?? '').then((n) => (this.appName = n));
    void this.start();
  }

  override disconnectedCallback(): void {
    this.cancelled = true;
    this.observer?.disconnect();
    this.socket?.close();
    this.term?.dispose();
    super.disconnectedCallback();
  }

  private back(): void {
    goBack(() => navigate('/'));
  }

  private async start(): Promise<void> {
    let open: OpenResult;
    try {
      open = await post<OpenResult>(`/api/v1/my/apps/${this.params.id}/terminal`);
    } catch (e) {
      this.message = errorMessage(e);
      this.connecting = false;
      return;
    }
    if (open.started && !(await this.waitForStart(open))) return;
    this.position = 0;
    this.connecting = false;
    await this.updateComplete;
    const host = this.renderRoot.querySelector<HTMLElement>('#term');
    if (!host) return;
    const term = new Terminal({
      cursorBlink: true,
      fontSize: 14,
      theme: { background: '#000000' },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    fit.fit();
    this.term = term;

    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(
      `${proto}//${location.host}${withBase(open.url)}?window=${encodeURIComponent(open.windowId)}`,
    );
    ws.binaryType = 'arraybuffer';
    this.socket = ws;
    const enc = new TextEncoder();
    const sendSize = () => {
      if (ws.readyState === WebSocket.OPEN)
        ws.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows }));
    };
    ws.onopen = sendSize;
    ws.onmessage = (ev) => term.write(new Uint8Array(ev.data as ArrayBuffer));
    ws.onclose = () => term.write(`\r\n${t('terminal.closed')}\r\n`);
    term.onData((d) => {
      if (ws.readyState === WebSocket.OPEN) ws.send(enc.encode(d));
    });
    this.observer = new ResizeObserver(() => {
      fit.fit();
      sendSize();
    });
    this.observer.observe(host);
    term.focus();
  }

  /** Espera a vez na fila e a ligação; mantém a janela viva (o terminal só envia sinal depois de conectar). */
  private async waitForStart(open: OpenResult): Promise<boolean> {
    const name = open.url.split('/').filter(Boolean)[1] ?? '';
    const beat = window.setInterval(() => {
      void post(`/w/${encodeURIComponent(name)}/_heartbeat`, {
        windowId: open.windowId,
        active: false,
      }).catch(() => undefined);
    }, 15000);
    try {
      while (!this.cancelled) {
        try {
          const st = await get<StartStatus>(`/api/v1/my/apps/${this.params.id}/status`);
          if (st.state === 'running') return true;
          this.position = st.state === 'queued' ? (st.position ?? 0) : 0;
        } catch (e) {
          if (!(e instanceof ApiError && e.status === 0)) {
            this.message = errorMessage(e);
            this.connecting = false;
            return false;
          }
        }
        await new Promise((r) => setTimeout(r, 2000));
      }
      return false;
    } finally {
      window.clearInterval(beat);
    }
  }

  private renderBody() {
    if (this.connecting && this.position > 0)
      return html`<div class="notice" role="status">
        ${t('editor.queued', { position: this.position })}
      </div>`;
    if (this.connecting) return html`<div class="notice">${t('terminal.opening')}</div>`;
    if (this.message) {
      return html`<div class="notice">
        <div>
          <p role="alert">${this.message}</p>
          <md-text-button @click=${() => this.back()}>${t('editor.back')}</md-text-button>
        </div>
      </div>`;
    }
    return html`<div id="term" role="application" aria-label=${t('terminal.title')}></div>`;
  }

  override render() {
    return html`${pageHeader(this.appName, t('terminal.title'), () => this.back())}
      <div class="body">${this.renderBody()}</div>`;
  }
}
