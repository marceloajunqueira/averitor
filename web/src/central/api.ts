import { del, get, post, put, api } from '../api/client';

export interface CentralMe {
  email: string;
  displayName: string;
  source: 'env' | 'registered';
}

export interface Company {
  legalName?: string;
  document?: string;
  contact?: string;
  notes?: string;
}

export interface TenantRow {
  id: string;
  slug: string;
  name: string;
  state: 'provisioning' | 'active' | 'suspended' | 'removing' | 'migration_failed' | 'removed';
  host: string;
  company: Company;
  suspendReason?: string;
  suspendedAt?: string;
  removalDueAt?: string;
  appsStopped: boolean;
  createdAt: string;
  /** Servidor de ambientes do tenant (o local quando não há outro). */
  hostId?: string;
  hostName?: string;
  /** Movimentação de servidor ativa, quando há. */
  move?: { id: string; state: MoveState; bytesCopied: number; bytesTotal: number };
  /** Consumo e cota (só na lista da central, no multi-tenant). */
  usage?: QuotaUsage;
}

/** Cota do tenant: cada campo vazio (nulo) é sem limite. Memória e disco em MB, CPU em milésimos de núcleo. */
export interface QuotaLimits {
  memoryMb?: number | null;
  cpuMillis?: number | null;
  diskMb?: number | null;
  maxRunning?: number | null;
  maxCreated?: number | null;
}

export interface QuotaItem {
  used: number;
  limit: number | null;
  available: number | null;
  band: 0 | 80 | 100;
}

/** Consumo do tenant frente à cota (memória e disco em bytes, CPU em milésimos). */
export interface QuotaUsage {
  hasLimits: boolean;
  limits: QuotaLimits;
  memory: QuotaItem;
  cpu: QuotaItem;
  disk: QuotaItem;
  running: QuotaItem;
  created: QuotaItem;
  real: { memBytes: number; cpuMillis: number };
  overLimit: boolean;
  measuredAt: string;
}

export interface Overcommit {
  hostId: string;
  hostName: string;
  committedBytes: number;
  capacityBytes: number;
}

export type MoveState = 'queued' | 'stopping' | 'copying' | 'awaiting_cleanup' | 'done' | 'failed' | 'canceled';

export interface MoveApp {
  appId: string;
  appName?: string;
  from: string;
  state: 'pending' | 'copying' | 'copied' | 'switched' | 'failed' | 'canceled';
  bytes: number;
}

/** Movimentação do tenant inteiro para outro servidor (spec 006). */
export interface TenantMove {
  id: string;
  tenantId: string;
  from: string;
  to: string;
  state: MoveState;
  position?: number;
  appsTotal: number;
  appsDone: number;
  bytesTotal: number;
  bytesCopied: number;
  apps: MoveApp[];
  error?: string;
  queuedAt: string;
  startedAt?: string;
  finishedAt?: string;
}

export interface MisplacedApp {
  appId: string;
  appName?: string;
  hostId: string;
  hostName?: string;
}

export interface MovePreview {
  from: { id: string; name: string };
  to: { id: string; name: string };
  apps: number;
  running: number;
  dataBytes: number;
  backupBytes: number;
  needBytes: number;
  destFreeBytes: number;
  destAfterBytes: number;
  misplaced: MisplacedApp[];
  position: number;
  ok: boolean;
  reason?: string;
}

export interface InviteRow {
  id: string;
  email: string;
  link?: string;
  expiresAt: string;
  usedAt?: string;
  revokedAt?: string;
}

export interface TenantDetail {
  tenant: TenantRow;
  admins: string[];
  invites: InviteRow[];
  hosts: { host: string; kind: 'primary' | 'alias'; expiresAt: string }[];
  move?: TenantMove;
  moveHistory?: TenantMove[];
  misplaced?: MisplacedApp[];
  limits?: QuotaLimits;
  usage?: QuotaUsage;
}

export interface RemovalSummary {
  repos: string[];
  publishedApps: string[];
  connections: string[];
}

export interface SuperAdmin {
  email: string;
  displayName: string;
  source: 'env' | 'registered';
  createdAt: string;
}

export interface CentralAuditRow {
  id: string;
  at: string;
  actor: string;
  action: string;
  tenantId?: string;
  reason?: string;
  details?: Record<string, unknown>;
}

export interface LoginConfig {
  issuer: string;
  clientId: string;
  clientSecret?: string;
  hasSecret: boolean;
  enabled: boolean;
}

