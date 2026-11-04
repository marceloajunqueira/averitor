import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import { bytesLabel } from '../components/bytes';
import { pageStyles, tableStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { centralApi, type CentralVolumeLimits } from './api';

const GB = 1024 ** 3;
const toBytes = (gb: string): number => Math.round(Number(gb.replace(',', '.')) * GB);
const toGb = (bytes: number): string => String(Math.round((bytes / GB) * 100) / 100);

/** Limite de tamanho dos dados dos apps publicados: padrão global, exceção por tenant e por app, com o uso atual de cada tenant. */
@customElement('central-volume-limits-panel')
export class CentralVolumeLimitsPanel extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    css`
      td.num,
      th.num {
        text-align: right;
        white-space: nowrap;
      }
      md-outlined-text-field.small {
        width: 120px;
      }
    `,
  ];

  @state() private data: CentralVolumeLimits | null = null;
  @state() private gb = '';
  @state() private contact = '';
  @state() private edits: Record<string, string> = {};
  @state() private appTenant = '';
  @state() private appId = '';
  @state() private appGb = '';
  @state() private error = '';
  @state() private info = '';

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const d = await centralApi.volumeLimits();
      this.data = d;
      this.gb = toGb(d.defaultBytes);
      this.contact = d.contact;
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async run(fn: () => Promise<unknown>): Promise<void> {
    try {
      await fn();
      this.info = t('common.saved');
      this.error = '';
      await this.load();
    } catch (e) {
      this.info = '';
      this.error = errorMessage(e);
    }
  }

  private renderTenant(r: CentralVolumeLimits['tenants'][number]) {
    const v = this.edits[r.tenantId] ?? '';
    return html`<tr>
      <td>${r.name} <span class="muted">${r.slug}</span></td>
      <td class="num">${bytesLabel(r.usedBytes)}</td>
      <td>${r.limitBytes === null ? t('central.volume_limits.default_in_use') : bytesLabel(r.limitBytes)}</td>
      <td class="actions">
        <md-outlined-text-field
          class="small"
          type="number"
          step="0.5"
          aria-label=${t('central.volume_limits.tenant_gb', { name: r.name })}
          .value=${v}
          @input=${(e: Event) => (this.edits = { ...this.edits, [r.tenantId]: (e.target as HTMLInputElement).value })}
        ></md-outlined-text-field>
        <md-text-button ?disabled=${!(Number(v) > 0)} @click=${() => void this.run(() => centralApi.saveTenantVolumeLimit(r.tenantId, toBytes(v)))}
          >${t('common.save')}</md-text-button
        >
        ${r.limitBytes === null
          ? nothing
          : html`<md-text-button @click=${() => void this.run(() => centralApi.saveTenantVolumeLimit(r.tenantId, null))}
              >${t('central.volume_limits.clear')}</md-text-button
            >`}
      </td>
    </tr>`;
  }

  override render() {
    const d = this.data;
    if (!d) return this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`;
    return html`<section>
      <h2>${t('central.volume_limits.title')}</h2>
      <p class="hint">${t('central.volume_limits.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.info ? html`<p class="ok" role="status">${this.info}</p>` : nothing}
      <div class="row">
        ${textField(t('volume_limit.default_gb'), this.gb, (v) => (this.gb = v), { type: 'number', step: '0.5' })}
        ${textField(t('volume_limit.contact'), this.contact, (v) => (this.contact = v), { supporting: t('volume_limit.contact_hint') })}
      </div>
      <div class="toolbar">
        <md-filled-button
          ?disabled=${!(Number(this.gb) > 0)}
          @click=${() => void this.run(() => centralApi.saveDefaultVolumeLimit(toBytes(this.gb), this.contact.trim()))}
          >${t('common.save')}</md-filled-button
        >
      </div>
      <h3>${t('central.volume_limits.per_tenant')}</h3>
      <div class="wrap">
        <table>
          <thead>
            <tr>
              <th>${t('central.volume_limits.col_tenant')}</th>
              <th class="num">${t('central.volume_limits.col_used')}</th>
              <th>${t('central.volume_limits.col_limit')}</th>
              <th></th>
            </tr>
          </thead>
          <tbody>
            ${d.tenants.map((r) => this.renderTenant(r))}
          </tbody>
        </table>
      </div>
      <h3>${t('central.volume_limits.per_app')}</h3>
      <p class="hint">${t('central.volume_limits.per_app_hint')}</p>
      <div class="row">
        <md-outlined-select
          label=${t('central.volume_limits.col_tenant')}
          .value=${this.appTenant}
          @change=${(e: Event) => (this.appTenant = (e.target as HTMLSelectElement).value)}
        >
          ${d.tenants.map((r) => html`<md-select-option value=${r.tenantId} ?selected=${r.tenantId === this.appTenant}><div slot="headline">${r.name}</div></md-select-option>`)}
        </md-outlined-select>
        ${textField(t('central.volume_limits.app_id'), this.appId, (v) => (this.appId = v))}
        ${textField(t('volume_limit.default_gb'), this.appGb, (v) => (this.appGb = v), { type: 'number', step: '0.5' })}
      </div>
      <div class="toolbar">
        <md-filled-button
          ?disabled=${!this.appTenant || !this.appId.trim() || !(Number(this.appGb) > 0)}
          @click=${() => void this.run(() => centralApi.saveAppVolumeLimit(this.appTenant, this.appId.trim(), toBytes(this.appGb)))}
          >${t('common.save')}</md-filled-button
        >
        <md-text-button
          ?disabled=${!this.appTenant || !this.appId.trim()}
          @click=${() => void this.run(() => centralApi.saveAppVolumeLimit(this.appTenant, this.appId.trim(), null))}
          >${t('central.volume_limits.clear')}</md-text-button
        >
      </div>
    </section>`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-volume-limits-panel': CentralVolumeLimitsPanel;
  }
}
