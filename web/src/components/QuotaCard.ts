import { LitElement, css, html, nothing, type TemplateResult } from 'lit';
import { customElement, property } from 'lit/decorators.js';
import type { QuotaItem, QuotaUsage } from '../central/api';
import { t } from '../i18n';
import { cores, ofLimit, size } from './format';
import { meter, meterStyles } from './meter';
import { pageStyles } from './ui';

/** Cota e consumo do tenant: um medidor por limite (memória, CPU, disco, ambientes ligados e apps criados), usado na central e na Operação. */
@customElement('quota-card')
export class QuotaCard extends LitElement {
  static override styles = [
    pageStyles,
    meterStyles,
    css`
      .grid {
        display: grid;
        gap: 14px;
        grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
      }
      .avail {
        color: var(--md-sys-color-on-surface-variant);
        font-size: 0.8rem;
      }
    `,
  ];

  @property({ attribute: false }) usage?: QuotaUsage;
  @property() heading = '';

  private item(label: string, it: QuotaItem, fmt: (n: number) => string, unit = ''): TemplateResult {
    const limit = it.limit == null ? null : fmt(it.limit);
    const fraction = it.limit == null || it.limit <= 0 ? undefined : it.used / it.limit;
    return html`<div>
      ${meter({ label, text: `${label}: ${ofLimit(fmt(it.used), limit)}${unit}`, fraction, showState: true })}
      ${it.available != null ? html`<span class="avail">${t('quota.available', { n: `${fmt(it.available)}${unit}` })}</span>` : nothing}
    </div>`;
  }

  override render() {
    const u = this.usage;
    if (!u) return nothing;
    const count = (n: number) => String(n);
    return html`<div class="card">
      <h2>${this.heading || t('quota.title')}</h2>
      ${u.overLimit ? html`<p class="warning" role="status">${t('quota.over')}</p>` : nothing}
      <div class="grid">
        ${this.item(t('quota.limit.memory'), u.memory, size)}
        ${this.item(t('quota.limit.cpu'), u.cpu, cores, ` ${t('quota.cores')}`)}
        ${this.item(t('quota.limit.disk'), u.disk, size)}
        ${this.item(t('quota.limit.running'), u.running, count)}
        ${this.item(t('quota.limit.created'), u.created, count)}
      </div>
      <p class="hint">
        ${u.measuredAt
          ? t('quota.real', { mem: size(u.real.memBytes), cpu: cores(u.real.cpuMillis) })
          : t('quota.measuring')}
      </p>
    </div>`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'quota-card': QuotaCard;
  }
}
