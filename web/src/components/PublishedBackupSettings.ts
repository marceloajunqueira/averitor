import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post, publishedBackups } from '../api/client';
import type { BackupStorage, Connection, PublishedBackupConfig } from '../api/types';
import { t } from '../i18n';
import { navigate } from '../router';
import { pageStyles, selectField, textField } from './ui';

/**
 * Configuração do backup dos apps publicados (Configurações → Backups): quanto tempo guardar, a hora do backup diário e onde guardar.
 * Independe da dos ambientes de edição; enquanto não gravada, ela espelha a dos ambientes (o aviso diz isso).
 */
@customElement('published-backup-settings')
export class PublishedBackupSettings extends LitElement {
  static override styles = [pageStyles];

  @state() private c: PublishedBackupConfig | null = null;
  @state() private drives: Connection[] = [];
  @state() private error = '';
  @state() private saved = false;
  @state() private unavailable = false;
  @state() private retentionMsg = '';

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.c = await publishedBackups.config();
      this.drives = (await get<Connection[]>('/api/v1/connections')).filter((x) => x.kind === 'backup');
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) this.unavailable = true;
      else this.error = errorMessage(e);
    }
  }

  private patch(p: Partial<PublishedBackupConfig>): void {
    if (this.c) this.c = { ...this.c, ...p };
    this.saved = false;
  }

  private setDestination(local: boolean, external: boolean): void {
    const c = this.c;
    if (!c || (!local && !external)) return;
    const storage: BackupStorage = local && external ? 'both' : external ? 'external' : 'local';
    this.patch({ storage, connectionId: c.connectionId || this.drives[0]?.id || '' });
  }

  private async save(): Promise<void> {
    const c = this.c;
    if (!c) return;
    try {
      this.c = await publishedBackups.saveConfig({ retentionDays: c.retentionDays, hour: c.hour, storage: c.storage, connectionId: c.storage === 'local' ? '' : c.connectionId });
      this.error = '';
      this.saved = true;
    } catch (e) {
      this.saved = false;
      this.error = errorMessage(e);
    }
  }

  private async applyRetention(): Promise<void> {
    const c = this.c;
    if (!c) return;
    if (!confirm(t('settings.backup_apply_retention_confirm', { days: c.retentionDays }))) return;
    this.retentionMsg = '';
    await this.save();
    if (!this.saved) return;
    try {
      await post('/api/v1/published-backups/retention');
      this.retentionMsg = t('settings.backup_apply_retention_started');
    } catch (e) {
      this.error = e instanceof ApiError && e.status === 409 ? t('settings.backup_apply_retention_busy') : errorMessage(e);
    }
  }

  private check(label: string, hint: string, checked: boolean, onChange: (v: boolean) => void, disabled: boolean) {
    return html`<label class="check"
      ><md-checkbox aria-label=${label} ?checked=${checked} ?disabled=${disabled} @change=${(e: Event) => onChange((e.target as HTMLInputElement).checked)}></md-checkbox
      ><span>${label}<br /><span class="muted">${hint}</span></span></label
    >`;
  }

  override render() {
    if (this.unavailable) return nothing;
    const c = this.c;
    if (!c) return this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing;
    const local = c.storage !== 'external';
    const external = c.storage !== 'local';
    const needsDrive = external && (this.drives.length === 0 || !c.connectionId);
    return html`<h2>${t('settings.published_backups')}</h2>
      <p class="hint">${t('settings.published_backups_hint')}</p>
      ${c.custom ? nothing : html`<p class="muted" role="status">${t('settings.published_backups_mirror')}</p>`}
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="row">
        ${textField(t('settings.backup_retention'), c.retentionDays, (v) => this.patch({ retentionDays: Number(v) }), { type: 'number', supporting: t('settings.days') })}
        ${textField(t('settings.backup_hour'), c.hour, (v) => this.patch({ hour: Number(v) }), { type: 'number', supporting: t('settings.backup_hour_hint') })}
      </div>
      <span class="muted">${t('settings.backup_retention_hint')}</span>
      <h3>${t('settings.backup_where')}</h3>
      ${this.check(t('settings.backup_local'), t('settings.backup_local_hint'), local, (v) => this.setDestination(v, external), local && !external)}
      ${this.check(t('settings.backup_external'), t('settings.backup_external_hint'), external, (v) => this.setDestination(local, v), external && !local)}
      ${external
        ? this.drives.length === 0
          ? html`<p class="warning" role="status">
              ${t('settings.backup_no_integration')}
              <md-text-button @click=${() => navigate('/admin/integrations')}>${t('settings.backup_open_integrations')}</md-text-button>
            </p>`
          : selectField(
              t('settings.backup_integration'),
              c.connectionId,
              this.drives.map((d) => [d.id, d.name] as [string, string]),
              (v) => this.patch({ connectionId: v }),
            )
        : nothing}
      <div class="toolbar">
        <md-filled-button ?disabled=${needsDrive} @click=${() => void this.save()}>${t('settings.published_backups_save')}</md-filled-button>
        ${this.saved ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
        <md-outlined-button ?disabled=${needsDrive} @click=${() => void this.applyRetention()}>${t('settings.backup_apply_retention')}</md-outlined-button>
      </div>
      <span class="muted">${t('settings.backup_apply_retention_hint')}</span>
      ${this.retentionMsg ? html`<span class="ok" role="status">${this.retentionMsg}</span>` : nothing}`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'published-backup-settings': PublishedBackupSettings;
  }
}
