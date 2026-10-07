export interface Area {
  id: string;
  name: string;
  slug: string;
}

export type ConnectionKind = 'repo' | 'publisher' | 'identity';

export interface Connection {
  id: string;
  kind: ConnectionKind;
  provider: string;
  name: string;
  config: Record<string, unknown>;
  credentialsSet: boolean;
  lastTestedAt?: string;
  lastTestOk?: boolean;
}

/** Campo editor_config da Receita: ajustes do code-server, agente de código e o JSON completo do Zoo Code. */
export interface EditorConfig {
  settings?: Record<string, unknown>;
  agent?: 'zoo-code' | 'github-copilot';
  zoo?: Record<string, unknown>;
}

export interface Recipe {
  id: string;
  name: string;
  version: number;
  areaIds: string[];
  repoConnectionId: string;
  publisherConnectionId: string;
  agentsMd: string;
  initialFiles: unknown;
  editorConfig: EditorConfig;
  approvalPolicy: 'safe' | 'full';
  approvalLists: unknown;
  resources: { memoryMB?: number; cpus?: number; diskMB?: number };
  image: string;
  startCommand: string;
}

export interface AIKey {
  id: string;
  name: string;
  baseUrl: string;
  model: string;
  contextWindow: number;
  supportsImages: boolean;
  /** Preços em dólares por 1 milhão de tokens. */
  inputPrice: number;
  outputPrice: number;
  cacheReadsPrice: number;
  cacheWritesPrice: number;
  supportsPromptCache: boolean;
  /** Quantos apps usam a chave. */
  apps: number;
  createdAt: string;
}

export interface LoginOption {
  id: string;
  name: string;
  preset?: string;
}

export interface Settings {
  ttlMinutes: number;
  windowIdleMinutes: number;
  graceMinutes: number;
  maxRunning: number;
  auditRetentionMonths: number;
  metricsRetentionDays: number;
}

export interface AreaInfo extends Area {
  members: number;
}

export interface UserInfo {
  id: string;
  email: string;
  name: string;
  role: 'admin' | 'user';
  lastLoginAt?: string;
  areaIds: string[];
}

export interface StepView {
  seq: number;
  name: string;
  state: 'pending' | 'running' | 'done' | 'failed';
  errorCode?: string;
  params?: Record<string, string | number>;
  detail?: string;
  attempts: number;
}

export interface RunView {
  id: string;
  appId: string;
  kind: string;
  state: 'pending' | 'running' | 'done' | 'failed';
  steps: StepView[];
}

/** Processo pesado do app: build (provision), ligar (start) ou pausar (stop); position é a vez na fila (1 = o próximo). */
export interface Activity {
  kind: 'provision' | 'start' | 'stop' | 'delete';
  queued: boolean;
  position?: number;
}

export interface AppInfo {
  id: string;
  name: string;
  areaId: string;
  areaName: string;
  folderId?: string;
  aiKeyId?: string;
  recipeId: string;
  publicUrl: string;
  terminalEnabled: boolean;
  workspaceState: string;
  inUseBy?: string;
  activity?: Activity;
  lastPublicationStatus: string;
  lastPublicationAt?: string;
  createdAt: string;
  run?: RunView;
}

/** Linha do registro detalhado de uma execução. */
export interface RunEvent {
  at: string;
  level: 'debug' | 'info' | 'warn' | 'error';
  step?: string;
  message: string;
}

/** Página de depuração: o app com a execução mais recente e o registro detalhado dela. */
export interface AppLog {
  app: AppInfo;
  events: RunEvent[];
}

export interface MyApp {
  id: string;
  name: string;
  areaName: string;
  state: string;
  publicUrl: string;
  lastPublicationStatus: string;
  lastPublicationAt?: string;
  inUseBy?: string;
  terminalEnabled: boolean;
  canTerminal: boolean;
  activity?: Activity;
}

/** Andamento da ligação do ambiente: na fila (position é a vez), ligando ou pronto. */
export interface StartStatus {
  state: 'queued' | 'starting' | 'running';
  position?: number;
}

/** Fila dos processos pesados, por classe. */
export interface QueueStats {
  class: 'provision' | 'start' | 'stop' | 'delete';
  limit: number;
  running: number;
  queued: number;
}

export interface OpenResult {
  url: string;
  windowId: string;
  started: boolean;
}

export interface Folder {
  id: string;
  areaId: string;
  name: string;
}

export interface WorkspaceOps {
  appId: string;
  appName: string;
  areaName: string;
  state: string;
  inUseBy?: string;
  ttlStartedAt?: string;
  ttlEndsAt?: string;
  memBytes: number;
  cpuMillis: number;
  diskBytes: number;
  diskLimitBytes: number;
  workspaceId: string;
  activity?: Activity;
}

export interface Operations {
  running: number;
  max: number;
  server: { memBytes: number; cpuMillis: number };
  workspaces: WorkspaceOps[];
}

export interface Sample {
  ts: string;
  scope: string;
  workspaceId?: string;
  memBytes: number;
  cpuMillis: number;
  diskBytes: number;
}

export interface AlertItem {
  id: string;
  kind: string;
  appId?: string;
  severity: 'low' | 'medium' | 'high';
  messageKey: string;
  params?: Record<string, string | number>;
  createdAt: string;
  readAt?: string;
}

export interface Brand {
  primaryColor: string;
  logoUrl?: string;
}