export interface OpsUsage {
  total: number;
  used: number;
  reserved: number;
  limitPct: number;
}

/** Um servidor na tela Operação da central. cpu.cores 0 = agente antigo (a tela mostra "—"). */
export interface OpsServer {
  id: string;
  name: string;
  kind: 'local' | 'remote';
  state: string;
  memory: OpsUsage;
  cpu: { cores: number; percent: number };
  disk: OpsUsage;
  running: number;
  tenants: number;
  protecting: boolean;
}

export interface OpsTenant {
  id: string;
  slug: string;
  name: string;
  state: string;
  hostId: string;
  hostName: string;
  usage: QuotaUsage;
}

export interface HostSample {
  ts: string;
  memUsed: number;
  memTotal: number;
  diskUsed: number;
  diskTotal: number;
  cpuPercent: number;
}

/** Um ambiente ligado, de qualquer tenant (operação da plataforma). */
export interface PlatformEnv {
  tenantId: string;
  tenantSlug: string;
  tenantName: string;
  appId: string;
  appName: string;
  state: string;
  memBytes: number;
  cpuMillis: number;
  diskBytes: number;
  memLimitBytes: number;
  cpuLimitMillis: number;
  diskLimitBytes: number;
  hostId?: string;
  hostName?: string;
}

/** Limite de tamanho dos dados dos apps publicados, na visão da central (spec 007). */
export interface CentralVolumeLimits {
  defaultBytes: number;
  contact: string;
  tenants: { tenantId: string; name: string; slug: string; limitBytes: number | null; usedBytes: number }[];
}

export type OpsSort = 'tenant' | 'mem' | 'cpu' | 'disk';

const base = '/api/v1/central';
const enc = encodeURIComponent;

