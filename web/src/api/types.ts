import type { QuotaUsage } from '../central/api';
import type { PublishedOpsApp } from './operations-published-types';
export interface Area {
  id: string;
  name: string;
  slug: string;
}

export type ConnectionKind = 'repo' | 'publisher' | 'identity' | 'access' | 'backup';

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

/** Agentes de código da Receita; opencode abre só a conversa, sem o code-server. */
export type AgentId = 'zoo-code' | 'github-copilot' | 'opencode';

/** Campo editor_config da Receita: ajustes do code-server, agente de código e o JSON completo do Zoo Code. */
export interface EditorConfig {
  settings?: Record<string, unknown>;
  agent?: AgentId;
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
  /** Porta em que o app responde para a prévia (0 = não definida). */
  previewPort?: number;
  /** Blocos de instruções: vazios, a Receita usa só o agentsMd. */
  stack?: string;
  promptProfile?: string;
  promptWorkflow?: string;
  /** Escolha de cada opção das instruções (nome -> valor). */
  promptOptions?: Record<string, string>;
  /** O app segue a identidade visual da empresa (logotipo e cor principal). */
  visualIdentity?: boolean;
}

/** Blocos de instruções que o admin pode escolher na Receita (GET /api/v1/recipes/prompt-blocks). */
export interface PromptBlocks {
  profiles: string[];
  workflows: string[];
  stacks: {
    id: string;
    startCommand: string;
    previewPort: number;
    files: { path: string; content: string }[];
  }[];
  /** Opções de instrução: cada uma tem a lista de valores ("nenhum" primeiro) e o padrão. */
  options: { name: string; values: string[]; default: string }[];
  defaults: { profile: string; workflow: string };
}

/** Verificação de versão nova das imagens dos ambientes (GET /api/v1/system/images). */
export interface ImageUpdateStatus {
  checkedAt: string;
  /** Última vez que alguma imagem mudou; vazio se nunca mudou. */
  updatedAt: string;
  checking: boolean;
  images: { image: string; updated: boolean; error?: string }[];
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
  /** Áreas que podem usar a chave; sem áreas, só o admin usa. */
  areaIds?: string[];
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
  appLoginConnectionId: string;
  appSessionHours: number;
  revocationMinutes: number;
  publicationLogRetentionDays: number;
  publicationLogMaxKB: number;
  publicationsPerApp: number;
  backupRetentionDays: number;
  backupHour: number;
  /** Onde guardar os backups: no servidor, na integração de backup externo ou nos dois. */
  backupStorage: BackupStorage;
  backupConnectionId: string;
  defaultMemoryMB: number;
  defaultCpus: number;
  defaultDiskMB: number;
  language: string;
}

export type BackupStorage = 'local' | 'external' | 'both';

export interface BackupInfo {
  name: string;
  kind: 'auto' | 'manual' | 'pre-restore';
  createdAt: string;
  sizeBytes: number;
  /** Há cópia no servidor e/ou no destino externo. */
  local: boolean;
  external: boolean;
}

export interface BackupListing {
  appName: string;
  backups: BackupInfo[];
  /** Operação em andamento no app: '' (nenhuma), 'backup' ou 'restore'. */
  busy: '' | 'backup' | 'restore';
  storage: BackupStorage;
  /** Nome da integração de backup externo em uso (vazio se não há). */
  externalName: string;
  /** O destino externo não respondeu: a lista traz só o que está no servidor. */
  externalError: boolean;
  localBytes: number;
  externalBytes: number;
  /** Etapa em andamento e quanto já foi transferido (compress, upload, download ou restore). */
  step: '' | 'compress' | 'upload' | 'download' | 'restore';
  done: number;
  total: number;
  /** Motivo da última falha (vazio se a última operação deu certo). */
  lastError: string;
  lastErrorAt: string;
}

export interface BackupAllResult {
  started: number;
  skipped: number;
}

export interface BackupAppSummary {
  appId: string;
  appName: string;
  areaId: string;
  count: number;
  localBytes: number;
  externalBytes: number;
  lastAt: string;
  busy: '' | 'backup' | 'restore';
  /** Motivo da última falha do app (vazio se a última operação deu certo). */
  lastError: string;
  unavailable: boolean;
}

