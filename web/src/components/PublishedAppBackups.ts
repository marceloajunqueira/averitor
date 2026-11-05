import { LitElement, css, html, nothing, type TemplateResult } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { errorMessage, publishedBackups } from '../api/client';
import type { PublishedAppDetail, PublishedBackup, RestorePlan } from '../api/types';
import { withBase } from '../base';
import { t } from '../i18n';
import { bytesLabel } from './bytes';
import { meter, meterStyles } from './meter';
import { coverageBadge } from './published-status';
import { dialog, pageStyles, statCard, tableStyles } from './ui';

const POLL_MS = 3000;

const when = (iso: string) => (iso ? new Date(iso).toLocaleString() : '—');

/**
 * Backups de um app publicado (aba "Apps publicados" da página de backups do app): situação, backup agora, liga/desliga, a lista de
 * backups (restaurar com o plano antes, baixar, apagar), o histórico de execuções (90 dias) e o limite de tamanho dos dados.
 */
@customElement('published-app-backups')
export class PublishedAppBackups extends LitElement {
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
        max-height: 50vh;
        overflow: auto;
      }
      h3 {
        margin: 24px 0 8px;
        font-weight: 500;
        font-size: 1.05rem;
      }
    `,
  ];

  @property({ attribute: 'app-id' }) appId = '';
  @property({ attribute: 'app-name' }) appName = '';

  @state() private d: PublishedAppDetail | null = null;
  @state() private error = '';
  @state() private info = '';
  @state() private plan: { name: string; plan: RestorePlan } | null = null;
  @state() private limitEdit = '';
  @state() private canEditLimit = false;
  @state() private contact = '';
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    void publishedBackups
      .limits()
      .then((l) => ((this.canEditLimit = l.editable), (this.contact = l.contact)))
      .catch(() => undefined);
    this.timer = window.setInterval(() => {
      if (this.d?.busy) void this.load();
    }, POLL_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      this.d = await publishedBackups.app(this.appId);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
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

  private async askRestore(b: PublishedBackup): Promise<void> {
    try {
      this.plan = { name: b.name, plan: await publishedBackups.plan(this.appId, b.name) };
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async confirmRestore(): Promise<void> {
    const p = this.plan;
    if (!p) return;
    this.plan = null;
    await this.act(() => publishedBackups.restore(this.appId, p.name), t('pubbackup.restore_started', { app: this.appName }));
  }

  private async removeBackup(b: PublishedBackup): Promise<void> {
    if (!confirm(t('pubbackup.delete_confirm', { when: when(b.at) }))) return;
    await this.act(() => publishedBackups.remove(this.appId, b.name));
  }

  private async saveLimit(clear: boolean): Promise<void> {
    const gb = Number(this.limitEdit.replace(',', '.'));
    if (!clear && !(gb > 0)) return;
    if (await this.act(() => publishedBackups.saveAppLimit(this.appId, clear ? null : Math.round(gb * 1024 ** 3)))) this.limitEdit = '';
  }

  private names(title: string, list: string[]) {
    return list.length ? html`<div><strong>${title}</strong> (${list.length})<ul class="names">${list.map((n) => html`<li>${n}</li>`)}</ul></div>` : nothing;
  }

  private renderPlan() {
    const p = this.plan;
    if (!p) return nothing;
    const { plan } = p;
    const missing = plan.mounts.filter((m) => m.match === 'missing');
    const blocked = missing.length > 0 || plan.overLimit;
    return dialog(
      t('pubbackup.restore_title', { app: this.appName, when: when(plan.backup.at) }),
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

  private renderBackups(d: PublishedAppDetail): TemplateResult {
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
                <md-text-button ?disabled=${!!d.busy} @click=${() => void this.askRestore(b)}>${t('pubbackup.restore')}</md-text-button>
                <a href=${withBase(publishedBackups.downloadUrl(this.appId, b.name))} download>${t('pubbackup.download')}</a>
                <md-text-button ?disabled=${!!d.busy} @click=${() => void this.removeBackup(b)}>${t('common.delete')}</md-text-button>
              </td>
            </tr>`,
          )}
        </tbody>
      </table>
    </div>`;
  }

  private renderRuns(d: PublishedAppDetail): TemplateResult {
    const runs = d.runs ?? [];
    if (runs.length === 0) return html`<p class="muted">${t('pubbackup.no_runs')}</p>`;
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
          ${runs.map(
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

  private renderLimit(d: PublishedAppDetail): TemplateResult {
    return html`<h3>${t('pubbackup.limit_title')}</h3>
      <p class="muted">${t(`pubbackup.limit_from.${d.limitSource || 'default'}`, { limit: bytesLabel(d.limitBytes) })}</p>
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
            <md-filled-button ?disabled=${!(Number(this.limitEdit) > 0)} @click=${() => void this.saveLimit(false)}>${t('common.save')}</md-filled-button>
            ${d.limitSource === 'app'
              ? html`<md-text-button @click=${() => void this.saveLimit(true)}>${t('pubbackup.limit_clear')}</md-text-button>`
              : nothing}
          </div>`
        : html`<p class="muted">${t('pubbackup.limit_ask', { contact: this.contact || t('volume_limit.contact_default') })}</p>`}`;
  }

  override render() {
    const d = this.d;
    if (!d) return this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`;
    const backups = d.backups ?? [];
    const sum = (f: (b: PublishedBackup) => boolean) => backups.filter(f).reduce((n, b) => n + b.bytes, 0);
    const localBytes = sum((b) => b.local);
    const externalBytes = sum((b) => b.external);
    const external = d.storage !== 'local';
    const showLocal = d.storage !== 'external' || localBytes > 0;
    const busy = d.busy !== '';
    const step = d.step ? ` · ${t(`pubbackup.step.${d.step}`)}` : '';
    return html`
      <p class="hint">${t('pubbackup.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="toolbar">${coverageBadge(d.coverage, d.coverageReason, this.contact)}</div>
      <div class="stats">
        ${statCard('history', t('backups.stat_count'), String(backups.length))}
        ${showLocal ? statCard('disk', t('backups.stat_local'), bytesLabel(localBytes), t('backups.stat_local_sub')) : nothing}
        ${external ? statCard('backup', t('backups.stat_external'), bytesLabel(externalBytes), d.destination) : nothing}
        ${statCard('chart', t('backups.stat_total'), bytesLabel(localBytes + externalBytes), external ? t(`backups.dest.${d.storage}`) : '')}
      </div>
      ${d.volumesBytes === null
        ? nothing
        : html`<div class="toolbar">${meter({ label: t('pubbackup.col_data'), text: `${t('pubbackup.col_data')}: ${bytesLabel(d.volumesBytes)} / ${bytesLabel(d.limitBytes)}`, fraction: d.limitBytes > 0 ? d.volumesBytes / d.limitBytes : undefined, showState: true })}</div>`}
      ${this.info && !busy ? html`<p class="ok" role="status">${this.info}</p>` : nothing}
      ${busy ? html`<p class="muted" role="status">${t(`backups.busy_short_${d.busy}`)}${step}</p>` : nothing}
      ${d.lastError && !busy
        ? html`<p class="warning" role="alert">${t('pubbackup.last_error', { when: when(d.lastErrorAt), reason: d.lastError })}</p>`
        : nothing}
      <div class="toolbar">
        <label class="muted"
          ><md-switch
            .selected=${d.enabled}
            aria-label=${t('pubbackup.toggle', { app: this.appName })}
            @change=${(e: Event) => void this.act(() => publishedBackups.setEnabled(this.appId, (e.target as HTMLInputElement & { selected: boolean }).selected))}
          ></md-switch
        ></label>
        <md-filled-button ?disabled=${busy || !d.enabled || d.coverage === 'unmanaged'} @click=${() => void this.act(() => publishedBackups.backupNow(this.appId), t('pubbackup.started', { app: this.appName }))}
          >${t('pubbackup.backup_now')}</md-filled-button
        >
        <md-text-button @click=${() => void this.load()}>${t('backups.refresh')}</md-text-button>
      </div>
      <h3>${t('pubbackup.backups_title')}</h3>
      ${this.renderBackups(d)}
      <h3>${t('pubbackup.runs_title')}</h3>
      ${this.renderRuns(d)} ${this.renderLimit(d)} ${this.renderPlan()}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'published-app-backups': PublishedAppBackups;
  }
}
