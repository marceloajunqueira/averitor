import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post, put } from '../api/client';
import type { BackupStorage, CentralBackup, CentralBackupSettings, Connection } from '../api/types';
import '../components/InstanceBackupPanel';
import { pageStyles, selectField, tabStyles, textField } from '../components/ui';
import { t } from '../i18n';
import '../pages/IntegrationsPage';
import './CentralVolumeLimitsPanel';

const BASE = '/api/v1/central/backup';
const TABS = ['standard', 'settings', 'integrations', 'list', 'limits'] as const;
type Tab = (typeof TABS)[number];

/**
 * Backup do próprio Averitor no multi-tenant: configuração e integrações de backup da central (independentes das de cada tenant),
 * lista dos backups e "fazer agora". O arquivo é cifrado e leva a plataforma e os bancos de todos os tenants.
 */
@customElement('central-backup-page')
export class CentralBackupPage extends LitElement {
  static override styles = [
    pageStyles,
    tabStyles,
    css`
      section {
        margin-bottom: 40px;
      }
    `,
  ];

  @state() private s: CentralBackupSettings | null = null;
  @state() private drives: Connection[] = [];
  /** Integração do Averitor Padrão ('' = pasta do servidor). */
  @state() private standard = '';
  @state() private standardSaved = false;
  @state() private error = '';
  @state() private saved = false;
  @state() private retentionMsg = '';
  // o Google volta a esta página (?google_drive=...) e o resultado aparece na aba das integrações
  @state() private tab: Tab = new URLSearchParams(location.search).has('google_drive')
    ? 'integrations'
    : 'standard';

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const r = await get<CentralBackup>(BASE);
      this.s = r.settings;
      this.standard = r.default.connectionId;
      this.drives = await get<Connection[]>(`${BASE}/connections`);
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private patch(p: Partial<CentralBackupSettings>): void {
    if (this.s) this.s = { ...this.s, ...p };
    this.saved = false;
  }

  private setDestination(local: boolean, external: boolean): void {
    const s = this.s;
    if (!s || (!local && !external)) return;
    const storage: BackupStorage = local && external ? 'both' : external ? 'external' : 'local';
    this.patch({
      backupStorage: storage,
      backupConnectionId: s.backupConnectionId || this.drives[0]?.id || '',
    });
  }

  private async saveStandard(): Promise<void> {
    try {
      await put(`${BASE}/default`, { connectionId: this.standard });
      this.error = '';
      this.standardSaved = true;
      await this.panel()?.reload();
    } catch (e) {
      this.error = errorMessage(e);
      this.standardSaved = false;
    }
  }

  private async save(): Promise<void> {
    if (!this.s) return;
    try {
      this.s = await put<CentralBackupSettings>(`${BASE}/settings`, this.s);
      this.error = '';
      this.saved = true;
      await this.panel()?.reload();
    } catch (e) {
      this.error = errorMessage(e);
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
      await post(`${BASE}/retention`);
      this.retentionMsg = t('settings.backup_apply_retention_started');
    } catch (e) {
      this.error = e instanceof ApiError && e.status === 409 ? t('settings.backup_apply_retention_busy') : errorMessage(e);
    }
  }

  private panel() {
    return this.renderRoot.querySelector('instance-backup-panel');
  }

  private num(label: string, key: 'backupRetentionDays' | 'backupHour', hint: string) {
    return textField(label, this.s![key], (v) => this.patch({ [key]: Number(v) }), {
      type: 'number',
      supporting: hint,
    });
  }

  private check(
    label: string,
    hint: string,
    checked: boolean,
    onChange: (v: boolean) => void,
    disabled: boolean,
  ) {
    return html`<label class="check"
      ><md-checkbox
        aria-label=${label}
        ?checked=${checked}
        ?disabled=${disabled}
        @change=${(e: Event) => onChange((e.target as HTMLInputElement).checked)}
      ></md-checkbox
      ><span>${label}<br /><span class="muted">${hint}</span></span></label
    >`;
  }

  /** O Averitor Padrão: para onde vão os backups de todos que não escolhem outro destino (e da própria central, se escolher o Padrão). */
  private renderStandard() {
    return html`<section>
      <div class="form">
        <h2>${t('central.backup.default_title')}</h2>
        <span class="muted">${t('central.backup.default_hint')}</span>
        ${selectField(
          t('central.backup.default_where'),
          this.standard,
          [
            ['', t('central.backup.default_server')],
            ...this.drives.map((c) => [c.id, c.name] as [string, string]),
          ],
          (v) => ((this.standard = v), (this.standardSaved = false)),
        )}
        <span class="muted">${t('central.backup.default_change_hint')}</span>
        <div class="toolbar">
          <md-filled-button @click=${() => void this.saveStandard()}
            >${t('common.save')}</md-filled-button
          >
          ${this.standardSaved ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
        </div>
      </div>
    </section>`;
  }

