/** Estado do app publicado lido do servidor onde ele roda. */
export type PublishedRunState = 'running' | 'stopped' | 'unknown';

/** Motivo de um app estar "sem monitoramento" (FR-030); vazio quando há monitoramento. */
export type PublishedMonitoringReason = '' | 'not_found_here' | 'publisher_unsupported' | 'read_failed' | 'pending' | 'stale';

/** App publicado e gerenciado pelo Averitor, como GET /api/v1/operations o devolve em `publishedApps`. */
export interface PublishedOpsApp {
  appId: string;
  appName: string;
  areaName: string;
  state: PublishedRunState;
  monitoring: 'ok' | 'unavailable';
  monitoringReason: PublishedMonitoringReason;
  /** 0 com o app parado ou sem monitoramento: a tela nunca mostra um valor antigo como atual. */
  memBytes: number;
  /** Milésimos de núcleo, como nos ambientes de edição. */
  cpuMillis: number;
  /** Armazenamento dos dados do app na última medição (null enquanto nunca medido). */
  storageBytes: number | null;
  storageMeasuredAt?: string;
  storageLimitBytes: number;
  /** 0, 80 (perto do limite) ou 100 (no limite ou acima). */
  storageBand: 0 | 80 | 100;
  sampleAt?: string;
}
