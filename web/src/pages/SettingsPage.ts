import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, put } from '../api/client';
import type { Connection, Settings } from '../api/types';
import '../components/BrandingSection';
import '../components/ImageUpdateSection';
import { withBase } from '../base';
import { pageStyles, selectField, textField } from '../components/ui';
import { availableLocales, t } from '../i18n';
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
  @state() private logins: Connection[] = [];
  @state() private copied = false;
  @state() private gateway = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.s = await get<Settings>('/api/v1/settings');
      const all = await get<Connection[]>('/api/v1/connections?kind=identity');
      this.logins = all.filter((c) => c.kind === 'identity');
      this.gateway = (await get<{ enabled: boolean }>('/api/v1/gateway/status')).enabled;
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

  private get callbackUrl(): string {
    return `${location.origin}${withBase('/apps-auth/callback')}`;
  }

  private async copyCallback(): Promise<void> {
    try {
      await navigator.clipboard.writeText(this.callbackUrl);
      this.copied = true;
      window.setTimeout(() => (this.copied = false), 2000);
    } catch {
      this.copied = false;
    }
  }

  private num(label: string, key: keyof Settings, hint: string) {
    const s = this.s!;
    return textField(label, s[key], (v) => this.patch({ [key]: Number(v) } as Partial<Settings>), {
      type: 'number',
      supporting: hint,
    });
  }

  /** Campos que só valem com o gateway do Averitor: login dos apps, retorno do login e duração das sessões. */
  private renderGateway(s: Settings) {
    return html`
      ${selectField(
        t('settings.app_login'),
        s.appLoginConnectionId,
        [
          ['', t('settings.app_login_none')],
          ...this.logins.map((c) => [c.id, c.name] as [string, string]),
        ],
        (v) => this.patch({ appLoginConnectionId: v }),
      )}
      <span class="muted">${t('settings.app_login_hint')}</span>
      <div class="row">
        ${textField(t('settings.app_callback'), this.callbackUrl, () => undefined)}
        <md-outlined-button @click=${() => void this.copyCallback()}
          >${t('publication.copy')}</md-outlined-button
        >
        ${this.copied ? html`<span class="ok" role="status">${t('publication.copied')}</span>` : nothing}
      </div>
      <div class="row">
        ${this.num(t('settings.app_session_hours'), 'appSessionHours', t('settings.hours'))}
        ${this.num(t('settings.revocation_minutes'), 'revocationMinutes', t('settings.minutes'))}
      </div>
    `;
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
          <h2>${t('settings.language')}</h2>
          ${selectField(
            t('settings.language'),
            s.language,
            availableLocales().map((l) => [l, t(`settings.language.${l}`)] as [string, string]),
            (v) => this.patch({ language: v }),
          )}
          <span class="muted">${t('settings.language_hint')}</span>
          <div class="toolbar">
            <md-filled-button @click=${() => void this.save()}
              >${t('common.save')}</md-filled-button
            >
          </div>
        </div>
      </section>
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
        <div class="form">
          <h2>${t('settings.resources')}</h2>
          <span class="muted">${t('settings.resources_hint')}</span>
          <div class="row">
            ${this.num(t('settings.default_memory'), 'defaultMemoryMB', 'MB')}
            ${this.num(t('settings.default_cpus'), 'defaultCpus', 'CPUs')}
            ${this.num(t('settings.default_disk'), 'defaultDiskMB', 'MB')}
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
        <div class="form">
          <h2>${t('settings.backups')}</h2>
          <div class="row">
            ${this.num(t('settings.backup_retention'), 'backupRetentionDays', t('settings.days'))}
            ${this.num(t('settings.backup_hour'), 'backupHour', t('settings.backup_hour_hint'))}
          </div>
          <span class="muted">${t('settings.backup_retention_hint')}</span>
          <div class="toolbar">
            <md-filled-button @click=${() => void this.save()}
              >${t('common.save')}</md-filled-button
            >
            ${this.saved ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
          </div>
        </div>
      </section>
      <section>
        <div class="form">
          <h2>${t('settings.apps_access')}</h2>
          ${this.gateway ? this.renderGateway(s) : html`<p class="muted">${t('settings.gateway_off')}</p>`}
          <h2>${t('settings.publications')}</h2>
          <div class="row">
            ${this.num(t('settings.pub_retention_days'), 'publicationLogRetentionDays', t('settings.days'))}
            ${this.num(t('settings.pub_log_max_kb'), 'publicationLogMaxKB', t('settings.kb'))}
            ${this.num(t('settings.pub_per_app'), 'publicationsPerApp', '')}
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
      <section>
        <image-update-section></image-update-section>
      </section>
    `;
  }
}

registerRoute({ pattern: '/admin/settings', tag: 'settings-page', adminOnly: true });
