import { t } from '../i18n';

/** Tamanho em bytes como MB ou GB legíveis. */
export function size(bytes: number): string {
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toLocaleString(undefined, { maximumFractionDigits: 1 })} GB`;
  return `${(bytes / 1024 ** 2).toLocaleString(undefined, { maximumFractionDigits: 0 })} MB`;
}

/** CPU em milésimos de núcleo como núcleos ("1,5"). */
export const cores = (millis: number): string => (millis / 1000).toLocaleString(undefined, { maximumFractionDigits: 2 });

/** Texto de um consumo com limite: "2 GB de 4 GB" ou, sem limite, só o usado. */
export function ofLimit(used: string, limit: string | null): string {
  return limit == null ? used : t('quota.of', { used, limit });
}
