import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, del, errorMessage, get, post } from '../api/client';
import type { BackupInfo, BackupListing, PublishedAppDetail } from '../api/types';
import '../components/PublishedAppBackups';
import { iconButton, pageStyles, statCard, tabStyles } from '../components/ui';
import { bytesLabel } from '../components/bytes';
import { t } from '../i18n';
import { cameFrom, navigate, registerRoute } from '../router';

const POLL_MS = 3000;

const when = (iso: string) => new Date(iso).toLocaleString();

/** Backups da pasta de dados de um app: lista, backup manual, restauração e exclusão (admin). */
@customElement('app-backups-page')
export class AppBackupsPage extends LitElement {
  static override styles = [
    pageStyles,
    tabStyles,
    css`
      table {
        width: 100%;
        border-collapse: collapse;
      }
      th,
      td {
        padding: 10px 12px;
        text-align: left;
        border-bottom: 1px solid var(--md-sys-color-outline-variant);
      }
      th {
        font-weight: 500;
        color: var(--md-sys-color-on-surface-variant);
        font-size: 0.8rem;
      }
      td.actions {
        text-align: right;
        white-space: nowrap;
      }
    `,
  ];

  @property({ attribute: false }) params: Record<string, string> = {};

  @state() private data: BackupListing | null = null;
  @state() private error = '';
  @state() private info = '';
  @state() private tab: 'workspaces' | 'published' = new URLSearchParams(location.search).get('tab') === 'published' ? 'published' : 'workspaces';
  /** A aba dos apps publicados só existe para o admin e para app com publicação gerenciada pelo Averitor. */
  @state() private hasPublished = false;
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    void this.probePublished();
    this.timer = window.setInterval(() => {
      if (this.data?.busy) void this.load();
    }, POLL_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async probePublished(): Promise<void> {
    try {
      const p = await get<PublishedAppDetail>(`/api/v1/apps/${this.params.id}/published-backups`);
      this.hasPublished = p.coverage !== 'unmanaged';
    } catch {
      this.hasPublished = false; // 403 (admin de área) ou 404: sem a aba
    }
  }

  private readonly tabKey = (e: KeyboardEvent): void => {
    const tabs = ['workspaces', 'published'] as const;
    const i = tabs.indexOf(this.tab);
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    this.tab = tabs[(next + tabs.length) % tabs.length]!;
    void this.updateComplete.then(() => this.renderRoot.querySelector<HTMLElement>(`#tab-${this.tab}`)?.focus());
  };

  private get base(): string {
    return `/api/v1/apps/${this.params.id}/backups`;
  }

  /** Volta à página central quando foi de lá que a pessoa veio; senão, à lista de apps. */
  private get back(): { path: string; label: string } {
    return cameFrom()?.startsWith('/admin/backups')
      ? { path: '/admin/backups', label: t('backups.back_all') }
      : { path: '/admin/apps', label: t('backups.back') };
  }

  /** Diz o que o app está fazendo agora; no envio e no download mostra o andamento. */
  private busyText(d: BackupListing): string {
    if (!d.step) return t(`backups.busy_${d.busy}`);
    if ((d.step === 'upload' || d.step === 'download') && d.total > 0) {
      const pct = Math.min(100, Math.floor((d.done / d.total) * 100));
      return t(`backups.step_${d.step}_progress`, {
        name: d.externalName || t('backups.external_default'),
        done: bytesLabel(d.done),
        total: bytesLabel(d.total),
        pct,
      });
    }
    return t(`backups.step_${d.step}`, { name: d.externalName || t('backups.external_default') });
  }

  private async load(): Promise<void> {
    try {
      this.data = await get<BackupListing>(this.base);
      this.error = '';
    } catch (e) {
      this.error = e instanceof ApiError && e.status === 404 ? t('log.not_found') : errorMessage(e);
    }
  }

  private async act(run: () => Promise<unknown>, started = false): Promise<void> {
    try {
      await run();
      this.error = '';
      this.info = started ? t('backups.started') : '';
      await this.load();
    } catch (e) {
      this.info = '';
      this.error = errorMessage(e);
    }
  }

  private restore(b: BackupInfo): void {
    if (!confirm(t('backups.restore_confirm', { when: when(b.createdAt) }))) return;
    void this.act(() => post(`${this.base}/${b.name}/restore`), true);
  }

  private removeBackup(b: BackupInfo): void {
    const key = b.external ? 'backups.delete_confirm_external' : 'backups.delete_confirm';
    if (!confirm(t(key, { when: when(b.createdAt), name: this.data?.externalName ?? '' }))) return;
    void this.act(() => del(`${this.base}/${b.name}`));
  }

  override render() {
    const d = this.data;
    if (!d) {
      return html`${
        this.error
          ? html`<p class="error" role="alert">${this.error}</p>
              <md-text-button @click=${() => navigate(this.back.path)}
                >${this.back.label}</md-text-button
              >`
          : html`<p class="muted">${t('app.loading')}</p>`
      }`;
    }
    const tab = this.hasPublished ? this.tab : 'workspaces';
    const busy = d.busy !== '';
    const external = d.storage !== 'local';
    const showLocal = d.storage !== 'external' || d.localBytes > 0;
    return html`
      <div class="toolbar">
        <md-text-button @click=${() => navigate(this.back.path)}>${this.back.label}</md-text-button>
      </div>
      <h1>${t('backups.title', { name: d.appName })}</h1>
      ${this.hasPublished
        ? html`<div class="tabs" role="tablist" aria-label=${t('backups.title', { name: d.appName })} @keydown=${this.tabKey}>
            ${(['workspaces', 'published'] as const).map(
              (k) =>
                html`<button
                  role="tab"
                  id=${`tab-${k}`}
                  aria-selected=${tab === k ? 'true' : 'false'}
                  aria-controls="panel"
                  tabindex=${tab === k ? '0' : '-1'}
                  @click=${() => (this.tab = k)}
                >
                  ${t(`backups.tab.${k}`)}
                </button>`,
            )}
          </div>`
        : nothing}
      <div role="tabpanel" id="panel" aria-labelledby=${`tab-${tab}`}>
      ${tab === 'published'
        ? html`<published-app-backups app-id=${this.params.id ?? ''} app-name=${d.appName}></published-app-backups>`
        : html`
      <p class="hint">${t('backups.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${d.externalError ? html`<p class="warning" role="alert">${t('backups.external_error', { name: d.externalName || t('backups.external_default') })}</p>` : nothing}
      <div class="stats">
        ${statCard('history', t('backups.stat_count'), String(d.backups.length))}
        ${showLocal ? statCard('disk', t('backups.stat_local'), bytesLabel(d.localBytes), t('backups.stat_local_sub')) : nothing}
        ${external ? statCard('backup', t('backups.stat_external'), bytesLabel(d.externalBytes), d.externalName) : nothing}
        ${statCard('chart', t('backups.stat_total'), bytesLabel(d.localBytes + d.externalBytes), external ? t(`backups.dest.${d.storage}`) : '')}
      </div>
      ${this.info && !busy ? html`<p class="ok" role="status">${this.info}</p>` : nothing}
      ${busy ? html`<p class="muted" role="status">${this.busyText(d)}</p>` : nothing}
      ${
        d.lastError && !busy
          ? html`<p class="warning" role="alert">
              ${t('backups.last_error', { when: when(d.lastErrorAt), message: d.lastError })}
            </p>`
          : nothing
      }
      <div class="toolbar">
        <md-filled-button
          ?disabled=${busy}
          @click=${() => void this.act(() => post(this.base), true)}
          >${t('backups.create')}</md-filled-button
        >
        <md-text-button @click=${() => void this.load()}>${t('backups.refresh')}</md-text-button>
      </div>
      ${
        d.backups.length === 0
          ? html`<p class="muted">${t('backups.empty')}</p>`
          : html`<table>
              <thead>
                <tr>
                  <th>${t('backups.col_date')}</th>
                  <th>${t('backups.col_kind')}</th>
                  <th>${t('backups.col_size')}</th>
                  <th>${t('backups.col_where')}</th>
                  <th></th>
                </tr>
              </thead>
              <tbody>
                ${d.backups.map(
                  (b) =>
                    html`<tr>
                      <td>${when(b.createdAt)}</td>
                      <td><span class="chip">${t(`backups.kind.${b.kind}`)}</span></td>
                      <td>${bytesLabel(b.sizeBytes)}</td>
                      <td>
                        ${b.local ? html`<span class="chip">${t('backups.where_local')}</span> ` : nothing}
                        ${b.external ? html`<span class="chip ok">${d.externalName || t('backups.external_default')}</span>` : nothing}
                      </td>
                      <td class="actions">
                        ${iconButton('history', t('backups.restore'), () => this.restore(b), { disabled: busy, caption: t('backups.restore') })}
                        ${iconButton('trash', t('backups.delete'), () => this.removeBackup(b), { disabled: busy, cls: 'danger' })}
                      </td>
                    </tr>`,
                )}
              </tbody>
            </table>`
      }
      `}
      </div>
    `;
  }
}

registerRoute({
  pattern: '/admin/apps/:id/backups',
  tag: 'app-backups-page',
  adminOnly: true,
  areaAdmin: true,
});
