import { LitElement, css, html } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type { OpenResult, StartStatus } from '../api/types';
import { withBase } from '../base';
import '../components/ChatBar';
import { currentLocale, t } from '../i18n';
import { fetchAppName, fullPageStyles, pageHeader } from '../components/full-page';
import { activityBar } from '../components/ui';
import { cameFrom, navigate, registerRoute } from '../router';

const HEARTBEAT_MS = 15000;
const READY_POLL_MS = 2000;
const READY_TIMEOUT_MS = 120000;
// a ligação inteira (ambiente, repositório e agente) passou disso: o ambiente é dado como sem resposta
const START_TIMEOUT_MS = 300000;
// depois disso a tela avisa que está demorando mais que o normal
const SLOW_START_MS = 90000;
const STEPS = ['container', 'repo', 'agent'] as const;
type Step = (typeof STEPS)[number];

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
      .notice md-linear-progress {
        width: min(360px, 80vw);
        justify-self: center;
      }
      .steps {
        list-style: none;
        margin: 0;
        padding: 0;
        display: grid;
        gap: 6px;
        justify-self: center;
        text-align: left;
      }
      .steps li {
        display: flex;
        align-items: center;
        gap: 8px;
        color: var(--md-sys-color-outline);
      }
      .steps li.done {
        color: var(--md-sys-color-on-surface-variant);
      }
      .steps li.current {
        color: var(--md-sys-color-on-surface);
        font-weight: 500;
      }
      .steps .mark {
        width: 1.2em;
        text-align: center;
      }
      .small {
        font-size: 0.85rem;
      }
    `,
  ];

  @property({ attribute: false }) params: Record<string, string> = {};

  @state() private phase: Phase = 'opening';
  @state() private message = '';
  @state() private src = '';
  @state() private position = 0;
  @state() private appName = '';
  @state() private now = Date.now();
  @state() private ui: 'ide' | 'chat' = 'ide';
  @state() private retryable = false;
  @state() private step: Step = 'container';
  @state() private deps = '';
  private stepSince = 0;
  private waitingSince = 0;
  private ticker: number | undefined;
  private open: OpenResult | null = null;
  private active = false;
  private timer: number | undefined;
  private unbind: (() => void) | undefined;
  private cancelled = false;
  // sem janela no servidor de propósito (a aba ficou em segundo plano e a janela fechou por inatividade): volta ao ficar visível
  private dormant = false;
  private reopening = false;

  private readonly onPageHide = () => this.sendClose();
  private readonly onWake = () => {
    if (document.visibilityState === 'hidden' || this.phase !== 'ready') return;
    if (this.open) void this.heartbeat();
    else {
      this.dormant = false;
      void this.reopen();
    }
  };
  private readonly onPageShow = (e: PageTransitionEvent) => {
    if (e.persisted) this.onWake();
  };

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener('pagehide', this.onPageHide);
    window.addEventListener('pageshow', this.onPageShow);
    window.addEventListener('online', this.onWake);
    document.addEventListener('visibilitychange', this.onWake);
    void fetchAppName(this.params.id ?? '').then((n) => (this.appName = n));
    this.ticker = window.setInterval(() => (this.now = Date.now()), 500);
    void this.start();
  }

  override disconnectedCallback(): void {
    this.cancelled = true;
    window.clearInterval(this.ticker);
    window.removeEventListener('pagehide', this.onPageHide);
    window.removeEventListener('pageshow', this.onPageShow);
    window.removeEventListener('online', this.onWake);
    document.removeEventListener('visibilitychange', this.onWake);
    window.clearInterval(this.timer);
    this.unbind?.();
    this.sendClose();
    super.disconnectedCallback();
  }

  private async start(opened?: OpenResult): Promise<void> {
    const id = this.params.id;
    try {
      const res = opened ?? (await post<OpenResult>(`/api/v1/my/apps/${id}/open`));
      this.open = { ...res, url: withBase(res.url) };
      this.ui = res.ui ?? 'ide';
    } catch (e) {
      this.fail(e);
      return;
    }
    // o heartbeat começa já: a vez na fila pode demorar mais que o prazo da janela sem sinal
    window.clearInterval(this.timer);
    this.timer = window.setInterval(() => void this.heartbeat(), HEARTBEAT_MS);
    if (!(await this.waitForStart(id))) return;
    this.markWaiting();
    const base = this.open.url;
    const deadline = Date.now() + READY_TIMEOUT_MS;
    while (!this.cancelled && Date.now() < deadline) {
      try {
        await get(`${base}_ready`);
        break;
      } catch {
        await new Promise((r) => setTimeout(r, READY_POLL_MS));
      }
    }
    if (this.cancelled) return;
    if (Date.now() >= deadline) {
      window.clearInterval(this.timer);
      window.clearInterval(this.ticker);
      this.phase = 'error';
      this.message = t('editor.timeout');
      this.retryable = true;
      return;
    }
    const name = base.split('/').filter(Boolean)[1] ?? '';
    window.clearInterval(this.ticker);
    this.src =
      this.ui === 'chat'
        ? `${base}?lang=${currentLocale() === 'pt-BR' ? 'br' : 'en'}`
        : `${base}?folder=/home/averitor/${encodeURIComponent(name)}&lang=${currentLocale() === 'pt-BR' ? 'pt-br' : 'en'}`;
    this.phase = 'ready';
    await this.updateComplete;
    this.trackActivity();
  }

  /** Espera a vez na fila e a ligação do ambiente até o agente atender; falso se falhou (a mensagem já foi mostrada) ou a pessoa saiu. */
  private async waitForStart(id: string): Promise<boolean> {
    this.markWaiting();
    this.step = 'container';
    this.stepSince = Date.now();
    const startedAt = Date.now();
    while (!this.cancelled) {
      try {
        const st = await get<StartStatus>(`/api/v1/my/apps/${id}/status`);
        if (st.state === 'running') return true;
        this.position = st.position ?? 0;
        if (st.state === 'queued') this.phase = 'queued';
        else {
          this.markWaiting();
          const step = STEPS.find((s) => s === st.step) ?? 'container';
          if (step !== this.step) {
            this.step = step;
            this.stepSince = Date.now();
          }
          this.deps = st.deps ?? '';
        }
      } catch (e) {
        if (!(e instanceof ApiError && e.status === 0)) {
          this.fail(e);
          return false;
        }
      }
      if (this.phase !== 'queued' && Date.now() - startedAt > START_TIMEOUT_MS) {
        window.clearInterval(this.timer);
        window.clearInterval(this.ticker);
        this.phase = 'error';
        this.message = t('editor.timeout');
        this.retryable = true;
        return false;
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
    if (!this.open) {
      if (this.phase === 'ready' && !this.dormant) void this.reopen();
      return;
    }
    const active = this.active;
    this.active = false;
    try {
      const st = await post<{ open: boolean; reason?: string }>(`${this.open.url}_heartbeat`, {
        windowId: this.open.windowId,
        active,
      });
      if (!st.open && this.phase === 'ready') this.lost(st.reason ?? 'closed');
    } catch (e) {
      if (this.phase !== 'ready' || !(e instanceof ApiError)) return;
      if (e.status === 404) this.lost('disconnect');
      else if (e.status === 409 || e.status === 503)
        this.closed(e.status === 503 ? 'stopped' : 'closed');
    }
  }

  /**
   * O servidor fechou a janela sem a pessoa pedir. Quem trabalha com o agente sai da aba e volta depois, e isso não pode
   * interromper nada: a janela é refeita por baixo, com a interface do agente intacta. Só os motivos que a pessoa precisa
   * saber (admin liberou, ambiente pausado, acesso removido) viram aviso.
   */
  private lost(reason: string): void {
    if (reason === 'disconnect' || reason === 'closed' || reason === 'user') {
      this.open = null;
      void this.reopen();
    } else if (reason === 'idle' && document.visibilityState === 'hidden') {
      this.open = null;
      this.dormant = true; // volta quando a aba ficar visível
    } else this.closed(reason);
  }

  private async reopen(): Promise<void> {
    if (this.reopening || this.cancelled) return;
    this.reopening = true;
    try {
      const res = await post<OpenResult>(`/api/v1/my/apps/${this.params.id}/open`);
      if (this.cancelled) return;
      this.dormant = false;
      if (res.started) {
        // o ambiente desligou enquanto a pessoa estava fora: liga de novo e recarrega a interface
        this.src = '';
        this.phase = 'opening';
        this.now = Date.now();
        window.clearInterval(this.ticker);
        this.ticker = window.setInterval(() => (this.now = Date.now()), 500);
        void this.start(res);
        return;
      }
      this.open = { ...res, url: withBase(res.url) };
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 0)) this.fail(e); // sem rede: tenta de novo no próximo heartbeat
    } finally {
      this.reopening = false;
    }
  }

  private closed(reason: string): void {
    window.clearInterval(this.timer);
    window.clearInterval(this.ticker);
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
    this.dormant = true; // a página pode voltar do cache (pageshow): aí a janela é refeita
  }

  private fail(e: unknown): void {
    window.clearInterval(this.timer);
    window.clearInterval(this.ticker);
    this.phase = 'error';
    this.retryable = false;
    if (e instanceof ApiError && e.code === 'workspace.in_use') {
      this.message = t('error.workspace.in_use_by', { name: String(e.params.user ?? '') });
    } else if (e instanceof ApiError && e.code === 'agent.incompatible') {
      this.message = t(`error.agent.incompatible.${String(e.params.reason ?? 'key_missing')}`);
    } else {
      this.message = errorMessage(e);
      this.retryable = e instanceof ApiError && e.code === 'workspace.start_failed';
    }
  }

  /** "Tentar de novo" depois de uma falha ao ligar o ambiente. */
  private retry(): void {
    this.phase = 'opening';
    this.message = '';
    this.retryable = false;
    this.cancelled = false;
    this.now = Date.now();
    window.clearInterval(this.ticker);
    this.ticker = window.setInterval(() => (this.now = Date.now()), 500);
    void this.start();
  }

  private markWaiting(): void {
    if (this.phase !== 'waiting' || !this.waitingSince) this.waitingSince = Date.now();
    this.phase = 'waiting';
  }

  /** Progresso estimado (0 a 1): cada etapa vale uma parte da barra, que avança devagar dentro da etapa atual. */
  private startProgress(): number {
    const idx = STEPS.indexOf(this.step);
    const inStep = Math.max(0, this.now - this.stepSince);
    return Math.max(0.05, (idx + 0.9 * (1 - Math.exp(-inStep / 20000))) / STEPS.length);
  }

  private renderStart() {
    const idx = STEPS.indexOf(this.step);
    const elapsed = Math.max(0, Math.round((this.now - this.waitingSince) / 1000));
    return html`<div class="notice" role="status">
      <div>
        ${t('editor.waiting')}${activityBar(t('editor.progress'), this.startProgress())}
        <ul class="steps">
          ${STEPS.map(
            (s, i) => html`<li class=${i < idx ? 'done' : i === idx ? 'current' : ''}>
              <span class="mark" aria-hidden="true">${i < idx ? '✓' : i === idx ? '•' : '◦'}</span>${t(`editor.step.${s}`)}
            </li>`,
          )}
        </ul>
        <span class="small">${t('editor.elapsed', { seconds: elapsed })}</span>
        ${this.deps === 'installing' ? html`<span class="small">${t('editor.deps_installing')}</span>` : ''}
        ${this.now - this.waitingSince > SLOW_START_MS ? html`<span class="small">${t('editor.slow')}</span>` : ''}
      </div>
    </div>`;
  }

  // history.back() andaria no histórico do iframe do agente, que compartilha o da página
  private back(): void {
    const from = cameFrom();
    navigate(from && !from.startsWith('/open/') ? from : '/');
  }

  private renderBody() {
    switch (this.phase) {
      case 'opening':
        return html`<div class="notice">
          <div>${t('editor.opening')}${activityBar(t('editor.progress'), 0.05)}</div>
        </div>`;
      case 'queued':
        return html`<div class="notice" role="status">
          <div>
            ${t('editor.queued', { position: this.position })}${activityBar(t('editor.progress'))}
          </div>
        </div>`;
      case 'waiting':
        return this.renderStart();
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
            ${
              this.retryable
                ? html`<md-filled-button @click=${() => this.retry()}
                    >${t('editor.retry')}</md-filled-button
                  >`
                : ''
            }
            <md-text-button @click=${() => this.back()}>${t('editor.back')}</md-text-button>
          </div>
        </div>`;
    }
  }

  override render() {
    const actions =
      this.phase === 'ready' ? [html`<chat-bar .appId=${this.params.id ?? ''}></chat-bar>`] : [];
    return html`${pageHeader(this.appName, () => this.back(), actions)}
      <div class="body">${this.renderBody()}</div>`;
  }
}

registerRoute({ pattern: '/open/:id', tag: 'editor-frame-page' });
