import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, publishedBackups } from '../api/client';
import type { VolumeLimits } from '../api/types';
import { t } from '../i18n';
import { bytesLabel } from './bytes';
import { pageStyles, textField } from './ui';

const GB = 1024 ** 3;

/**
 * Limite de tamanho dos dados dos apps publicados (Configurações → Backups). No standalone o admin edita o padrão e o contato;
 * no multi-tenant só lê, com a quem pedir aumento (quem altera é a central).
 */
@customElement('volume-limits-panel')
export class VolumeLimitsPanel extends LitElement {
  static override styles = [pageStyles];

  @state() private data: VolumeLimits | null = null;
  @state() private gb = '';
  @state() private contact = '';
  @state() private error = '';
  @state() private saved = false;
  @state() private unavailable = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const d = await publishedBackups.limits();
      this.data = d;
      this.gb = String(Math.round((d.defaultBytes / GB) * 100) / 100);
      this.contact = d.contact;
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) this.unavailable = true;
      else this.error = errorMessage(e);
    }
  }

  private async save(): Promise<void> {
    try {
      this.data = await publishedBackups.saveLimits(Math.round(Number(this.gb.replace(',', '.')) * GB), this.contact.trim());
      this.error = '';
      this.saved = true;
    } catch (e) {
      this.saved = false;
      this.error = errorMessage(e);
    }
  }

  override render() {
    const d = this.data;
    if (this.unavailable) return nothing;
    if (!d) return this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing;
    return html`<h2>${t('volume_limit.title')}</h2>
      <p class="hint">${t('volume_limit.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${d.editable
        ? html`<div class="row">
              ${textField(t('volume_limit.default_gb'), this.gb, (v) => ((this.gb = v), (this.saved = false)), { type: 'number', step: '0.5' })}
              ${textField(t('volume_limit.contact'), this.contact, (v) => ((this.contact = v), (this.saved = false)), {
                supporting: t('volume_limit.contact_hint'),
              })}
            </div>
            <div class="toolbar">
              <md-filled-button ?disabled=${!(Number(this.gb) > 0)} @click=${() => void this.save()}>${t('volume_limit.save')}</md-filled-button>
              ${this.saved ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
            </div>`
        : html`<p>${t('volume_limit.current', { limit: bytesLabel(d.effectiveBytes) })}</p>
            <p class="muted">${t('pubbackup.limit_ask', { contact: d.contact || t('volume_limit.contact_default') })}</p>`}`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'volume-limits-panel': VolumeLimitsPanel;
  }
}
