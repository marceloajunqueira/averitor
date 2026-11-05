import { html, nothing, type TemplateResult } from 'lit';
import type { PublishedCoverage } from '../api/types';
import { t } from '../i18n';

export const COVERAGE_CHIP: Record<PublishedCoverage, string> = {
  full: 'ok',
  only_env: 'busy',
  none: 'warn',
  unmanaged: 'idle',
  pending: 'idle',
  stale: 'warn',
};

/** Selo da cobertura (Protegido, Só variáveis...), o motivo e, para quem não está protegido, o que fazer. */
export function coverageBadge(coverage: PublishedCoverage, reasonKey: string, contact: string): TemplateResult {
  const label = t(`pubbackup.coverage.${coverage}`);
  const reason = reasonKey ? t(`pubbackup.reason.${reasonKey}`) : '';
  const howto = coverage === 'full' ? '' : t(`pubbackup.howto.${reasonKey || coverage}`, { contact: contact || t('volume_limit.contact_default') });
  return html`<span class="chip ${COVERAGE_CHIP[coverage] ?? 'idle'}">${label}</span>${reason ? html`<span class="reason">${reason}</span>` : nothing}${howto
    ? html`<span class="reason">${howto}</span>`
    : nothing}`;
}
