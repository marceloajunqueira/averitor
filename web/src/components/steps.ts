import type { StepView } from '../api/types';
import { t } from '../i18n';

export function stepIcon(s: StepView): string {
  return { done: '✔', running: '…', failed: '✖', pending: '○' }[s.state];
}

/** Mensagem traduzida da falha de uma etapa (o motivo específico, quando há texto para ele). */
export function stepError(s: StepView): string {
  if (s.state !== 'failed' || !s.errorCode) return '';
  const reason = s.params?.reason;
  const key = `error.provisioning.reason.${reason}`;
  const specific = reason ? t(key) : '';
  return specific && specific !== key ? specific : t(`error.${s.errorCode}`, s.params ?? {});
}
