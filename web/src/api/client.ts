import { withBase } from '../base';
import { bytesLabel } from '../components/bytes';
import { t } from '../i18n';
import type { PublishedAppDetail, PublishedBackupConfig, PublishedBackupsOverview, RestorePlan, VolumeLimits } from './types';

/** Erro da API: o servidor só manda `code` e `params`; o texto vem do catálogo i18n. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    readonly params: Record<string, string | number> = {},
  ) {
    super(code);
  }
}

export interface Me {
  user: { id: string; email: string; name: string; role: 'admin' | 'user' };
  areas: { id: string; name: string; slug: string }[];
  /** Áreas em que a pessoa é admin de área (vazio para o admin da organização, que administra todas). */
  adminAreaIds?: string[];
  /** Idioma da pessoa; languageSet diz se ela já o tem gravado no perfil (senão vale o do navegador). */
  language?: string;
  languageSet?: boolean;
  /** Modo da instalação: "standalone" (um tenant, o padrão) ou "multi-tenant". */
  mode?: 'standalone' | 'multi-tenant';
  /** Estado do tenant ("active", "suspended"...); o portal mostra "Ambiente suspenso" quando não está ativo. */
  tenantState?: string;
  /** Verdadeiro quando a pessoa vê as funções de operação da plataforma (no standalone, o admin). */
  platform?: boolean;
}

/** Admin de área: administra os apps das áreas dele, sem ser admin da organização. */
export const isAreaAdmin = (me: Me): boolean =>
  me.user.role !== 'admin' && (me.adminAreaIds?.length ?? 0) > 0;

/** O tenant não está ativo (suspenso ou em remoção): a página inicial mostra só "Ambiente suspenso". */
export const isSuspended = (me: Me): boolean => ['suspended', 'removing'].includes(me.tenantState ?? 'active');

/** Pode abrir as funções de operação da plataforma (servidor, fila, limites e IA). */
export const canOperatePlatform = (me: Me): boolean => me.platform === true;

type Body = unknown;

/** Chamada JSON à API; 401 avisa a aplicação para reabrir o login. */
export async function api<T>(method: string, path: string, body?: Body): Promise<T> {
  let res: Response;
  try {
    res = await fetch(withBase(path), {
      method,
      credentials: 'same-origin',
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, 'network');
  }
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    // Resposta que não é da API (página de erro do proxy, por exemplo): 5xx vira "indisponível".
    if (!res.ok)
      throw new ApiError(
        res.status,
        res.status >= 502 && res.status <= 504 ? 'unavailable' : 'internal',
      );
    throw new ApiError(res.status, 'internal');
  }
  if (!res.ok) {
    const e = (
      data as { error?: { code?: string; params?: Record<string, string | number> } } | undefined
    )?.error;
    const err = new ApiError(res.status, e?.code ?? 'internal', e?.params);
    if (res.status === 401) window.dispatchEvent(new CustomEvent('averitor:unauthorized'));
    throw err;
  }
  return data as T;
}

export const get = <T>(path: string) => api<T>('GET', path);
export const post = <T>(path: string, body?: Body) => api<T>('POST', path, body ?? {});
export const put = <T>(path: string, body?: Body) => api<T>('PUT', path, body ?? {});
export const del = <T>(path: string) => api<T>('DELETE', path);

/** Mensagem traduzida para qualquer erro. */
export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    // um limite de memória ou CPU menor que um único ambiente nunca deixa ligar: o próximo passo é falar com o administrador
    if ((e.code === 'tenant.limit.memory' || e.code === 'tenant.limit.cpu') && Number(e.params.needs) > Number(e.params.max))
      return t('error.tenant.limit.too_small', { limit: t(`quota.limit.${e.code.split('.')[2]}`) });
    if (e.code === 'volume_limit_exceeded')
      return t('error.volume_limit_exceeded', {
        used: bytesLabel(Number(e.params.usedBytes)),
        limit: bytesLabel(Number(e.params.limitBytes)),
        contact: String(e.params.contact ?? '') || t('volume_limit.contact_default'),
      });
    return t(`error.${e.code}`, e.params);
  }
  return t('error.internal');
}

export const fetchMe = () => get<Me>('/api/v1/me');

/** Grava o idioma preferido no perfil da pessoa. */
export const saveLanguage = (language: string) => put<void>('/api/v1/me/language', { language });

/** Backup dos apps publicados e limite de volumes (spec 007). */
export const publishedBackups = {
  overview: () => get<PublishedBackupsOverview>('/api/v1/published-backups'),
  app: (id: string) => get<PublishedAppDetail>(`/api/v1/apps/${id}/published-backups`),
  backupAll: () => post<{ started: number; skipped: number }>('/api/v1/published-backups'),
  backupNow: (id: string) => post<void>(`/api/v1/apps/${id}/published-backups`),
  setEnabled: (id: string, enabled: boolean) => put<void>(`/api/v1/apps/${id}/published-backups/settings`, { enabled }),
  plan: (id: string, name: string) =>
    post<RestorePlan>(`/api/v1/apps/${id}/published-backups/${encodeURIComponent(name)}/restore`, { dryRun: true }),
  restore: (id: string, name: string) =>
    post<void>(`/api/v1/apps/${id}/published-backups/${encodeURIComponent(name)}/restore`, { confirm: true }),
  remove: (id: string, name: string) => del<void>(`/api/v1/apps/${id}/published-backups/${encodeURIComponent(name)}`),
  downloadUrl: (id: string, name: string) => `/api/v1/apps/${id}/published-backups/${encodeURIComponent(name)}/download`,
  config: () => get<PublishedBackupConfig>('/api/v1/published-backups/config'),
  saveConfig: (c: Omit<PublishedBackupConfig, 'custom'>) => put<PublishedBackupConfig>('/api/v1/published-backups/config', c),
  limits: () => get<VolumeLimits>('/api/v1/volume-limits'),
  saveLimits: (defaultBytes: number, contact: string) =>
    put<VolumeLimits>('/api/v1/volume-limits', { defaultBytes, contact }),
  saveAppLimit: (id: string, limitBytes: number | null) => put<void>(`/api/v1/apps/${id}/volume-limit`, { limitBytes }),
};
