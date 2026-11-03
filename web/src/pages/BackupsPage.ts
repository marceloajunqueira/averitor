import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get, put } from '../api/client';
import type {
  Area,
  BackupAppSummary,
  BackupOverview,
  BackupStorage,
  Connection,
  Settings,
} from '../api/types';
import { bytesLabel } from '../components/bytes';
import { pageStyles, selectField, statCard, tableStyles } from '../components/ui';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';

const POLL_MS = 5000;

const when = (iso: string) => (iso ? new Date(iso).toLocaleString() : '—');

const STORAGES: BackupStorage[] = ['local', 'external', 'both'];

/** Backups de todos os apps (Governança): onde guardar, espaço ocupado e a lista de apps (cada um abre os seus backups). */
@customElement('backups-page')
export class BackupsPage extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    css`
      button.link {
        padding: 0;
        border: 0;
        background: none;
        color: var(--md-sys-color-primary);
        font: inherit;
        font-weight: 500;
        cursor: pointer;
        text-align: left;
      }
      button.link:hover {
        text-decoration: underline;
      }
      tbody tr.app {
        cursor: pointer;
      }
      td.num,
      th.num {
        text-align: right;
        white-space: nowrap;
      }
      .dest {
        max-width: 720px;
      }
    `,
  ];

  @state() private data: BackupOverview | null = null;
  @state() private settings: Settings | null = null;
  @state() private drives: Connection[] = [];
  @state() private areas = new Map<string, string>();
  @state() private storage: BackupStorage = 'local';
  @state() private connectionId = '';
  @state() private error = '';
  @state() private saved = false;
  @state() private filter = '';
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.loadAll();
    this.timer = window.setInterval(() => {
      if (this.data?.apps.some((a) => a.busy)) void this.loadOverview();
    }, POLL_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async loadAll(): Promise<void> {
    try {
      const [settings, drives, areas] = await Promise.all([
        get<Settings>('/api/v1/settings'),
        get<Connection[]>('/api/v1/connections?kind=backup'),
        get<Area[]>('/api/v1/areas'),
      ]);
      this.settings = settings;
      this.drives = drives.filter((c) => c.kind === 'backup');
      this.areas = new Map(areas.map((a) => [a.id, a.name]));
      this.storage = settings.backupStorage || 'local';
      this.connectionId = settings.backupConnectionId || this.drives[0]?.id || '';
      await this.loadOverview();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async loadOverview(): Promise<void> {
    try {
      this.data = await get<BackupOverview>('/api/v1/backups');
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async save(): Promise<void> {
    if (!this.settings) return;
    try {
      this.settings = await put<Settings>('/api/v1/settings', {
        ...this.settings,
        backupStorage: this.storage,
        backupConnectionId: this.connectionId,
      });
      this.error = '';
      this.saved = true;
      await this.loadOverview();
    } catch (e) {
      this.saved = false;
      this.error = errorMessage(e);
    }
  }

  private get needsDrive(): boolean {
    return this.storage !== 'local';
  }

  private get dirty(): boolean {
    const s = this.settings;
    if (!s) return false;
    return (
      this.storage !== (s.backupStorage || 'local') ||
      (this.needsDrive && this.connectionId !== s.backupConnectionId)
    );
  }

  /** Com o servidor desligado como destino, a cópia local só aparece se sobrou algo (por exemplo, a de antes de restaurar). */
  private showLocal(d: BackupOverview): boolean {
    return d.storage !== 'external' || d.localBytes > 0;
  }

  private open(a: BackupAppSummary): void {
    navigate(`/admin/apps/${a.appId}/backups`);
  }

  private renderDestination() {
    const noDrive = this.drives.length === 0;
    return html`
      <section class="card dest" aria-labelledby="dest-title">
        <h2 id="dest-title">${t('backups.dest_title')}</h2>
        <span class="muted">${t('backups.dest_hint')}</span>
        ${selectField(
          t('backups.dest_where'),
          this.storage,
          STORAGES.map((s) => [s, t(`backups.dest.${s}`)] as [string, string]),
          (v) => {
            this.storage = v as BackupStorage;
            this.saved = false;
          },
        )}
        ${
          this.needsDrive
            ? noDrive
              ? html`<p class="warning" role="status">
                  ${t('backups.dest_no_integration')}
                  <md-text-button @click=${() => navigate('/admin/integrations')}
                    >${t('backups.dest_open_integrations')}</md-text-button
                  >
                </p>`
              : selectField(
                  t('backups.dest_integration'),
                  this.connectionId,
                  this.drives.map((c) => [c.id, c.name] as [string, string]),
                  (v) => {
                    this.connectionId = v;
                    this.saved = false;
                  },
                )
            : nothing
        }
        <div class="toolbar">
          <md-filled-button
            ?disabled=${!this.dirty || (this.needsDrive && !this.connectionId)}
            @click=${() => void this.save()}
            >${t('common.save')}</md-filled-button
          >
          ${this.saved && !this.dirty ? html`<span class="ok" role="status">${t('common.saved')}</span>` : nothing}
          <md-text-button @click=${() => navigate('/admin/integrations')}
            >${t('backups.dest_manage')}</md-text-button
          >
        </div>
      </section>
    `;
  }

  private renderRow(a: BackupAppSummary) {
    const external = this.data!.storage !== 'local';
    const local = this.showLocal(this.data!);
    return html`<tr class="app" @click=${() => this.open(a)}>
      <td>
        <button class="link" @click=${(e: Event) => (e.stopPropagation(), this.open(a))}>${a.appName}</button>
      </td>
      <td>${this.areas.get(a.areaId) ?? '—'}</td>
      <td class="num">${a.count}</td>
      ${local ? html`<td class="num">${bytesLabel(a.localBytes)}</td>` : nothing}
      ${external ? html`<td class="num">${bytesLabel(a.externalBytes)}</td>` : nothing}
      <td>${when(a.lastAt)}</td>
      <td>
        ${
          a.busy
            ? html`<span class="chip busy">${t(`backups.busy_short_${a.busy}`)}</span>`
            : a.unavailable
              ? html`<span class="chip warn">${t('backups.unavailable')}</span>`
              : nothing
        }
      </td>
    </tr>`;
  }

  override render() {
    const d = this.data;
    if (!d) {
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`}`;
    }
    const external = d.storage !== 'local';
    const showLocal = this.showLocal(d);
    const q = this.filter.trim().toLowerCase();
    const apps = d.apps.filter((a) => !q || a.appName.toLowerCase().includes(q));
    return html`
      <h1>${t('backups.central_title')}</h1>
      <p class="hint">${t('backups.central_hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.renderDestination()}
      ${d.externalError ? html`<p class="warning" role="alert">${t('backups.external_error', { name: d.externalName || t('backups.external_default') })}</p>` : nothing}
      <div class="stats">
        ${statCard('apps', t('backups.stat_apps'), String(d.apps.length))}
        ${statCard('history', t('backups.stat_count'), String(d.count))}
        ${showLocal ? statCard('disk', t('backups.stat_local'), bytesLabel(d.localBytes), t('backups.stat_local_sub')) : nothing}
        ${
          external
            ? statCard('backup', t('backups.stat_external'), bytesLabel(d.externalBytes), d.externalName)
            : nothing
        }
      </div>
      <div class="filters">
        <input
          class="filter search"
          type="search"
          aria-label=${t('backups.search')}
          placeholder=${t('backups.search')}
          .value=${this.filter}
          @input=${(e: Event) => (this.filter = (e.target as HTMLInputElement).value)}
        />
        <md-text-button @click=${() => void this.loadOverview()}>${t('backups.refresh')}</md-text-button>
        <span class="count muted">${t('backups.apps_count', { n: apps.length })}</span>
      </div>
      ${
        apps.length === 0
          ? html`<p class="muted">${t('backups.no_apps')}</p>`
          : html`<div class="wrap">
              <table>
                <thead>
                  <tr>
                    <th>${t('backups.col_app')}</th>
                    <th>${t('backups.col_area')}</th>
                    <th class="num">${t('backups.col_count')}</th>
                    ${showLocal ? html`<th class="num">${t('backups.col_local')}</th>` : nothing}
                    ${external ? html`<th class="num">${t('backups.col_external')}</th>` : nothing}
                    <th>${t('backups.col_last')}</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  ${apps.map((a) => this.renderRow(a))}
                </tbody>
              </table>
            </div>`
      }
    `;
  }
}

registerRoute({ pattern: '/admin/backups', tag: 'backups-page', adminOnly: true });
