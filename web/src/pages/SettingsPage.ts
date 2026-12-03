import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post, put } from '../api/client';
import type { Connection, Settings } from '../api/types';
import '../components/BrandingSection';
import '../components/ImageUpdateSection';
import '../components/PublishedBackupSettings';
import '../components/VolumeLimitsPanel';
import { withBase } from '../base';
import { pageStyles, selectField, tabStyles, textField } from '../components/ui';
import { availableLocales, t } from '../i18n';
import { navigate, registerRoute } from '../router';

const TABS = ['general', 'environments', 'backups', 'publishing', 'branding', 'system'] as const;
type Tab = (typeof TABS)[number];

@customElement('settings-page')
export class SettingsPage extends LitElement {
  static override styles = [
    pageStyles,
    tabStyles,
    css`
      section {
        margin-bottom: 40px;
      }
    `,
  ];

  @state() private s: Settings | null = null;
  @state() private error = '';
  @state() private saved = false;
  @state() private retentionMsg = '';
  @state() private logins: Connection[] = [];
  @state() private drives: Connection[] = [];
  @state() private copied = false;
  @state() private gateway = false;
  @state() private tab: Tab = this.tabFromUrl();

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.s = await get<Settings>('/api/v1/settings');
      const all = await get<Connection[]>('/api/v1/connections');
      this.logins = all.filter((c) => c.kind === 'identity');
      this.drives = all.filter((c) => c.kind === 'backup');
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
      const body = this.s.backupStorage === 'local' ? { ...this.s, backupConnectionId: '' } : this.s;
      this.s = await put<Settings>('/api/v1/settings', body);
      this.error = '';
      this.saved = true;
    } catch (e) {
      this.error =
        e instanceof ApiError &&
        e.code === 'settings.invalid' &&
        e.params.field &&
        !String(e.params.field).startsWith('backupStorage') &&
        !String(e.params.field).startsWith('backupConnection')
          ? t('error.settings.invalid_field', { field: t(`settings.field.${e.params.field}`) })
          : errorMessage(e);
      this.saved = false;
    }
  }

  private async applyRetention(): Promise<void> {
    if (!this.s) return;
    if (!confirm(t('settings.backup_apply_retention_confirm', { days: this.s.backupRetentionDays }))) return;
    this.retentionMsg = '';
    await this.save();
    if (!this.saved) return;
    try {
      await post('/api/v1/backups/retention');
      // no standalone o backup do próprio Averitor segue a mesma retenção; no multi-tenant a rota não existe
      await post('/api/v1/instance-backups/retention').catch(() => undefined);
      this.retentionMsg = t('settings.backup_apply_retention_started');
    } catch (e) {
      this.error = e instanceof ApiError && e.status === 409 ? t('settings.backup_apply_retention_busy') : errorMessage(e);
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

  private tabFromUrl(): Tab {
    const q = new URLSearchParams(location.search).get('tab');
    return TABS.includes(q as Tab) ? (q as Tab) : 'general';
  }

  private setTab(tab: Tab): void {
    this.tab = tab;
    this.saved = false;
    const q = new URLSearchParams(location.search);
    q.set('tab', tab);
    history.replaceState(history.state, '', `${location.pathname}?${q}`);
  }

  /** Setas, Home e End trocam de aba (padrão WAI-ARIA de abas). */
  private readonly tabKey = (e: KeyboardEvent): void => {
    const i = TABS.indexOf(this.tab);
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: TABS.length - 1 }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    this.setTab(TABS[(next + TABS.length) % TABS.length]!);
    void this.updateComplete.then(() =>
      this.renderRoot.querySelector<HTMLElement>(`#tab-${this.tab}`)?.focus(),
    );
  };

  private actions() {
    return html`<div class="toolbar">
      <md-filled-button @click=${() => void this.save()}>${t('common.save')}</md-filled-button>
      ${this.saved ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
    </div>`;
  }

  private renderGeneral(s: Settings) {
    return html`<section>
      <div class="form">
        <h2>${t('settings.language')}</h2>
        ${selectField(
          t('settings.language'),
          s.language,
          availableLocales().map((l) => [l, t(`settings.language.${l}`)] as [string, string]),
          (v) => this.patch({ language: v }),
        )}
        <span class="muted">${t('settings.language_hint')}</span>
        ${this.actions()}
      </div>
    </section>`;
  }

  private renderEnvironments() {
    return html`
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
          ${this.actions()}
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
          ${this.actions()}
        </div>
      </section>
    `;
  }

  /** Os destinos viram duas caixas; marcar as duas guarda nos dois lugares. */
  private setDestination(local: boolean, external: boolean): void {
    const s = this.s;
    if (!s || (!local && !external)) return;
    this.patch({
      backupStorage: local && external ? 'both' : external ? 'external' : 'local',
      backupConnectionId: s.backupConnectionId || this.drives[0]?.id || '',
    });
  }

  private renderDestination(s: Settings) {
    const local = s.backupStorage !== 'external';
    const external = s.backupStorage !== 'local' && !!s.backupStorage;
    const check = (
      label: string,
      hint: string,
      checked: boolean,
      onChange: (v: boolean) => void,
      disabled: boolean,
    ) =>
      html`<label class="check"
        ><md-checkbox
          aria-label=${label}
          ?checked=${checked}
          ?disabled=${disabled}
          @change=${(e: Event) => onChange((e.target as HTMLInputElement).checked)}
        ></md-checkbox
        ><span>${label}<br /><span class="muted">${hint}</span></span></label
      >`;
    return html`
      <h2>${t('settings.backup_where')}</h2>
      <span class="muted">${t('settings.backup_where_hint')}</span>
      ${check(t('settings.backup_local'), t('settings.backup_local_hint'), local, (v) => this.setDestination(v, external), local && !external)}
      ${check(t('settings.backup_external'), t('settings.backup_external_hint'), external, (v) => this.setDestination(local, v), external && !local)}
      ${
        external
          ? this.drives.length === 0
            ? html`<p class="warning" role="status">
                ${t('settings.backup_no_integration')}
                <md-text-button @click=${() => navigate('/admin/integrations')}
                  >${t('settings.backup_open_integrations')}</md-text-button
                >
              </p>`
            : selectField(
                t('settings.backup_integration'),
                s.backupConnectionId,
                this.drives.map((c) => [c.id, c.name] as [string, string]),
                (v) => this.patch({ backupConnectionId: v }),
              )
          : nothing
      }
    `;
  }

  private renderBackups(s: Settings) {
    const needsDrive =
      s.backupStorage !== 'local' && (this.drives.length === 0 || !s.backupConnectionId);
    return html`<section>
      <div class="form">
        <h2>${t('settings.backups')}</h2>
        <div class="row">
          ${this.num(t('settings.backup_retention'), 'backupRetentionDays', t('settings.days'))}
          ${this.num(t('settings.backup_hour'), 'backupHour', t('settings.backup_hour_hint'))}
        </div>
        <span class="muted">${t('settings.backup_retention_hint')}</span>
        ${this.renderDestination(s)}
        <div class="toolbar">
          <md-filled-button ?disabled=${needsDrive} @click=${() => void this.save()}
            >${t('common.save')}</md-filled-button
          >
          ${this.saved ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
          <md-outlined-button @click=${() => navigate('/admin/backups')}
            >${t('settings.backup_open_list')}</md-outlined-button
          >
          <md-outlined-button ?disabled=${needsDrive} @click=${() => void this.applyRetention()}
            >${t('settings.backup_apply_retention')}</md-outlined-button
          >
        </div>
        <span class="muted">${t('settings.backup_apply_retention_hint')}</span>
        ${this.retentionMsg ? html`<span class="ok" role="status">${this.retentionMsg}</span>` : nothing}
      </div>
      <published-backup-settings></published-backup-settings>
      <volume-limits-panel></volume-limits-panel>
    </section>`;
  }

  private renderPublishing(s: Settings) {
    return html`<section>
      <div class="form">
        <h2>${t('settings.apps_access')}</h2>
        ${this.gateway ? this.renderGateway(s) : html`<p class="muted">${t('settings.gateway_off')}</p>`}
        <h2>${t('settings.publications')}</h2>
        <div class="row">
          ${this.num(t('settings.pub_retention_days'), 'publicationLogRetentionDays', t('settings.days'))}
          ${this.num(t('settings.pub_log_max_kb'), 'publicationLogMaxKB', t('settings.kb'))}
          ${this.num(t('settings.pub_per_app'), 'publicationsPerApp', '')}
        </div>
        ${this.actions()}
      </div>
    </section>`;
  }

  private renderTab(s: Settings) {
    switch (this.tab) {
      case 'environments':
        return this.renderEnvironments();
      case 'backups':
        return this.renderBackups(s);
      case 'publishing':
        return this.renderPublishing(s);
      case 'branding':
        return html`<section>
          <h2>${t('settings.personalization')}</h2>
          <branding-section></branding-section>
        </section>`;
      case 'system':
        return html`<section><image-update-section></image-update-section></section>`;
      default:
        return this.renderGeneral(s);
    }
  }

  override render() {
    const s = this.s;
    if (!s)
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`}`;
    return html`
      <h1>${t('settings.title')}</h1>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="tabs" role="tablist" aria-label=${t('settings.title')} @keydown=${this.tabKey}>
        ${TABS.map(
          (k) =>
            html`<button
              role="tab"
              id=${`tab-${k}`}
              aria-selected=${this.tab === k ? 'true' : 'false'}
              aria-controls="panel"
              tabindex=${this.tab === k ? '0' : '-1'}
              @click=${() => this.setTab(k)}
            >
              ${t(`settings.tab.${k}`)}
            </button>`,
        )}
      </div>
      <div role="tabpanel" id="panel" aria-labelledby=${`tab-${this.tab}`}>
        ${this.renderTab(s)}
      </div>
    `;
  }
}

registerRoute({ pattern: '/admin/settings', tag: 'settings-page', adminOnly: true });
