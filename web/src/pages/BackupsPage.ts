import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type { Area, BackupAllResult, BackupAppSummary, BackupOverview } from '../api/types';
import { bytesLabel } from '../components/bytes';
import '../components/InstanceBackupPanel';
import '../components/PublishedBackupsPanel';
import { pageStyles, statCard, tableStyles, tabStyles } from '../components/ui';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';

const POLL_MS = 5000;
type Tab = 'workspaces' | 'published' | 'averitor';

const when = (iso: string) => (iso ? new Date(iso).toLocaleString() : '—');

/** Backups de todos os apps (Governança): onde guardar, espaço ocupado e a lista de apps (cada um abre os seus backups). */
@customElement('backups-page')
export class BackupsPage extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    tabStyles,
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
    `,
  ];

  @state() private data: BackupOverview | null = null;
  @state() private areas = new Map<string, string>();
  @state() private error = '';
  @state() private filter = '';
  @state() private info = '';
  @state() private starting = false;
  @state() private tab: Tab = 'workspaces';
  /** O backup do Averitor só existe no standalone (a rota some no multi-tenant, onde a central cuida dele). */
  @state() private hasInstance = false;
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
      const areas = await get<Area[]>('/api/v1/areas');
      this.areas = new Map(areas.map((a) => [a.id, a.name]));
      await this.loadOverview();
      await this.probeInstance();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async probeInstance(): Promise<void> {
    try {
      await get('/api/v1/instance-backups');
      this.hasInstance = true;
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 404)) this.hasInstance = false;
    }
  }

  private get tabs(): Tab[] {
    return this.hasInstance ? ['workspaces', 'published', 'averitor'] : ['workspaces', 'published'];
  }

  private async loadOverview(): Promise<void> {
    try {
      this.data = await get<BackupOverview>('/api/v1/backups');
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  /** Com o servidor desligado como destino, a cópia local só aparece se sobrou algo (por exemplo, a de antes de restaurar). */
  private showLocal(d: BackupOverview): boolean {
    return d.storage !== 'external' || d.localBytes > 0;
  }

  private async backupAll(): Promise<void> {
    if (!confirm(t('backups.create_all_confirm'))) return;
    this.starting = true;
    try {
      const r = await post<BackupAllResult>('/api/v1/backups');
      this.info = t('backups.create_all_started', { started: r.started, skipped: r.skipped });
      this.error = '';
      await this.loadOverview();
    } catch (e) {
      this.info = '';
      this.error = errorMessage(e);
    } finally {
      this.starting = false;
    }
  }

  /** Setas, Home e End trocam de aba (padrão WAI-ARIA de abas). */
  private readonly tabKey = (e: KeyboardEvent): void => {
    const tabs = this.tabs;
    const i = tabs.indexOf(this.tab);
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    this.tab = tabs[(next + tabs.length) % tabs.length]!;
    void this.updateComplete.then(() => this.renderRoot.querySelector<HTMLElement>(`#tab-${this.tab}`)?.focus());
  };

  private open(a: BackupAppSummary): void {
    navigate(`/admin/apps/${a.appId}/backups`);
  }

  private renderDestination(d: BackupOverview) {
    const where = d.externalName
      ? `${t(`backups.dest.${d.storage}`)} (${d.externalName})`
      : t(`backups.dest.${d.storage}`);
    return html`<div class="toolbar">
        <span class="muted">${t('backups.dest_summary', { where })}</span>
        <md-text-button @click=${() => navigate('/admin/settings?tab=backups')}
          >${t('backups.dest_change')}</md-text-button
        >
        <span class="grow"></span>
        <md-filled-button ?disabled=${this.starting} @click=${() => void this.backupAll()}
          >${t('backups.create_all')}</md-filled-button
        >
      </div>
      ${this.info ? html`<p class="ok" role="status">${this.info}</p>` : nothing}`;
  }

  private renderRow(a: BackupAppSummary) {
    const external = this.data!.storage !== 'local';
    const local = this.showLocal(this.data!);
    return html`<tr class="app" @click=${() => this.open(a)}>
      <td>
        <button class="link" @click=${(e: Event) => (e.stopPropagation(), this.open(a))}>
          ${a.appName}
        </button>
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
            : a.lastError
              ? html`<span class="chip warn" title=${a.lastError}>${t('backups.failed')}</span>`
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
      <div class="tabs" role="tablist" aria-label=${t('backups.central_title')} @keydown=${this.tabKey}>
        ${this.tabs.map(
          (k) =>
            html`<button
              role="tab"
              id=${`tab-${k}`}
              aria-selected=${this.tab === k ? 'true' : 'false'}
              aria-controls="panel"
              tabindex=${this.tab === k ? '0' : '-1'}
              @click=${() => (this.tab = k)}
            >
              ${t(`backups.tab.${k}`)}
            </button>`,
        )}
      </div>
      <div role="tabpanel" id="panel" aria-labelledby=${`tab-${this.tab}`}>
        ${this.tab === 'published'
          ? html`<published-backups-panel></published-backups-panel>`
          : this.tab === 'averitor'
            ? html`<instance-backup-panel></instance-backup-panel>`
            : html`
      ${this.renderDestination(d)}
      ${d.externalError ? html`<p class="warning" role="alert">${t('backups.external_error', { name: d.externalName || t('backups.external_default') })}</p>` : nothing}
      <div class="stats">
        ${statCard('apps', t('backups.stat_apps'), String(d.apps.length))}
        ${statCard('history', t('backups.stat_count'), String(d.count))}
        ${showLocal ? statCard('disk', t('backups.stat_local'), bytesLabel(d.localBytes), t('backups.stat_local_sub')) : nothing}
        ${
          external
            ? statCard(
                'backup',
                t('backups.stat_external'),
                bytesLabel(d.externalBytes),
                d.externalName,
              )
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
        <md-text-button @click=${() => void this.loadOverview()}
          >${t('backups.refresh')}</md-text-button
        >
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
`}
      </div>
    `;
  }
}

registerRoute({ pattern: '/admin/backups', tag: 'backups-page', adminOnly: true });