/** Página central de backups (GET /api/v1/backups). */
export interface BackupOverview {
  storage: BackupStorage;
  connectionId: string;
  externalName: string;
  externalError: boolean;
  count: number;
  localBytes: number;
  externalBytes: number;
  apps: BackupAppSummary[];
}

/** Backup do próprio Averitor (configuração, integrações e bancos, cifrado): um arquivo por execução. */
export interface InstanceBackupInfo {
  name: string;
  kind: 'auto' | 'manual';
  createdAt: string;
  sizeBytes: number;
  local: boolean;
  external: boolean;
}

/** GET /api/v1/instance-backups (standalone) e o "listing" de GET /api/v1/central/backup. */
export interface InstanceBackupListing {
  backups: InstanceBackupInfo[] | null;
  busy: boolean;
  storage: BackupStorage;
  externalName: string;
  externalError: boolean;
  localBytes: number;
  externalBytes: number;
  retentionDays: number;
  hour: number;
  lastError: string;
  lastErrorAt: string;
}

/** Configuração própria do backup da central (mesmos campos das configurações dos apps). */
export interface CentralBackupSettings {
  backupRetentionDays: number;
  backupHour: number;
  backupStorage: BackupStorage;
  backupConnectionId: string;
}

export interface CentralBackup {
  settings: CentralBackupSettings;
  /** Averitor Padrão: integração que recebe os backups de quem escolhe o Padrão (vazio = pasta do servidor). */
  default: { connectionId: string };
  listing: InstanceBackupListing;
}

export interface AreaInfo extends Area {
  members: number;
  /** Apps da área: com algum, a área não pode ser excluída. */
  apps: number;
}

export interface UserInfo {
  id: string;
  email: string;
  name: string;
  role: 'admin' | 'user';
  lastLoginAt?: string;
  areaIds: string[];
  adminAreaIds?: string[];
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
  /** Limites próprios do app em MB (0 = segue a Receita). */
  memoryMB?: number;
  diskMB?: number;
  recipeId: string;
  /** Agente de código da versão da Receita em que o app está. */
  agent?: AgentId;
  publicUrl: string;
  terminalEnabled: boolean;
  publicationMgmtEnabled: boolean;
  visibility: Visibility;
  pinnedCommit?: string;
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
  publicationState: PublicationSummaryState;
  visibility: Visibility;
  canManagePublication: boolean;
  activity?: Activity;
}

/** Andamento da ligação do ambiente: na fila (position é a vez), ligando ou pronto. */
export interface StartStatus {
  state: 'queued' | 'starting' | 'running';
  position?: number;
  /** Etapa da ligação, com state "starting". */
  step?: 'container' | 'repo' | 'agent';
  /** Dependências Python do app, instaladas em segundo plano. */
  deps?: 'installing' | 'failed';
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
  agent?: AgentId;
  /** ide: o ambiente abre o code-server; chat: abre só a interface de conversa do agente. */
  ui?: 'ide' | 'chat';
  /** A Receita define como iniciar o app (comando e porta) para o botão "Pré-visualizar". */
  preview?: boolean;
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
  /** Limite de memória da Receita em bytes. */
  memLimitBytes: number;
  /** Limite de CPU da Receita em milinúcleos (1000 = 1 CPU). */
  cpuLimitMillis: number;
  diskBytes: number;
  /** Quando o disco foi medido pela última vez (RFC 3339). */
  diskMeasuredAt?: string;
  diskLimitBytes: number;
  workspaceId: string;
  activity?: Activity;
}

