import { css, html, nothing, type TemplateResult } from 'lit';
import { t } from '../i18n';
import { icon, type IconName } from './icons';

/** Faixa de alerta de um uso: 0, 80 (perto do limite) ou 100 (no limite ou acima). Sem limite, 0. */
export function bandOf(used: number, limit: number | null | undefined): 0 | 80 | 100 {
  if (limit == null || limit <= 0) return 0;
  const pct = (used * 100) / limit;
  if (pct >= 100) return 100;
  if (pct >= 80) return 80;
  return 0;
}

export interface MeterOptions {
  ico?: IconName;
  label: string;
  /** Texto do consumo ("512 MB / 2048 MB"). */
  text: string;
  /** Fração usada de 0 a 1; sem valor, não há barra. */
  fraction?: number;
  title?: string;
  /** Mostra o estado em texto ("perto do limite", "acima do limite") e "sem limite" quando não há barra. */
  showState?: boolean;
}

/** Medidor: o consumo e, havendo limite, uma barra com a fração usada. O estado também vai em texto, nunca só em cor. */
export function meter(o: MeterOptions): TemplateResult {
  const hasBar = o.fraction !== undefined;
  const value = hasBar ? Math.min(100, Math.max(0, Math.round((o.fraction as number) * 100))) : 0;
  const band = hasBar ? bandOf(value, 100) : 0;
  const state = !o.showState ? '' : !hasBar ? t('meter.no_limit') : band === 100 ? t('meter.over') : band === 80 ? t('meter.near') : '';
  const tone = o.showState ? (band === 100 ? 'over' : band === 80 ? 'near' : '') : '';
  return html`<div class="meter ${tone}" title=${o.title ?? ''}>
    <span class="m"><span class="sr">${o.label}</span>${o.ico ? icon(o.ico, 16) : nothing}${o.text}</span>
    ${hasBar
      ? html`<div
          class="bar"
          role="meter"
          aria-label=${o.label}
          aria-valuemin="0"
          aria-valuemax="100"
          aria-valuenow=${value}
          aria-valuetext=${state ? `${value}% — ${state}` : `${value}%`}
        >
          <span style="width:${value}%"></span>
        </div>`
      : nothing}
    ${state ? html`<span class="mstate" data-band=${band}>${state}</span>` : nothing}
  </div>`;
}

/** Estilos do medidor; a página que o usa inclui estes estilos. */
export const meterStyles = css`
  .meter {
    display: grid;
    gap: 3px;
  }
  .m {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--md-sys-color-on-surface-variant);
  }
  .bar {
    height: 4px;
    border-radius: 2px;
    background: color-mix(in srgb, var(--md-sys-color-on-surface) 12%, transparent);
    overflow: hidden;
  }
  .bar span {
    display: block;
    height: 100%;
    background: var(--md-sys-color-primary);
  }
  .meter.near .bar span {
    background: var(--md-sys-color-tertiary, #b26a00);
  }
  .meter.over .bar span {
    background: var(--md-sys-color-error);
  }
  .mstate {
    font-size: 0.75rem;
    color: var(--md-sys-color-on-surface-variant);
  }
  .mstate[data-band='100'] {
    color: var(--md-sys-color-error);
    font-weight: 500;
  }
`;
