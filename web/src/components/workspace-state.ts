import type { Activity } from '../api/types';
import { t } from '../i18n';

/** Texto do estado do ambiente: o build, a ligação ou a pausa em andamento (com a vez na fila) vale mais que o estado gravado. */
export function workspaceStateLabel(state: string, activity?: Activity): string {
  if (activity) {
    const phase = activity.queued ? 'queued' : 'running';
    return t(`workspace.activity.${activity.kind}.${phase}`, { position: activity.position ?? 0 });
  }
  return t(`workspace.state.${state}`);
}