export const centralApi = {
  me: () => get<CentralMe>(`${base}/me`),
  setupOpen: () => get<{ open: boolean }>('/central/auth/setup'),
  setup: (token: string) => post<void>('/central/auth/setup', { token }),
  logout: () => post<void>('/central/auth/logout'),

  tenants: (state = '', q = '', sort: 'name' | 'memory' | 'cpu' | 'disk' = 'name') =>
    get<{ items: TenantRow[]; total: number }>(`${base}/tenants?state=${enc(state)}&q=${enc(q)}&sort=${sort}`),
  createTenant: (body: { name: string; slug: string; company: Company; adminEmails: string[]; hostId?: string; limits?: QuotaLimits }) =>
    post<{ tenant: TenantRow; invites: InviteRow[] }>(`${base}/tenants`, body),
  tenant: (id: string) => get<TenantDetail>(`${base}/tenants/${enc(id)}`),
  updateTenant: (id: string, body: { name?: string; company?: Company }) =>
    api<TenantRow>('PATCH', `${base}/tenants/${enc(id)}`, body),
  setAdmins: (id: string, emails: string[]) =>
    put<{ admins: string[] }>(`${base}/tenants/${enc(id)}/admins`, { emails }),
  invite: (id: string, email: string) => post<InviteRow>(`${base}/tenants/${enc(id)}/invites`, { email }),
  revokeInvite: (id: string, inviteId: string) =>
    del<void>(`${base}/tenants/${enc(id)}/invites/${enc(inviteId)}`),
  resume: (id: string) => post<TenantRow>(`${base}/tenants/${enc(id)}/resume`),
  suspend: (id: string, reason: string) => post<void>(`${base}/tenants/${enc(id)}/suspend`, { reason }),
  startSupport: (id: string, reason: string) =>
    post<{ sessionId: string; url: string; expiresAt: string }>(`${base}/tenants/${enc(id)}/support-session`, { reason }),
  endSupport: (sessionId: string) => del<void>(`${base}/support-sessions/${enc(sessionId)}`),
  reactivate: (id: string) => post<void>(`${base}/tenants/${enc(id)}/reactivate`),
  rename: (id: string, slug: string) =>
    post<{ tenant: TenantRow; oldHost: string; aliasDays: number; warning: string }>(
      `${base}/tenants/${enc(id)}/rename`,
      { slug },
    ),
  removalSummary: (id: string) => get<RemovalSummary>(`${base}/tenants/${enc(id)}/removal-summary`),
  remove: (id: string, confirm: string, reason: string) =>
    post<void>(`${base}/tenants/${enc(id)}/remove`, { confirm, reason }),
  cancelRemoval: (id: string) => post<TenantRow>(`${base}/tenants/${enc(id)}/cancel-removal`),

  limits: (id: string) => get<{ limits: QuotaLimits; usage: QuotaUsage; overLimit: boolean; overcommit: Overcommit | null }>(`${base}/tenants/${enc(id)}/limits`),
  saveLimits: (id: string, limits: QuotaLimits) =>
    put<{ limits: QuotaLimits; usage: QuotaUsage; overLimit: boolean; overcommit: Overcommit | null }>(`${base}/tenants/${enc(id)}/limits`, { limits }),
  movePreview: (id: string, to: string) => get<MovePreview>(`${base}/tenants/${enc(id)}/move/preview?to=${enc(to)}`),
  startMove: (id: string, to: string) => post<TenantMove>(`${base}/tenants/${enc(id)}/move`, { to, confirm: true }),
  moveStatus: (id: string) => get<TenantMove>(`${base}/tenants/${enc(id)}/move`),
  moves: () => get<{ items: TenantMove[] }>(`${base}/moves`),
  cancelMove: (id: string) => post<TenantMove>(`${base}/tenants/${enc(id)}/move/cancel`),
  confirmMoveCleanup: (id: string) => post<TenantMove>(`${base}/tenants/${enc(id)}/move/confirm-cleanup`),
  reassignServer: (id: string, to: string, confirm: string) =>
    post<TenantRow>(`${base}/tenants/${enc(id)}/server`, { to, confirm }),

  operations: (q: { tenant?: string; host?: string; sort?: OpsSort; order?: 'asc' | 'desc' } = {}) =>
    get<{ servers: OpsServer[]; tenants: OpsTenant[]; refreshSeconds: number }>(
      `${base}/operations?tenant=${enc(q.tenant ?? '')}&host=${enc(q.host ?? '')}&sort=${q.sort ?? 'tenant'}&order=${q.order ?? ''}`,
    ),
  serverHistory: (id: string, hours = 24) =>
    get<{ samples: HostSample[] }>(`${base}/operations/servers/${enc(id)}/history?hours=${hours}`),
  environments: (tenant: string) =>
    get<{ items: PlatformEnv[]; total: number }>(`/api/v1/platform/environments?tenant=${enc(tenant)}&sort=mem`),
  stopEnvironment: (appId: string, reason: string) =>
    post<void>(`/api/v1/platform/environments/${enc(appId)}/stop`, { reason }),

  superAdmins: () => get<SuperAdmin[]>(`${base}/super-admins`),
  addSuperAdmin: (email: string, displayName: string) =>
    post<SuperAdmin>(`${base}/super-admins`, { email, displayName }),
  removeSuperAdmin: (email: string) => del<void>(`${base}/super-admins/${enc(email)}`),

  audit: (tenant = '', action = '') =>
    get<{ items: CentralAuditRow[] }>(`${base}/audit?tenant=${enc(tenant)}&action=${enc(action)}`),

  volumeLimits: () => get<CentralVolumeLimits>(`${base}/volume-limits`),
  saveDefaultVolumeLimit: (bytes: number, contact: string) =>
    put<{ defaultBytes: number; contact: string }>(`${base}/volume-limits/default`, { bytes, contact }),
  saveTenantVolumeLimit: (id: string, bytes: number | null) =>
    put<void>(`${base}/tenants/${enc(id)}/volume-limit`, { bytes }),
  saveAppVolumeLimit: (id: string, appId: string, bytes: number | null) =>
    put<void>(`${base}/tenants/${enc(id)}/apps/${enc(appId)}/volume-limit`, { bytes }),

  loginConfig: () => get<LoginConfig>(`${base}/login/config`),
  saveLoginConfig: (c: Omit<LoginConfig, 'hasSecret'>) => put<LoginConfig>(`${base}/login/config`, c),
  testLogin: () => post<void>(`${base}/login/test`),
};

/** Estados que o filtro da lista oferece. */
export const tenantStates = ['provisioning', 'active', 'suspended', 'removing', 'migration_failed'] as const;

/** Rota da central por hash: #/tenants, #/tenants/<id>, #/operations, #/hosts, #/super-admins, #/audit, #/login. */
export function parseCentralRoute(hash: string): { view: string; id: string } {
  const [view = '', id = ''] = hash.replace(/^#\/?/, '').split('/');
  return { view: view || 'tenants', id: decodeURIComponent(id) };
}

/** Apps/convites só mostram o que o servidor manda; o link do convite existe só logo depois de criado. */
export const isLive = (s: TenantRow['state']): boolean => s === 'active' || s === 'suspended';
