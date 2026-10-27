import { api, del, get, post, put } from './client';

export interface HostUsage {
  total: number;
  used: number;
  reserved: number;
  limitPct: number;
  limit: number;
}

export type HostState = 'available' | 'disabled' | 'draining' | 'unreachable' | 'lost';

/** Um host de ambientes como a operação o vê; nunca traz credenciais. */
export interface HostView {
  id: string;
  kind: 'local' | 'remote';
  name: string;
  address?: string;
  state: HostState;
  rawState: string;
  acceptsNew: boolean;
  reason?: string;
  since?: string;
  agentVersion?: string;
  apiVersion?: number;
  compatible: boolean;
  dockerVersion?: string;
  arch?: string;
  memory: HostUsage;
  disk: HostUsage;
  imageRef?: string;
  imageDigest?: string;
  environments: number;
  running: number;
  checkedAt?: string;
}

export interface MoveView {
  id: string;
  tenantId: string;
  appId: string;
  from: string;
  to: string;
  state: 'copying' | 'verifying' | 'awaiting_cleanup' | 'done' | 'failed' | 'canceled';
  files: number;
  bytes: number;
  copiedBytes: number;
  error?: string;
}

export interface HostEnvironment {
  tenantId: string;
  tenantName?: string;
  appId: string;
  appName?: string;
  memBytes: number;
  running: boolean;
  state: string;
  move?: MoveView;
}

export interface TestCheck {
  name: string;
  ok: boolean;
  detail?: string;
  warning?: boolean;
}

export interface TestResult {
  ok: boolean;
  checks: TestCheck[];
}

/** O token e o ambiente de instalação do agente: aparecem só ao cadastrar e ao girar as credenciais. */
export interface InstallInfo {
  token: string;
  env: Record<string, string>;
}

export interface PlatformAlert {
  id: string;
  kind: string;
  severity: 'low' | 'medium' | 'high';
  messageKey: string;
  params?: Record<string, string | number>;
  createdAt: string;
  readAt?: string;
}

export interface TenantHostRules {
  tenantId: string;
  allow: string[];
  exclusive: string[];
  outside: { appId: string; hostId: string }[];
}

const base = '/api/v1/platform';
const enc = encodeURIComponent;

export const hostsApi = {
  list: () => get<{ hosts: HostView[]; apiVersion: number }>(`${base}/hosts`),
  create: (body: { name: string; address: string; memLimitPct?: number; diskLimitPct?: number }) =>
    post<{ host: HostView; install: InstallInfo }>(`${base}/hosts`, body),
  update: (id: string, body: { name?: string; address?: string; memLimitPct?: number; diskLimitPct?: number }) =>
    api<HostView>('PATCH', `${base}/hosts/${enc(id)}`, body),
  remove: (id: string) => del<void>(`${base}/hosts/${enc(id)}`),
  test: (id: string) => post<TestResult>(`${base}/hosts/${enc(id)}/test`),
  setState: (id: string, state: 'available' | 'disabled' | 'draining') =>
    put<HostView>(`${base}/hosts/${enc(id)}/state`, { state }),
  lost: (id: string, confirm: string, reason: string) => post<HostView>(`${base}/hosts/${enc(id)}/lost`, { confirm, reason }),
  credentials: (id: string) => post<{ install: InstallInfo }>(`${base}/hosts/${enc(id)}/credentials`),
  rules: (tenantId: string) => get<TenantHostRules>(`${base}/tenants/${enc(tenantId)}/hosts`),
  saveRules: (tenantId: string, body: { allow: string[]; exclusive: string[] }) =>
    put<TenantHostRules>(`${base}/tenants/${enc(tenantId)}/hosts`, body),
  environments: (id: string) => get<{ environments: HostEnvironment[] }>(`${base}/hosts/${enc(id)}/environments`),
  startMove: (appId: string, toHost: string) => post<MoveView>(`${base}/environments/${enc(appId)}/move`, { toHost }),
  confirmMove: (appId: string) => post<void>(`${base}/environments/${enc(appId)}/move/confirm-cleanup`),
  cancelMove: (appId: string) => post<void>(`${base}/environments/${enc(appId)}/move/cancel`),
  alerts: (unread = false) => get<{ alerts: PlatformAlert[] }>(`${base}/alerts${unread ? '?unread=true' : ''}`),
  readAlert: (id: string) => post<void>(`${base}/alerts/${enc(id)}/read`),
};
