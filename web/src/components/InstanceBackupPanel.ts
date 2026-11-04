import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type { CentralBackup, InstanceBackupListing } from '../api/types';
import { bytesLabel } from './bytes';
import { pageStyles, statCard, tableStyles } from './ui';
import { t } from '../i18n';

const POLL_MS = 3000;

const when = (iso: string) => (iso ? new Date(iso).toLocaleString() : '—');

/**
 * Backup do próprio Averitor: lista, destino e "fazer agora". Serve ao portal (standalone: GET/POST /api/v1/instance-backups, que
 * não existe no multi-tenant e some da tela) e à central (GET /api/v1/central/backup devolve { settings, listing }).
 */
@customElement('instance-backup-panel')
export class InstanceBackupPanel extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    css`
      td.num,
      th.num {
        text-align: right;
        white-space: nowrap;
      }
    `,
  ];

  /** Rota que devolve a listagem (no central, o objeto traz também as configurações). */
  @property({ attribute: 'list-url' }) listUrl = '/api/v1/instance-backups';
  @property({ attribute: 'run-url' }) runUrl = '/api/v1/instance-backups';
  @property({ type: Boolean }) central = false;

  @state() private data: InstanceBackupListing | null = null;
  @state() private unavailable = false;
  @state() private error = '';
  @state() private info = '';
  @state() private starting = false;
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

  /** Recarrega a lista; quem usa a central também precisa saber das configurações. */
  async reload(): Promise<void> {
    await this.load();
  }

  private async load(): Promise<void> {
    try {
      if (this.central) {
        this.data = (await get<CentralBackup>(this.listUrl)).listing;
      } else {
        this.data = await get<InstanceBackupListing>(this.listUrl);
      }
      this.error = '';
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) this.unavailable = true;
      else this.error = errorMessage(e);
    }
  }

  private async run(): Promise<void> {
    if (!confirm(t('instance_backup.run_confirm'))) return;
    this.starting = true;
    try {
      await post(this.runUrl);
      this.info = t('instance_backup.started');
      this.error = '';
      await this.load();
    } catch (e) {
      this.info = '';
      this.error = errorMessage(e);
    } finally {
      this.starting = false;
    }
  }

  override render() {
    if (this.unavailable) return nothing;
    const d = this.data;
    if (!d) return this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing;
    const list = d.backups ?? [];
    const external = d.storage !== 'local';
    const showLocal = d.storage !== 'external' || d.localBytes > 0;
    const where = d.externalName
      ? `${t(`backups.dest.${d.storage}`)} (${d.externalName})`
      : t(`backups.dest.${d.storage}`);
    return html`
      <h2>${t('instance_backup.title')}</h2>
      <p class="hint">
        ${t(this.central ? 'instance_backup.hint_central' : 'instance_backup.hint')}
      </p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.info ? html`<p class="ok" role="status">${this.info}</p>` : nothing}
      ${
        d.lastError
          ? html`<p class="warning" role="alert">
              ${t('instance_backup.last_error', { when: when(d.lastErrorAt), reason: d.lastError })}
            </p>`
          : nothing
      }
      ${
        d.externalError
          ? html`<p class="warning" role="alert">
              ${t('backups.external_error', { name: d.externalName || t('backups.external_default') })}
            </p>`
          : nothing
      }
      <div class="toolbar">
        <span class="muted">${t('backups.dest_summary', { where })}</span>
        <span class="grow"></span>
        <md-filled-button ?disabled=${this.starting || d.busy} @click=${() => void this.run()}
          >${d.busy ? t('instance_backup.running') : t('instance_backup.run')}</md-filled-button
        >
      </div>
      <div class="stats">
        ${statCard('history', t('backups.stat_count'), String(list.length))}
        ${showLocal ? statCard('disk', t('backups.stat_local'), bytesLabel(d.localBytes)) : nothing}
        ${external ? statCard('backup', t('backups.stat_external'), bytesLabel(d.externalBytes), d.externalName) : nothing}
      </div>
      ${
        list.length === 0
          ? html`<p class="muted">${t('instance_backup.none')}</p>`
          : html`<div class="wrap">
              <table>
                <thead>
                  <tr>
                    <th>${t('backups.col_date')}</th>
                    <th>${t('backups.col_kind')}</th>
                    <th class="num">${t('backups.col_size')}</th>
                    <th>${t('backups.col_where')}</th>
                  </tr>
                </thead>
                <tbody>
                  ${list.map(
                    (b) =>
                      html`<tr>
                        <td>${when(b.createdAt)}</td>
                        <td>${t(`backups.kind.${b.kind}`)}</td>
                        <td class="num">${bytesLabel(b.sizeBytes)}</td>
                        <td>
                          ${[
                            b.local ? t('backups.where_local') : '',
                            b.external ? t('backups.where_external') : '',
                          ]
                            .filter(Boolean)
                            .join(' + ')}
                        </td>
                      </tr>`,
                  )}
                </tbody>
              </table>
            </div>`
      }
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'instance-backup-panel': InstanceBackupPanel;
  }
}
