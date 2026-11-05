import { LitElement, css, html, nothing, type TemplateResult } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, publishedBackups } from '../api/client';
import type { PublishedApp, PublishedBackup } from '../api/types';
import { t } from '../i18n';
import { bytesLabel } from './bytes';
import { meter, meterStyles } from './meter';
import { coverageBadge } from './published-status';
import { pageStyles, statCard, tableStyles } from './ui';
import { navigate } from '../router';

const POLL_MS = 3000;

const when = (iso: string) => (iso ? new Date(iso).toLocaleString() : '—');

/**
 * Backup dos apps publicados (Governança → Backups): situação de cada app, "fazer backup agora", liga/desliga, os backups de cada um
 * (restaurar com o plano antes, baixar, apagar) e o histórico de execuções. Para quem usa, os volumes persistentes são "dados do app".
 */
@customElement('published-backups-panel')
export class PublishedBackupsPanel extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    meterStyles,
    css`
      td.num,
      th.num {
        text-align: right;
        white-space: nowrap;
      }
      .reason {
        display: block;
        color: var(--md-sys-color-on-surface-variant);
        font-size: 0.8rem;
        margin-top: 2px;
      }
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
    `,
  ];

  @state() private data: Awaited<ReturnType<typeof publishedBackups.overview>> | null = null;
  @state() private error = '';
  @state() private info = '';
  @state() private unavailable = false;
  @state() private starting = false;
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => {
      if (this.data?.apps.some((a) => a.busy)) void this.load();
    }, POLL_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      this.data = await publishedBackups.overview();
      this.error = '';
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) this.unavailable = true;
      else this.error = errorMessage(e);
    }
  }

  private async act(fn: () => Promise<unknown>, ok = ''): Promise<boolean> {
    try {
      await fn();
      this.info = ok;
      this.error = '';
      await this.load();
      return true;
    } catch (e) {
      this.info = '';
      this.error = errorMessage(e);
      return false;
    }
  }

  private async backupAll(): Promise<void> {
    if (!confirm(t('pubbackup.create_all_confirm'))) return;
    this.starting = true;
    try {
      const res = await publishedBackups.backupAll();
      await this.load();
      this.info = t('pubbackup.create_all_started', { started: res.started, skipped: res.skipped });
      this.error = '';
    } catch (e) {
      this.info = '';
      this.error = errorMessage(e);
    } finally {
      this.starting = false;
    }
  }

  private backupNow(a: PublishedApp): void {
    void this.act(() => publishedBackups.backupNow(a.appId), t('pubbackup.started', { app: a.appName }));
  }

  private toggle(a: PublishedApp, enabled: boolean): void {
    void this.act(() => publishedBackups.setEnabled(a.appId, enabled));
  }

  private status(a: PublishedApp): TemplateResult {
    return coverageBadge(a.coverage, a.coverageReason, this.data?.contact ?? '');
  }

  private last(a: PublishedApp): TemplateResult {
    if (a.busy) {
      const step = a.step ? ` · ${t(`pubbackup.step.${a.step}`)}` : '';
      return html`<span class="chip busy" role="status">${t(`backups.busy_short_${a.busy}`)}${step}</span>`;
    }
    return html`${when(a.lastOkAt)}${a.lastError
      ? html`<span class="reason" role="alert">${t('pubbackup.last_error', { when: when(a.lastErrorAt), reason: a.lastError })}</span>`
      : nothing}`;
  }

  private usage(a: PublishedApp): TemplateResult {
    if (a.volumesBytes === null) return html`<span class="muted">—</span>`;
    return meter({
      label: t('pubbackup.col_data'),
      text: `${bytesLabel(a.volumesBytes)} / ${bytesLabel(a.limitBytes)}`,
      fraction: a.limitBytes > 0 ? a.volumesBytes / a.limitBytes : undefined,
      showState: true,
    });
  }

  /** Abre os backups do app (a aba "Apps publicados" da página de backups dele). */
  private open(a: PublishedApp): void {
    navigate(`/admin/apps/${a.appId}/backups?tab=published`);
  }

  private renderRow(a: PublishedApp) {
    const managed = a.coverage !== 'unmanaged';
    return html`<tr class=${managed ? 'app' : ''} @click=${() => managed && this.open(a)}>
      <td>
        ${managed
          ? html`<button class="link" @click=${(e: Event) => (e.stopPropagation(), this.open(a))}>${a.appName}</button>`
          : a.appName}
      </td>
      <td>${this.status(a)}</td>
      <td>${this.last(a)}</td>
      <td>${managed ? this.usage(a) : nothing}</td>
      <td class="actions" @click=${(e: Event) => e.stopPropagation()}>
        ${managed
          ? html`<label class="muted"
                ><md-switch
                  .selected=${a.enabled}
                  aria-label=${t('pubbackup.toggle', { app: a.appName })}
                  @change=${(e: Event) => this.toggle(a, (e.target as HTMLInputElement & { selected: boolean }).selected)}
                ></md-switch
              ></label>
              <md-text-button ?disabled=${!a.enabled || !!a.busy} @click=${() => this.backupNow(a)}
                >${t('pubbackup.backup_now')}</md-text-button
              >`
          : nothing}
      </td>
    </tr>`;
  }

  /** Destino, botão de backup de tudo e os totais (quantos backups e quanto espaço ocupam). */
  private renderSummary(d: NonNullable<PublishedBackupsPanel['data']>) {
    const all = d.apps.flatMap((a) => a.backups ?? []);
    const sum = (f: (b: PublishedBackup) => boolean) => all.filter(f).reduce((n, b) => n + b.bytes, 0);
    const localBytes = sum((b) => b.local);
    const externalBytes = sum((b) => b.external);
    const external = d.storage !== 'local';
    const showLocal = d.storage !== 'external' || localBytes > 0;
    const where = d.destination ? `${t(`backups.dest.${d.storage}`)} (${d.destination})` : t(`backups.dest.${d.storage}`);
    const protectable = d.apps.filter((a) => a.coverage !== 'unmanaged');
    return html`<div class="toolbar">
        <span class="muted">${t('backups.dest_summary', { where })}</span>
        <md-text-button @click=${() => navigate('/admin/settings?tab=backups')}>${t('backups.dest_change')}</md-text-button>
        <span class="grow"></span>
        <md-filled-button ?disabled=${this.starting || protectable.length === 0} @click=${() => void this.backupAll()}
          >${t('backups.create_all')}</md-filled-button
        >
      </div>
      <div class="stats">
        ${statCard('apps', t('backups.stat_apps'), String(protectable.length))}
        ${statCard('history', t('backups.stat_count'), String(all.length))}
        ${showLocal ? statCard('disk', t('backups.stat_local'), bytesLabel(localBytes), t('backups.stat_local_sub')) : nothing}
        ${external ? statCard('backup', t('backups.stat_external'), bytesLabel(externalBytes), d.destination) : nothing}
      </div>`;
  }

  override render() {
    if (this.unavailable) return nothing;
    const d = this.data;
    return html`
      <h2>${t('pubbackup.title')}</h2>
      <p class="hint">${t('pubbackup.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.info ? html`<p class="ok" role="status">${this.info}</p>` : nothing}
      ${d ? this.renderSummary(d) : nothing}
      ${!d
        ? this.error
          ? nothing
          : html`<p class="muted">${t('app.loading')}</p>`
        : d.apps.length === 0
          ? html`<p class="muted">${t('pubbackup.empty')}</p>`
          : html`<div class="wrap">
              <table>
                <thead>
                  <tr>
                    <th>${t('backups.col_app')}</th>
                    <th>${t('pubbackup.col_status')}</th>
                    <th>${t('pubbackup.col_last')}</th>
                    <th>${t('pubbackup.col_data')}</th>
                    <th></th>
                  </tr>
                </thead>
                <tbody>
                  ${d.apps.map((a) => this.renderRow(a))}
                </tbody>
              </table>
            </div>`}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'published-backups-panel': PublishedBackupsPanel;
  }
}
