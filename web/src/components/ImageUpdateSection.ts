import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import '@material/web/button/filled-button.js';
import { errorMessage, get, post } from '../api/client';
import type { ImageUpdateStatus } from '../api/types';
import { t } from '../i18n';
import { pageStyles } from './ui';

const POLL_MS = 3000;

/** Verificação de versão nova das imagens dos ambientes: botão para verificar agora e o resultado da última verificação. */
@customElement('image-update-section')
export class ImageUpdateSection extends LitElement {
  static override styles = pageStyles;

  @state() private st: ImageUpdateStatus | null = null;
  @state() private error = '';
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  override disconnectedCallback(): void {
    window.clearTimeout(this.timer);
    super.disconnectedCallback();
  }

  private apply(st: ImageUpdateStatus): void {
    this.st = st;
    window.dispatchEvent(new CustomEvent('averitor:images', { detail: st }));
    window.clearTimeout(this.timer);
    if (st.checking) this.timer = window.setTimeout(() => void this.load(), POLL_MS);
  }

  private async load(): Promise<void> {
    try {
      this.apply(await get<ImageUpdateStatus>('/api/v1/system/images'));
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async check(): Promise<void> {
    try {
      this.apply(await post<ImageUpdateStatus>('/api/v1/system/images/check'));
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  override render() {
    const st = this.st;
    return html`
      <div class="form">
        <h2>${t('images.title')}</h2>
        <p class="hint">${t('images.hint')}</p>
        ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
        ${
          st
            ? html`<span class="muted"
                >${st.checkedAt
                  ? t('images.checked_at', { when: new Date(st.checkedAt).toLocaleString() })
                  : t('images.never')}</span
              >
              ${st.images.map(
                (i) => html`<div class="row">
                  <code>${i.image}</code>
                  ${
                    i.error
                      ? html`<span class="chip bad">${t('images.failed')}</span>`
                      : i.updated
                        ? html`<span class="chip ok">${t('images.updated')}</span>`
                        : html`<span class="chip idle">${t('images.current')}</span>`
                  }
                </div>`,
              )}`
            : nothing
        }
        <div class="toolbar">
          <md-filled-button ?disabled=${st?.checking ?? false} @click=${() => void this.check()}
            >${st?.checking ? t('images.checking') : t('images.check')}</md-filled-button
          >
        </div>
      </div>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'image-update-section': ImageUpdateSection;
  }
}
