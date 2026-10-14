import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, del, errorMessage, get, post } from '../api/client';
import type { BackupInfo, BackupListing } from '../api/types';
import { iconButton, pageStyles } from '../components/ui';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';

const POLL_MS = 3000;

const when = (iso: string) => new Date(iso).toLocaleString();

const size = (bytes: number) => {
  if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
  if (bytes < 1024 ** 3) return `${(bytes / 1024 ** 2).toLocaleString(undefined, { maximumFractionDigits: 1 })} MB`;
  return `${(bytes / 1024 ** 3).toLocaleString(undefined, { maximumFractionDigits: 2 })} GB`;
};

/** Backups da pasta de dados de um app: lista, backup manual, restauração e exclusão (admin). */
@customElement('app-backups-page')
export class AppBackupsPage extends LitElement {
  static override styles = [
    pageStyles,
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
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => {
      if (this.data?.busy) void this.load();
    }, POLL_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private get base(): string {
    return `/api/v1/apps/${this.params.id}/backups`;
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
    if (!confirm(t('backups.delete_confirm', { when: when(b.createdAt) }))) return;
    void this.act(() => del(`${this.base}/${b.name}`));
  }

  override render() {
    const d = this.data;
    if (!d) {
      return html`${
        this.error
          ? html`<p class="error" role="alert">${this.error}</p>
              <md-text-button @click=${() => navigate('/admin/apps')}
                >${t('backups.back')}</md-text-button
              >`
          : html`<p class="muted">${t('app.loading')}</p>`
      }`;
    }
    const busy = d.busy !== '';
    return html`
      <div class="toolbar">
        <md-text-button @click=${() => navigate('/admin/apps')}>${t('backups.back')}</md-text-button>
      </div>
      <h1>${t('backups.title', { name: d.appName })}</h1>
      <p class="hint">${t('backups.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.info && !busy ? html`<p class="ok" role="status">${this.info}</p>` : nothing}
      ${busy ? html`<p class="muted" role="status">${t(`backups.busy_${d.busy}`)}</p>` : nothing}
      <div class="toolbar">
        <md-filled-button ?disabled=${busy} @click=${() => void this.act(() => post(this.base), true)}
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
                  <th></th>
                </tr>
              </thead>
              <tbody>
                ${d.backups.map(
                  (b) => html`<tr>
                    <td>${when(b.createdAt)}</td>
                    <td><span class="chip">${t(`backups.kind.${b.kind}`)}</span></td>
                    <td>${size(b.sizeBytes)}</td>
                    <td class="actions">
                      ${iconButton('history', t('backups.restore'), () => this.restore(b), { disabled: busy, caption: t('backups.restore') })}
                      ${iconButton('trash', t('backups.delete'), () => this.removeBackup(b), { disabled: busy, cls: 'danger' })}
                    </td>
                  </tr>`,
                )}
              </tbody>
            </table>`
      }
    `;
  }
}

registerRoute({ pattern: '/admin/apps/:id/backups', tag: 'app-backups-page', adminOnly: true, areaAdmin: true });
