import type { TemplateResult } from 'lit';
import type { QuotaItem } from '../central/api';
import { ofLimit } from './format';
import { meter } from './meter';

/** Célula de consumo: o usado, o limite (ou "sem limite") e, havendo limite, a barra com o estado em texto. */
export function quotaCell(label: string, it: QuotaItem, fmt: (n: number) => string): TemplateResult {
  const limit = it.limit == null ? null : fmt(it.limit);
  return meter({
    label,
    text: ofLimit(fmt(it.used), limit),
    fraction: it.limit == null || it.limit <= 0 ? undefined : it.used / it.limit,
    showState: true,
  });
}