export interface Operations {
  running: number;
  max: number;
  /** memBytes e cpuMillis são do processo do Averitor; os campos host*, do servidor inteiro. Ausente no multi-tenant. */
  server?: {
    memBytes: number;
    cpuMillis: number;
    hostTotalBytes: number;
    hostUsedBytes: number;
    hostCpuPercent: number;
    hostCpus: number;
    hostDiskTotalBytes: number;
    hostDiskUsedBytes: number;
  };
  /** Cota e consumo do tenant (só no multi-tenant, no lugar do servidor). */
  quota?: { hasLimits: boolean; usage: QuotaUsage };
  workspaces: WorkspaceOps[];
  /** Apps publicados e gerenciados pelo Averitor (spec 007); vazio quando não há. */
  publishedApps?: PublishedOpsApp[];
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

/** Quem pode acessar o app publicado; "unmanaged" é o app anterior à gestão pelo Averitor. */
export type Visibility = 'protected' | 'public' | 'unmanaged';

/** Estado simples da publicação, visível a qualquer pessoa com acesso ao app. */
export type PublicationSummaryState = 'live' | 'publishing' | 'failed' | 'none';

export type PublicationStage =
  'queued' | 'fetching' | 'building' | 'starting' | 'verifying' | 'live' | 'failed';

export interface PublicationItem {
  id: string;
  source: 'push' | 'manual' | 'env_apply' | 'restart' | 'rollback' | 'unpin' | 'retry';
  commit?: string;
  message?: string;
  state: 'queued' | 'running' | 'success' | 'failed' | 'cancelled';
  stage: PublicationStage;
  failedStage?: PublicationStage;
  active: boolean;
  startedAt: string;
  finishedAt?: string;
  stages?: { stage: PublicationStage; at: string }[];
  logTruncated?: boolean;
  pushedBy?: string;
  hasStoredLog?: boolean;
  createdBy?: string;
}

export interface PublicationCaps {
  envs: boolean;
  restart: boolean;
  appLogs: boolean;
  pinnedCommit: boolean;
  deploymentLog: boolean;
}

export interface PublicationSummary {
  state: PublicationSummaryState;
  address?: string;
  visibility: Visibility;
  pinnedCommit?: string;
  publicationMgmtEnabled: boolean;
  pendingChanges: number;
  latest?: PublicationItem;
  active?: PublicationItem;
  capabilities: PublicationCaps;
  gateway?: { receivingTraffic: boolean };
}

export interface EnvVar {
  name: string;
  isSecret: boolean;
  required: boolean;
  source: 'declared' | 'manual';
  state: 'declared' | 'set' | 'unused';
  pending: boolean;
  set: boolean;
  value?: string;
  removedOnApply?: boolean;
}

export interface EnvList {
  vars: EnvVar[];
  pendingChanges: number;
}

export interface DriftResult {
  drift: boolean;
  items: { name: string; kind: 'missing' | 'changed' | 'extra' }[];
}

export interface LogPage {
  text: string;
  nextOffset: number;
  done: boolean;
  truncated: boolean;
  source: 'live' | 'stored';
}

export type AccessMode = 'areas' | 'emails' | 'domain' | 'public';

export interface AccessArea {
  id: string;
  name: string;
  selected: boolean;
  locked: boolean;
}

export interface AccessSync {
  state: 'synced' | 'pending' | 'error';
  error?: string;
  syncedAt?: string;
}

export interface AccessView {
  external: boolean;
  provider: string;
  mode: AccessMode;
  areas: AccessArea[];
  emails: string[];
  canPublic: boolean;
  /** Domínios de e-mail do login dos apps; vazio = o modo "domain" não existe. */
  domains: string[];
  canDomain: boolean;
  members: number;
  loginConfigured: boolean;
  sync?: AccessSync;
}

/** Arquivo diferente de origin/main, no resumo de "Publicar alterações". */
export interface ChangedFile {
  path: string;
  status: 'added' | 'modified' | 'deleted';
}

export interface Changes {
  files: ChangedFile[];
  count: number;
  /** Commits locais ainda não enviados. */
  ahead: number;
  /** Assuntos desses commits, do mais recente ao mais antigo. */
  commits?: string[];
  /** Há alterações sem commit, que o botão salva em mais um commit. */
  loose?: boolean;
  /** Código do aviso do agente (por exemplo, state_reset), ou vazio. */
  notice: string;
}

/** Variável do ambiente local (.env da pasta do app), sempre em texto claro. */
export interface LocalEnvVar {
  name: string;
  value: string;
}

export interface LocalEnv {
  vars: LocalEnvVar[];
  /** Variáveis que o compose.yaml do app usa, com ou sem valor no .env. */
  declared: { name: string; required: boolean }[];
  /** O app da prévia estava rodando e foi reiniciado para ler os valores novos. */
  restarted?: boolean;
}

export interface SaveResult {
  result: 'pushed' | 'nothing';
  commit?: string;
}

export interface PreviewState {
  state: 'starting' | 'running' | 'unconfigured' | 'failed' | 'stopped' | 'local_only';
  url?: string;
  /** deps: instalando as dependências do app; deps_failed: a instalação falhou. */
  step?: 'deps' | 'deps_failed';
  /** Fim do log do pip, quando a instalação das dependências falhou. */
  detail?: string;
}

/** Consumo do ambiente de um app na barra do editor (memória só com o ambiente ligado). */
export interface WorkspaceUsage {
  state: string;
  memBytes: number;
  memLimitBytes: number;
  diskBytes: number;
  diskLimitBytes: number;
  diskMeasuredAt?: string;
}

export interface PublicationSimple {
  state: 'queued' | 'building' | 'live' | 'failed';
  at?: string;
  /** Identificador da publicação (ausente em apps sem registro de publicação). */
  id?: string;
}

/** Agente de código que o admin pode escolher na Receita (GET /api/v1/recipes/agents). */
export interface AgentInfo {
  id: AgentId;
  kind: 'ide' | 'chat';
  /** files: só os arquivos alterados são registrados (os comandos da IA não são). */
  actionAudit?: 'full' | 'files';
}

/** Cobertura do backup de um app publicado (spec 007): o que dá para restaurar dele. */
/** pending: ainda sem backup bom; stale: o último backup bom é velho demais para dizer que está protegido. */
export type PublishedCoverage = 'full' | 'only_env' | 'none' | 'unmanaged' | 'pending' | 'stale';

export interface PublishedBackup {
  name: string;
  kind: 'auto' | 'manual' | 'pre-restore';
  at: string;
  bytes: number;
  local: boolean;
  external: boolean;
}

export interface PublishedRun {
  id: string;
  appId: string;
  kind: string;
  status: 'ok' | 'failed' | 'running';
  startedAt: string;
  finishedAt?: string;
  bytes: number;
  destination: string;
  error?: string;
}

export interface PublishedApp {
  appId: string;
  appName: string;
  areaName: string;
  enabled: boolean;
  coverage: PublishedCoverage;
  coverageReason: string;
  lastOkAt: string;
  lastError: string;
  lastErrorAt: string;
  volumesBytes: number | null;
  measuredAt: string;
  limitBytes: number;
  limitSource: string;
  overLimit: boolean;
  band: number;
  busy: '' | 'backup' | 'restore';
  step: string;
  done: number;
  total: number;
  backups: PublishedBackup[];
}

export interface PublishedBackupsOverview {
  storage: BackupStorage;
  destination: string;
  contact: string;
  apps: PublishedApp[];
}

/** Um app: os mesmos campos da visão geral mais o histórico de execuções (90 dias). */
export interface PublishedAppDetail extends Omit<PublishedApp, 'appName' | 'areaName' | 'band'> {
  destination: string;
  storage: BackupStorage;
  runs: PublishedRun[];
}

export interface RestorePlan {
  backup: PublishedBackup;
  mounts: { mount: string; bytes: number; match: 'ok' | 'missing' }[];
  envAdd: string[];
  envChange: string[];
  envRemove: string[];
  overLimit: boolean;
  canStop: boolean;
}

/** Limite de tamanho dos dados dos apps publicados: o padrão, a exceção do tenant e o efetivo. */
export interface VolumeLimits {
  defaultBytes: number;
  tenantBytes: number | null;
  effectiveBytes: number;
  contact: string;
  /** Falso no multi-tenant: o tenant só vê o limite; quem altera é a central. */
  editable: boolean;
}

/** Retenção, hora e destino do backup dos apps publicados; `custom` falso = ainda espelha a configuração dos ambientes. */
export interface PublishedBackupConfig {
  retentionDays: number;
  hour: number;
  storage: BackupStorage;
  connectionId: string;
  custom: boolean;
}
