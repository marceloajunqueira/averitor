import { LitElement, css, html, nothing, type TemplateResult } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { ApiError, errorMessage, publishedBackups } from '../api/client';
import type {
  PublishedApp,
  PublishedAppDetail,
  PublishedBackup,
  PublishedCoverage,
  RestorePlan,
} from '../api/types';
import { withBase } from '../base';
import { t } from '../i18n';
import { bytesLabel } from './bytes';
import { meter, meterStyles } from './meter';
import { dialog, pageStyles, statCard, tableStyles } from './ui';
import { navigate } from '../router';

const POLL_MS = 3000;

const when = (iso: string) => (iso ? new Date(iso).toLocaleString() : '—');

const CHIP: Record<PublishedCoverage, string> = {
  full: 'ok',
  only_env: 'busy',
  none: 'warn',
  unmanaged: 'idle',
  pending: 'idle',
  stale: 'warn',
};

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
      ul.names {
        margin: 4px 0 0;
        padding-left: 20px;
        font-family: monospace;
      }
      .scroll {
        max-height: 40vh;
        overflow: auto;
      }
      md-dialog.wide {
        min-width: min(760px, 94vw);
      }
    `,
  ];

  @state() private data: Awaited<ReturnType<typeof publishedBackups.overview>> | null = null;
  @state() private error = '';
  @state() private info = '';
  @state() private unavailable = false;
  @state() private detail: PublishedAppDetail | null = null;
  @state() private detailApp: PublishedApp | null = null;
  @state() private plan: { app: PublishedApp; name: string; plan: RestorePlan } | null = null;
  @state() private limitEdit = '';
  @state() private canEditLimit = false;
  @state() private starting = false;
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => {
      if (this.data?.apps.some((a) => a.busy) || this.detail?.busy) void this.load();
    }, POLL_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      this.data = await publishedBackups.overview();
      if (this.detailApp) {
        this.detailApp = this.data.apps.find((a) => a.appId === this.detailApp?.appId) ?? null;
        if (this.detailApp) this.detail = await publishedBackups.app(this.detailApp.appId);
      }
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

  private async openDetail(a: PublishedApp): Promise<void> {
    try {
      this.detail = await publishedBackups.app(a.appId);
      this.detailApp = a;
      this.limitEdit = '';
      this.canEditLimit = (await publishedBackups.limits()).editable;
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private closeDetail(): void {
    this.detail = null;
    this.detailApp = null;
  }

  private async askRestore(app: PublishedApp, b: PublishedBackup): Promise<void> {
    try {
      this.plan = { app, name: b.name, plan: await publishedBackups.plan(app.appId, b.name) };
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async confirmRestore(): Promise<void> {
    const p = this.plan;
    if (!p) return;
    this.plan = null;
    await this.act(() => publishedBackups.restore(p.app.appId, p.name), t('pubbackup.restore_started', { app: p.app.appName }));
  }

  private async removeBackup(app: PublishedApp, b: PublishedBackup): Promise<void> {
    if (!confirm(t('pubbackup.delete_confirm', { when: when(b.at) }))) return;
    await this.act(() => publishedBackups.remove(app.appId, b.name));
  }

  private async saveLimit(app: PublishedApp, clear: boolean): Promise<void> {
    const gb = Number(this.limitEdit.replace(',', '.'));
    if (!clear && !(gb > 0)) return;
    if (await this.act(() => publishedBackups.saveAppLimit(app.appId, clear ? null : Math.round(gb * 1024 ** 3)))) this.limitEdit = '';
  }

  private status(a: PublishedApp): TemplateResult {
    const label = t(`pubbackup.coverage.${a.coverage}`);
    const reason = a.coverageReason ? t(`pubbackup.reason.${a.coverageReason}`) : '';
    // quem não está protegido vê também o que fazer: um texto por motivo (ou pela própria situação, sem motivo)
    const howto = a.coverage === 'full' ? '' : t(`pubbackup.howto.${a.coverageReason || a.coverage}`, { contact: this.data?.contact || t('volume_limit.contact_default') });
    return html`<span class="chip ${CHIP[a.coverage] ?? 'idle'}">${label}</span>${reason ? html`<span class="reason">${reason}</span>` : nothing}${howto
      ? html`<span class="reason">${howto}</span>`
      : nothing}`;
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

  private renderRow(a: PublishedApp) {
    const managed = a.coverage !== 'unmanaged';
    return html`<tr>
      <td>${a.appName}</td>
      <td>${this.status(a)}</td>
      <td>${this.last(a)}</td>
      <td>${managed ? this.usage(a) : nothing}</td>
      <td class="actions">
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
              >
              <md-text-button @click=${() => void this.openDetail(a)}>${t('pubbackup.details')}</md-text-button>`
          : nothing}
      </td>
    </tr>`;
  }

  private renderBackups(a: PublishedApp, d: PublishedAppDetail) {
    const list = d.backups ?? [];
    if (list.length === 0) return html`<p class="muted">${t('pubbackup.none')}</p>`;
    return html`<div class="scroll wrap">
      <table>
        <thead>
          <tr>
            <th>${t('pubbackup.col_when')}</th>
            <th>${t('pubbackup.col_kind')}</th>
            <th class="num">${t('pubbackup.col_size')}</th>
            <th>${t('pubbackup.col_where')}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          ${list.map(
            (b) => html`<tr>
              <td>${when(b.at)}</td>
              <td>${t(`pubbackup.kind.${b.kind}`)}</td>
              <td class="num">${bytesLabel(b.bytes)}</td>
              <td>${[b.local ? t('backups.dest.local') : '', b.external ? t('backups.dest.external') : ''].filter(Boolean).join(' + ')}</td>
              <td class="actions">
                <md-text-button ?disabled=${!!d.busy} @click=${() => void this.askRestore(a, b)}>${t('pubbackup.restore')}</md-text-button>
                <a href=${withBase(publishedBackups.downloadUrl(a.appId, b.name))} download>${t('pubbackup.download')}</a>
                <md-text-button ?disabled=${!!d.busy} @click=${() => void this.removeBackup(a, b)}>${t('common.delete')}</md-text-button>
              </td>
            </tr>`,
          )}
        </tbody>
      </table>
    </div>`;
  }

  private renderRuns(d: PublishedAppDetail) {
    if (d.runs.length === 0) return html`<p class="muted">${t('pubbackup.no_runs')}</p>`;
    return html`<div class="scroll wrap">
      <table>
        <thead>
          <tr>
            <th>${t('pubbackup.col_when')}</th>
            <th>${t('pubbackup.col_kind')}</th>
            <th>${t('pubbackup.col_result')}</th>
            <th class="num">${t('pubbackup.col_size')}</th>
          </tr>
        </thead>
        <tbody>
          ${d.runs.map(
            (r) => html`<tr>
              <td>${when(r.startedAt)}</td>
              <td>${t(`pubbackup.kind.${r.kind}`)}</td>
              <td>
                <span class="chip ${r.status === 'ok' ? 'ok' : r.status === 'failed' ? 'warn' : 'busy'}">${t(`pubbackup.run.${r.status}`)}</span>
                ${r.error ? html`<span class="reason">${r.error}</span>` : nothing}
              </td>
              <td class="num">${r.bytes ? bytesLabel(r.bytes) : '—'}</td>
            </tr>`,
          )}
        </tbody>
      </table>
    </div>`;
  }

  private renderLimit(a: PublishedApp) {
    return html`<h3>${t('pubbackup.limit_title')}</h3>
      <p class="muted">${t(`pubbackup.limit_from.${a.limitSource || 'default'}`, { limit: bytesLabel(a.limitBytes) })}</p>
      ${this.canEditLimit
        ? html`<div class="toolbar">
            <md-outlined-text-field
              label=${t('pubbackup.limit_gb')}
              type="number"
              min="0.1"
              step="0.5"
              .value=${this.limitEdit}
              @input=${(e: Event) => (this.limitEdit = (e.target as HTMLInputElement).value)}
            ></md-outlined-text-field>
            <md-filled-button ?disabled=${!(Number(this.limitEdit) > 0)} @click=${() => void this.saveLimit(a, false)}>${t('common.save')}</md-filled-button>
            ${a.limitSource === 'app'
              ? html`<md-text-button @click=${() => void this.saveLimit(a, true)}>${t('pubbackup.limit_clear')}</md-text-button>`
              : nothing}
          </div>`
        : html`<p class="muted">${t('pubbackup.limit_ask', { contact: this.data?.contact || t('volume_limit.contact_default') })}</p>`}`;
  }

  private renderDetail() {
    const a = this.detailApp;
    const d = this.detail;
    if (!a || !d) return nothing;
    return html`<md-dialog class="wide" open @closed=${(e: Event) => e.target === e.currentTarget && this.closeDetail()}>
      <div slot="headline">${t('pubbackup.detail_title', { app: a.appName })}</div>
      <div slot="content" class="dialog-body">
        ${d.destination ? html`<p class="muted">${t('backups.dest_summary', { where: d.destination })}</p>` : nothing}
        <h3>${t('pubbackup.backups_title')}</h3>
        ${this.renderBackups(a, d)}
        <h3>${t('pubbackup.runs_title')}</h3>
        ${this.renderRuns(d)} ${this.renderLimit(a)}
      </div>
      <div slot="actions"><md-text-button @click=${() => this.closeDetail()}>${t('common.close')}</md-text-button></div>
    </md-dialog>`;
  }

  private names(title: string, list: string[]) {
    return list.length
      ? html`<div><strong>${title}</strong> (${list.length})<ul class="names">${list.map((n) => html`<li>${n}</li>`)}</ul></div>`
      : nothing;
  }

  private renderPlan() {
    const p = this.plan;
    if (!p) return nothing;
    const { plan } = p;
    const missing = plan.mounts.filter((m) => m.match === 'missing');
    const blocked = missing.length > 0 || plan.overLimit;
    return dialog(
      t('pubbackup.restore_title', { app: p.app.appName, when: when(plan.backup.at) }),
      html`<p>${t('pubbackup.restore_warning')}</p>
        <div>
          <strong>${t('pubbackup.restore_data')}</strong>
          <ul class="names">
            ${plan.mounts.map((m) => html`<li>${m.mount} · ${bytesLabel(m.bytes)}${m.match === 'missing' ? ` · ${t('pubbackup.restore_missing')}` : ''}</li>`)}
          </ul>
        </div>
        ${this.names(t('pubbackup.restore_env_add'), plan.envAdd)} ${this.names(t('pubbackup.restore_env_change'), plan.envChange)}
        ${this.names(t('pubbackup.restore_env_remove'), plan.envRemove)}
        <p class="muted">${t('pubbackup.restore_pre')}</p>
        ${plan.canStop ? nothing : html`<p class="warning" role="alert">${t('pubbackup.restore_cannot_stop')}</p>`}
        ${missing.length ? html`<p class="error" role="alert">${t('pubbackup.restore_mounts_missing')}</p>` : nothing}
        ${plan.overLimit ? html`<p class="error" role="alert">${t('pubbackup.restore_over_limit')}</p>` : nothing}`,
      html`<md-text-button @click=${() => (this.plan = null)}>${t('common.cancel')}</md-text-button>
        <md-filled-button ?disabled=${blocked || !plan.canStop} @click=${() => void this.confirmRestore()}>${t('pubbackup.restore_confirm')}</md-filled-button>`,
      () => (this.plan = null),
    );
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
      ${this.renderDetail()} ${this.renderPlan()}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'published-backups-panel': PublishedBackupsPanel;
  }
}