  private renderSettings(s: CentralBackupSettings) {
    const local = s.backupStorage !== 'external';
    const external = s.backupStorage !== 'local' && !!s.backupStorage;
    const needsDrive = external && (this.drives.length === 0 || !s.backupConnectionId);
    return html`<section>
      <div class="form">
        <h2>${t('central.backup.settings')}</h2>
        <div class="row">
          ${this.num(t('settings.backup_retention'), 'backupRetentionDays', t('settings.days'))}
          ${this.num(t('settings.backup_hour'), 'backupHour', t('settings.backup_hour_hint'))}
        </div>
        <span class="muted">${t('settings.backup_retention_hint')}</span>
        <h2>${t('settings.backup_where')}</h2>
        ${this.check(t('settings.backup_local'), t('central.backup.local_hint'), local, (v) => this.setDestination(v, external), local && !external)}
        ${this.check(t('settings.backup_external'), t('settings.backup_external_hint'), external, (v) => this.setDestination(local, v), external && !local)}
        ${
          external
            ? this.drives.length === 0
              ? html`<p class="warning" role="status">${t('central.backup.no_integration')}</p>`
              : selectField(
                  t('settings.backup_integration'),
                  s.backupConnectionId,
                  this.drives.map((c) => [c.id, c.name] as [string, string]),
                  (v) => this.patch({ backupConnectionId: v }),
                )
            : nothing
        }
        <div class="toolbar">
          <md-filled-button ?disabled=${needsDrive} @click=${() => void this.save()}
            >${t('common.save')}</md-filled-button
          >
          ${this.saved ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
          <md-outlined-button ?disabled=${needsDrive} @click=${() => void this.applyRetention()}
            >${t('settings.backup_apply_retention')}</md-outlined-button
          >
        </div>
        <span class="muted">${t('settings.backup_apply_retention_hint')}</span>
        ${this.retentionMsg ? html`<span class="ok" role="status">${this.retentionMsg}</span>` : nothing}
      </div>
    </section>`;
  }

  /** Setas, Home e End trocam de aba (padrão WAI-ARIA de abas). */
  private readonly tabKey = (e: KeyboardEvent): void => {
    const i = TABS.indexOf(this.tab);
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: TABS.length - 1 }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    this.tab = TABS[(next + TABS.length) % TABS.length]!;
    void this.updateComplete.then(() =>
      this.renderRoot.querySelector<HTMLElement>(`#tab-${this.tab}`)?.focus(),
    );
  };

  private renderTab(s: CentralBackupSettings | null) {
    switch (this.tab) {
      case 'standard':
        return s ? this.renderStandard() : nothing;
      case 'settings':
        return s ? this.renderSettings(s) : nothing;
      case 'integrations':
        return html`<integrations-page
          only-kind="backup"
          api-base="${BASE}/connections"
          callback-path="${BASE}/google-callback"
          @connections-changed=${(e: CustomEvent<Connection[]>) => (this.drives = e.detail)}
        ></integrations-page>`;
      case 'list':
        return html`<instance-backup-panel
          central
          list-url=${BASE}
          run-url="${BASE}/run"
        ></instance-backup-panel>`;
      case 'limits':
        return html`<central-volume-limits-panel></central-volume-limits-panel>`;
    }
  }

  override render() {
    const s = this.s;
    return html`
      <h1>${t('central.backup.title')}</h1>
      <p class="hint">${t('central.backup.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div
        class="tabs"
        role="tablist"
        aria-label=${t('central.backup.title')}
        @keydown=${this.tabKey}
      >
        ${TABS.map(
          (k) =>
            html`<button
              role="tab"
              id=${`tab-${k}`}
              aria-selected=${this.tab === k ? 'true' : 'false'}
              aria-controls="panel"
              tabindex=${this.tab === k ? '0' : '-1'}
              @click=${() => (this.tab = k)}
            >
              ${t(`central.backup.tab.${k}`)}
            </button>`,
        )}
      </div>
      <div role="tabpanel" id="panel" aria-labelledby=${`tab-${this.tab}`}>
        ${!s && this.tab !== 'integrations' && this.tab !== 'list' && this.tab !== 'limits' && !this.error ? html`<p class="muted">${t('app.loading')}</p>` : this.renderTab(s)}
      </div>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-backup-page': CentralBackupPage;
  }
}
