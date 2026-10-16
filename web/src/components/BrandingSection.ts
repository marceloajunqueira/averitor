import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import '@material/web/button/filled-button.js';
import '@material/web/button/text-button.js';
import { ApiError, api, errorMessage, get, put } from '../api/client';
import type { Brand } from '../api/types';
import { withBase } from '../base';
import { t } from '../i18n';
import { contrast, deriveTokens } from '../theme/brand';
import { pageStyles } from './ui';

const MAX_LOGO = 512 * 1024;

/** Personalização da empresa: logotipo e cor principal. A tela das pessoas muda em menos de 1 minuto. */
@customElement('branding-section')
export class BrandingSection extends LitElement {
  static override styles = [
    pageStyles,
    css`
      .preview {
        border-radius: var(--averitor-radius);
        padding: 16px;
        background: var(--md-sys-color-surface-container-high);
        display: flex;
        gap: 8px;
        flex-wrap: wrap;
      }
      .swatch {
        display: inline-block;
        padding: 8px 16px;
        border-radius: 20px;
      }
      img.logo {
        max-height: 48px;
        max-width: 200px;
        object-fit: contain;
        background: var(--md-sys-color-surface-container-highest);
        border-radius: 8px;
        padding: 8px;
      }
      .row > * {
        flex: none;
        min-width: 0;
      }
      input[type='color'] {
        width: 48px;
        height: 48px;
        border: 0;
        background: none;
        padding: 0;
      }
    `,
  ];

  @state() private brand: Brand | null = null;
  @state() private error = '';
  @state() private saved = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.brand = await get<Brand>('/api/v1/branding');
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private patch(p: Partial<Brand>): void {
    if (this.brand) this.brand = { ...this.brand, ...p };
    this.saved = false;
  }

  private publish(b: Brand): void {
    this.brand = b;
    window.dispatchEvent(new CustomEvent('averitor:brand', { detail: b }));
  }

  private async save(): Promise<void> {
    if (!this.brand) return;
    try {
      this.publish(await put<Brand>('/api/v1/branding', { primaryColor: this.brand.primaryColor }));
      this.error = '';
      this.saved = true;
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async upload(e: Event): Promise<void> {
    const file = (e.target as HTMLInputElement).files?.[0];
    if (!file) return;
    if (file.size > MAX_LOGO) {
      this.error = t('error.branding.invalid_logo');
      return;
    }
    try {
      const res = await fetch(withBase('/api/v1/branding/logo'), {
        method: 'PUT',
        credentials: 'same-origin',
        body: file,
      });
      if (!res.ok)
        throw new ApiError(
          res.status,
          ((await res.json()) as { error: { code: string } }).error.code,
        );
      this.publish((await res.json()) as Brand);
      this.error = '';
    } catch (err) {
      this.error = errorMessage(err);
    }
  }

  private async removeLogo(): Promise<void> {
    try {
      await api('DELETE', '/api/v1/branding/logo');
      await this.load();
      if (this.brand) this.publish(this.brand);
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  override render() {
    const b = this.brand;
    if (!b)
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`}`;
    const tokens = b.primaryColor ? deriveTokens(b.primaryColor) : null;
    const adjusted = tokens && b.primaryColor && contrast(b.primaryColor, '#0e1513') < 4.5;
    return html`
      <p class="hint">${t('branding.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="form">
        <div>
          <strong>${t('branding.logo')}</strong>
          <p class="hint">${t('branding.logo_hint')}</p>
          ${b.logoUrl ? html`<img class="logo" src=${withBase(b.logoUrl)} alt=${t('shell.company')} />` : html`<p class="muted">${t('branding.no_logo')}</p>`}
          <div class="toolbar">
            <label class="check">
              <span>${t('branding.choose_logo')}</span>
              <input
                type="file"
                accept="image/png,image/jpeg,image/webp"
                @change=${(e: Event) => void this.upload(e)}
              />
            </label>
            ${b.logoUrl ? html`<md-text-button @click=${() => void this.removeLogo()}>${t('branding.remove_logo')}</md-text-button>` : nothing}
          </div>
        </div>
        <div class="row">
          <label class="check">
            <span>${t('branding.color')}</span>
            <input
              type="color"
              .value=${b.primaryColor || '#7fd6c9'}
              @input=${(e: Event) => this.patch({ primaryColor: (e.target as HTMLInputElement).value })}
            />
          </label>
          <md-text-button @click=${() => this.patch({ primaryColor: '' })}
            >${t('branding.default_color')}</md-text-button
          >
        </div>
        ${adjusted ? html`<p class="muted">${t('branding.color_adjusted')}</p>` : nothing}
        ${
          tokens
            ? html`<div class="preview" aria-label=${t('branding.preview')}>
                <span class="swatch" style="background:${tokens.primary};color:${tokens.onPrimary}"
                  >${t('branding.preview_button')}</span
                >
                <span
                  class="swatch"
                  style="background:${tokens.primaryContainer};color:${tokens.onPrimaryContainer}"
                  >${t('branding.preview_chip')}</span
                >
              </div>`
            : nothing
        }
        <div class="toolbar">
          <md-filled-button @click=${() => void this.save()}
            >${t('branding.save')}</md-filled-button
          >
          ${this.saved ? html`<span class="ok" role="status">${t('branding.saved')}</span>` : nothing}
        </div>
      </div>
    `;
  }
}
