import { LitElement, css, html } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type { PreviewState } from '../api/types';
import { withBase } from '../base';
import { t } from '../i18n';
import { activityBar } from '../components/ui';
import { registerRoute } from '../router';

const POLL_MS = 1500;
const TIMEOUT_MS = 70_000;

type Phase = 'starting' | 'unconfigured' | 'local_only' | 'failed' | 'error';

/**
 * "Pré-visualizar": inicia o app da prévia (uma vez), acompanha em linguagem simples e, com ele no ar, troca para
 * /w/{slug}/preview/, que roda isolado do Craftero.
 */
@customElement('preview-page')
export class PreviewPage extends LitElement {
  static override styles = css`
    :host {
      display: grid;
      place-items: center;
      min-height: calc(100vh - 48px);
      padding: 24px;
      text-align: center;
      color: var(--md-sys-color-on-surface-variant);
    }
    .box {
      display: grid;
      gap: 16px;
      max-width: 460px;
      justify-items: center;
    }
    md-linear-progress {
      width: min(360px, 80vw);
    }
    .error {
      color: var(--md-sys-color-error);
    }
  `;

  @property({ attribute: false }) params: Record<string, string> = {};

  @state() private phase: Phase = 'starting';
  @state() private message = '';
  private cancelled = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.run();
  }

  override disconnectedCallback(): void {
    this.cancelled = true;
    super.disconnectedCallback();
  }

  private get base(): string {
    return `/api/v1/my/apps/${this.params.id}/preview`;
  }

  private async run(): Promise<void> {
    this.cancelled = false;
    this.phase = 'starting';
    this.message = '';
    const deadline = Date.now() + TIMEOUT_MS;
    // o proxy mandou de volta porque o app não respondeu: só tenta abrir de novo num clique em "tentar de novo"
    const url = new URL(location.href);
    let bounced = url.searchParams.has('failed');
    if (bounced) {
      url.searchParams.delete('failed');
      history.replaceState(history.state, '', url);
    }
    try {
      let res = await post<PreviewState>(this.base);
      while (!this.cancelled) {
        if (res.state === 'running' && res.url) {
          if (bounced) {
            this.phase = 'failed';
            return;
          }
          location.replace(withBase(res.url));
          return;
        }
        if (res.state === 'unconfigured' || res.state === 'failed' || res.state === 'local_only') {
          this.phase = res.state;
          return;
        }
        bounced = false;
        if (Date.now() > deadline) {
          this.phase = 'failed';
          return;
        }
        await new Promise((r) => setTimeout(r, POLL_MS));
        res = await get<PreviewState>(this.base);
      }
    } catch (e) {
      this.phase = 'error';
      this.message =
        e instanceof ApiError &&
        (e.code === 'workspace.not_running' || e.code === 'workspace.not_open')
          ? t('preview.need_editor')
          : errorMessage(e);
    }
  }

  override render() {
    switch (this.phase) {
      case 'starting':
        return html`<div class="box" role="status">
          <span>${t('preview.starting')}</span>${activityBar(t('preview.starting'))}
        </div>`;
      case 'unconfigured':
        return html`<div class="box"><span role="status">${t('preview.unconfigured')}</span></div>`;
      case 'local_only':
        return html`<div class="box">
          <span class="error" role="alert">${t('preview.local_only')}</span>
          <md-filled-button @click=${() => void this.run()}>${t('preview.retry')}</md-filled-button>
        </div>`;
      case 'failed':
        return html`<div class="box">
          <span class="error" role="alert">${t('preview.failed')}</span>
          <md-filled-button @click=${() => void this.run()}>${t('preview.retry')}</md-filled-button>
        </div>`;
      default:
        return html`<div class="box">
          <span class="error" role="alert">${this.message}</span>
          <md-filled-button @click=${() => void this.run()}>${t('preview.retry')}</md-filled-button>
        </div>`;
    }
  }
}

registerRoute({ pattern: '/preview/:id', tag: 'preview-page' });
