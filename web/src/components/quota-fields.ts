import { html, type TemplateResult } from 'lit';
import type { QuotaLimits } from '../central/api';
import { t } from '../i18n';
import { textField } from './ui';

/** Os cinco limites como o formulário os edita (texto; vazio = sem limite). CPU em núcleos, memória e disco em MB. */
export interface QuotaForm {
  memory: string;
  cpu: string;
  disk: string;
  running: string;
  created: string;
}

export const emptyQuota = (): QuotaForm => ({ memory: '', cpu: '', disk: '', running: '', created: '' });

export function quotaFormOf(l: QuotaLimits | undefined): QuotaForm {
  const s = (n: number | null | undefined) => (n == null ? '' : String(n));
  return { memory: s(l?.memoryMb), cpu: l?.cpuMillis == null ? '' : String(l.cpuMillis / 1000), disk: s(l?.diskMb), running: s(l?.maxRunning), created: s(l?.maxCreated) };
}

/** Texto vazio é sem limite; um número só vale se for maior que zero (e inteiro, menos a CPU, que aceita frações de núcleo). */
export function parseQuota(f: QuotaForm): { limits: QuotaLimits } | { error: string } {
  const num = (v: string, whole: boolean): number | null | undefined => {
    const x = v.trim().replace(',', '.');
    if (x === '') return null;
    const n = Number(x);
    if (!Number.isFinite(n) || n <= 0 || (whole && !Number.isInteger(n))) return undefined;
    return n;
  };
  const memory = num(f.memory, true), disk = num(f.disk, true), running = num(f.running, true), created = num(f.created, true), cpu = num(f.cpu, false);
  if ([memory, disk, running, created, cpu].some((v) => v === undefined)) return { error: t('error.tenant.limit_invalid') };
  return { limits: { memoryMb: memory ?? null, cpuMillis: cpu == null ? null : Math.round(cpu * 1000), diskMb: disk ?? null, maxRunning: running ?? null, maxCreated: created ?? null } };
}

/** Os campos da cota, para o formulário do tenant e o de criação. */
export function quotaFields(f: QuotaForm, set: (k: keyof QuotaForm) => (v: string) => void): TemplateResult {
  const field = (k: keyof QuotaForm, label: string, hint = '') => textField(label, f[k], set(k), { type: 'number', step: k === 'cpu' ? '0.5' : '1', supporting: hint || t('quota.empty_hint') });
  return html`${field('memory', t('quota.field.memory'))}${field('cpu', t('quota.field.cpu'))}${field('disk', t('quota.field.disk'))}
  ${field('running', t('quota.field.running'))}${field('created', t('quota.field.created'))}`;
}
