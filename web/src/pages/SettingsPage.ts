import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, put } from '../api/client';
import type { Settings } from '../api/types';
import '../components/BrandingSection';
import { pageStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

@customElement('settings-page')
export class SettingsPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
      section {
        margin-bottom: 40px;
      }
    `,
  ];

  @state() private s: Settings | null = null;
  @state() private error = '';
  @state() private saved = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.s = await get<Settings>('/api/v1/settings');
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private patch(p: Partial<Settings>): void {
    if (this.s) this.s = { ...this.s, ...p };
    this.saved = false;
  }

  private async save(): Promise<void> {
    if (!this.s) return;
    try {
      this.s = await put<Settings>('/api/v1/settings', this.s);
      this.error = '';
      this.saved = true;
    } catch (e) {
      this.error =
        e instanceof ApiError && e.code === 'settings.invalid' && e.params.field
          ? t('error.settings.invalid_field', { field: t(`settings.field.${e.params.field}`) })
          : errorMessage(e);
      this.saved = false;
    }
  }

  private num(label: string, key: keyof Settings, hint: string) {
    const s = this.s!;
    return textField(label, s[key], (v) => this.patch({ [key]: Number(v) } as Partial<Settings>), {
      type: 'number',
      supporting: hint,
    });
  }

  override render() {
    const s = this.s;
    if (!s)
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`}`;
    return html`
      <h1>${t('settings.title')}</h1>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <section>
        <div class="form">
          <h2>${t('settings.limits')}</h2>
          <div class="row">
            ${this.num(t('settings.ttl'), 'ttlMinutes', t('settings.minutes'))}
            ${this.num(t('settings.window_idle'), 'windowIdleMinutes', t('settings.minutes'))}
            ${this.num(t('settings.grace'), 'graceMinutes', t('settings.minutes'))}
          </div>
          <div class="row">
            ${this.num(t('settings.max_running'), 'maxRunning', '')}
            ${this.num(t('settings.audit_retention'), 'auditRetentionMonths', t('settings.months'))}
            ${this.num(t('settings.metrics_retention'), 'metricsRetentionDays', t('settings.days'))}
          </div>
          <div class="toolbar">
            <md-filled-button @click=${() => void this.save()}
              >${t('common.save')}</md-filled-button
            >
            ${this.saved ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
          </div>
        </div>
      </section>
      <section>
        <h2>${t('settings.personalization')}</h2>
        <branding-section></branding-section>
      </section>
    `;
  }
}

registerRoute({ pattern: '/admin/settings', tag: 'settings-page', adminOnly: true });
