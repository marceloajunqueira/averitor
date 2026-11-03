import type { Connection, ConnectionKind } from '../api/types';

/** Campos preenchidos pela pessoa (texto; listas separadas por vírgula). */
export type Values = Record<string, string>;

export interface Field {
  /** Chave na configuração da conexão; para o segredo, "credentials". */
  key: string;
  /** Chave i18n do rótulo. */
  label: string;
  hint?: string;
  type?: 'text' | 'password' | 'textarea' | 'select';
  options?: [string, string][]; // [valor, chave i18n]
  /** Opções que só existem ao criar (não ao editar). */
  createOnly?: string[];
  /** Valor guardado como booleano ("true"/"false"). */
  bool?: boolean;
  /** Obrigatório só quando devolve verdadeiro. */
  requiredWhen?: (v: Values) => boolean;
  placeholder?: string;
  required?: boolean;
  /** Valor é uma lista separada por vírgula. */
  list?: boolean;
  /** Só aparece (e só é enviado) quando devolve verdadeiro. */
  when?: (v: Values) => boolean;
}

export interface Integration {
  /** Id do catálogo (não é o da conexão). */
  id: string;
  category: ConnectionKind;
  /** Provedor no servidor (gitea, github, coolify, cloudflare, oidc, gdrive). */
  provider: string;
  /** Chave do logotipo em LOGOS. */
  logo: string;
  /** Marca do login OIDC (guarda-se na configuração para mostrar o logotipo). */
  preset?: string;
  /** Chave i18n da descrição. */
  desc: string;
  defaults?: Values;
  fields: Field[];
}

const isManifest = (v: Values) => v.authMode === 'manifest';
const isApp = (v: Values) => v.authMode === 'app';
const isToken = (v: Values) => v.authMode === 'token';
/** Google Drive: entrar com a conta Google (padrão) ou colar o JSON das credenciais. */
const isGoogleLogin = (v: Values) => v.mode !== 'json';

const loginFields = (issuerHint: string): Field[] => [
  {
    key: 'issuer',
    label: 'integrations.field.issuer',
    hint: issuerHint,
    placeholder: 'https://',
    required: true,
  },
  { key: 'clientId', label: 'integrations.field.client_id', required: true },
  {
    key: 'credentials',
    label: 'integrations.field.client_secret',
    type: 'password',
    required: true,
  },
  {
    key: 'allowedEmailDomains',
    label: 'integrations.field.allowed_domains',
    hint: 'integrations.hint.allowed_domains',
    list: true,
  },
];

export const CATALOG: Integration[] = [
  {
    id: 'github',
    category: 'repo',
    provider: 'github',
    logo: 'github',
    desc: 'integrations.desc.github',
    defaults: { authMode: 'manifest' },
    fields: [
      {
        key: 'authMode',
        label: 'integrations.field.auth_mode',
        type: 'select',
        options: [
          ['manifest', 'integrations.auth.manifest'],
          ['app', 'integrations.auth.app'],
          ['token', 'integrations.auth.token'],
        ],
        createOnly: ['manifest'],
      },
      {
        key: 'org',
        label: 'integrations.field.github_org',
        hint: 'integrations.hint.github_org',
        requiredWhen: isApp,
      },
      { key: 'appId', label: 'integrations.field.app_id', required: true, when: isApp },
      {
        key: 'installationId',
        label: 'integrations.field.installation_id',
        hint: 'integrations.hint.installation_id',
        when: isApp,
      },
      {
        key: 'credentials',
        label: 'integrations.field.private_key',
        hint: 'integrations.hint.private_key',
        type: 'textarea',
        required: true,
        when: isApp,
      },
      {
        key: 'credentials',
        label: 'integrations.field.token',
        hint: 'integrations.hint.github_token',
        type: 'password',
        required: true,
        when: isToken,
      },
      {
        key: 'baseUrl',
        label: 'integrations.field.github_url',
        hint: 'integrations.hint.github_url',
        placeholder: 'https://api.github.com',
      },
    ],
  },
  {
    id: 'gitea',
    category: 'repo',
    provider: 'gitea',
    logo: 'gitea',
    desc: 'integrations.desc.gitea',
    fields: [
      {
        key: 'baseUrl',
        label: 'integrations.field.base_url',
        placeholder: 'https://',
        required: true,
      },
      {
        key: 'sshHost',
        label: 'integrations.field.ssh_host',
        hint: 'integrations.hint.ssh_host',
        placeholder: 'gitea',
      },
      {
        key: 'credentials',
        label: 'integrations.field.token',
        hint: 'integrations.hint.token',
        type: 'password',
        required: true,
      },
    ],
  },
  {
    id: 'coolify',
    category: 'publisher',
    provider: 'coolify',
    logo: 'coolify',
    desc: 'integrations.desc.coolify',
    fields: [
      {
        key: 'baseUrl',
        label: 'integrations.field.base_url',
        placeholder: 'https://',
        required: true,
      },
      {
        key: 'domainSuffix',
        label: 'integrations.field.domain_suffix',
        hint: 'integrations.hint.domain_suffix',
        placeholder: 'apps.exemplo.com',
        required: true,
      },
      {
        key: 'domainScheme',
        label: 'integrations.field.domain_scheme',
        hint: 'integrations.hint.domain_scheme',
        placeholder: 'https',
      },
      { key: 'serverUuid', label: 'integrations.field.server_uuid' },
      {
        key: 'gatewayUpstream',
        label: 'integrations.field.gateway_upstream',
        hint: 'integrations.hint.gateway_upstream',
        placeholder: 'http://coolify-proxy:80',
      },
      {
        key: 'credentials',
        label: 'integrations.field.token',
        hint: 'integrations.hint.token',
        type: 'password',
        required: true,
      },
    ],
  },
  {
    id: 'cloudflare',
    category: 'access',
    provider: 'cloudflare',
    logo: 'cloudflare',
    desc: 'integrations.desc.cloudflare',
    defaults: { sessionDuration: '24h', enabled: 'true' },
    fields: [
      {
        key: 'accountId',
        label: 'integrations.field.account_id',
        hint: 'integrations.hint.account_id',
        required: true,
      },
      {
        key: 'sessionDuration',
        label: 'integrations.field.session_duration',
        hint: 'integrations.hint.session_duration',
        placeholder: '24h',
      },
      {
        key: 'allowedEmailDomains',
        label: 'integrations.field.allowed_domains',
        hint: 'integrations.hint.allowed_domains_cloudflare',
        list: true,
      },
      {
        key: 'credentials',
        label: 'integrations.field.token',
        hint: 'integrations.hint.cloudflare_token',
        type: 'password',
        required: true,
      },
      {
        key: 'enabled',
        label: 'integrations.field.access_enabled',
        type: 'select',
        bool: true,
        options: [
          ['true', 'integrations.enabled.on'],
          ['false', 'integrations.enabled.off'],
        ],
      },
    ],
  },
  {
    id: 'gdrive',
    category: 'backup',
    provider: 'gdrive',
    logo: 'gdrive',
    desc: 'integrations.desc.gdrive',
    defaults: { mode: 'google' },
    fields: [
      {
        key: 'mode',
        label: 'integrations.field.drive_mode',
        type: 'select',
        options: [
          ['google', 'integrations.drive_mode.google'],
          ['json', 'integrations.drive_mode.json'],
        ],
      },
      {
        key: 'clientId',
        label: 'integrations.field.drive_client_id',
        hint: 'integrations.hint.drive_client_id',
        required: true,
        when: isGoogleLogin,
      },
      {
        key: 'credentials',
        label: 'integrations.field.drive_client_secret',
        type: 'password',
        required: true,
        when: isGoogleLogin,
      },
      {
        key: 'credentials',
        label: 'integrations.field.drive_credentials',
        hint: 'integrations.hint.drive_credentials',
        type: 'textarea',
        required: true,
        when: (v) => !isGoogleLogin(v),
      },
      {
        key: 'folderId',
        label: 'integrations.field.folder_id',
        hint: 'integrations.hint.folder_id',
      },
    ],
  },
  {
    id: 's3',
    category: 'backup',
    provider: 's3',
    logo: 's3',
    desc: 'integrations.desc.s3',
    fields: [
      {
        key: 'endpoint',
        label: 'integrations.field.s3_endpoint',
        hint: 'integrations.hint.s3_endpoint',
        placeholder: 'https://s3.us-west-004.backblazeb2.com',
      },
      {
        key: 'region',
        label: 'integrations.field.s3_region',
        hint: 'integrations.hint.s3_region',
        placeholder: 'us-east-1',
      },
      { key: 'bucket', label: 'integrations.field.s3_bucket', required: true },
      {
        key: 'prefix',
        label: 'integrations.field.s3_prefix',
        hint: 'integrations.hint.s3_prefix',
        placeholder: 'averitor',
      },
      {
        key: 'accessKeyId',
        label: 'integrations.field.s3_access_key',
        required: true,
      },
      {
        key: 'credentials',
        label: 'integrations.field.s3_secret',
        type: 'password',
        required: true,
      },
    ],
  },
  {
    id: 'login-github',
    category: 'identity',
    provider: 'github',
    logo: 'github',
    preset: 'github',
    desc: 'integrations.desc.login_github',
    defaults: { enabled: 'true' },
    fields: [
      {
        key: 'clientId',
        label: 'integrations.field.client_id',
        hint: 'integrations.hint.github_client',
        required: true,
      },
      {
        key: 'credentials',
        label: 'integrations.field.client_secret',
        type: 'password',
        required: true,
      },
      {
        key: 'baseUrl',
        label: 'integrations.field.github_url',
        hint: 'integrations.hint.github_url',
        placeholder: 'https://api.github.com',
      },
      {
        key: 'allowedEmailDomains',
        label: 'integrations.field.allowed_domains',
        hint: 'integrations.hint.allowed_domains_github',
        list: true,
      },
      {
        key: 'enabled',
        label: 'integrations.field.login_enabled',
        type: 'select',
        bool: true,
        options: [
          ['true', 'integrations.enabled.on'],
          ['false', 'integrations.enabled.off'],
        ],
      },
    ],
  },
  {
    id: 'login-gitea',
    category: 'identity',
    provider: 'oidc',
    logo: 'gitea',
    preset: 'gitea',
    desc: 'integrations.desc.login_gitea',
    defaults: { gitAccess: 'false' },
    fields: [
      ...loginFields('integrations.hint.issuer_gitea'),
      {
        key: 'gitAccess',
        label: 'integrations.field.git_access',
        hint: 'integrations.hint.git_access',
        type: 'select',
        bool: true,
        options: [
          ['true', 'integrations.enabled.on'],
          ['false', 'integrations.enabled.off'],
        ],
      },
    ],
  },
  {
    id: 'login-google',
    category: 'identity',
    provider: 'oidc',
    logo: 'google',
    preset: 'google',
    desc: 'integrations.desc.login_google',
    defaults: { issuer: 'https://accounts.google.com' },
    fields: loginFields('integrations.hint.issuer_google'),
  },
  {
    id: 'login-microsoft',
    category: 'identity',
    provider: 'oidc',
    logo: 'microsoft',
    preset: 'microsoft',
    desc: 'integrations.desc.login_microsoft',
    defaults: { issuer: 'https://login.microsoftonline.com/TENANT-ID/v2.0' },
    fields: loginFields('integrations.hint.issuer_microsoft'),
  },
  {
    id: 'login-keycloak',
    category: 'identity',
    provider: 'oidc',
    logo: 'keycloak',
    preset: 'keycloak',
    desc: 'integrations.desc.login_keycloak',
    fields: loginFields('integrations.hint.issuer_keycloak'),
  },
  {
    id: 'login-okta',
    category: 'identity',
    provider: 'oidc',
    logo: 'okta',
    preset: 'okta',
    desc: 'integrations.desc.login_okta',
    fields: loginFields('integrations.hint.issuer_okta'),
  },
  {
    id: 'login-oidc',
    category: 'identity',
    provider: 'oidc',
    logo: 'openid',
    preset: '',
    desc: 'integrations.desc.login_oidc',
    fields: loginFields('integrations.hint.issuer_generic'),
  },
];

export const CATEGORIES: ConnectionKind[] = ['repo', 'publisher', 'access', 'identity', 'backup'];

/** Item do catálogo que corresponde a uma conexão já cadastrada (para mostrar o logotipo e abrir a edição). */
export function integrationOf(c: Connection): Integration {
  const preset =
    c.kind === 'identity' ? String((c.config as { preset?: string }).preset ?? '') : undefined;
  return (
    CATALOG.find(
      (i) =>
        i.category === c.kind &&
        i.provider === c.provider &&
        (preset === undefined || (i.preset ?? '') === preset),
    ) ?? CATALOG.find((i) => i.category === c.kind && i.provider === c.provider)!
  );
}

export function isVisible(f: Field, v: Values): boolean {
  return !f.when || f.when(v);
}

/** Valores iniciais do formulário: os padrões do item do catálogo ou os da conexão que está sendo editada. */
export function initialValues(i: Integration, c?: Connection): Values {
  if (!c) return { ...i.defaults };
  const cfg = c.config as Record<string, unknown>;
  const out: Values = {};
  for (const f of i.fields) {
    if (f.key === 'credentials') continue;
    const raw = cfg[f.key];
    out[f.key] = f.bool
      ? raw === undefined
        ? (i.defaults?.[f.key] ?? 'true') // campo ausente: vale o padrão do item (gitAccess é desligado), não "ligado"
        : raw === false
          ? 'false'
          : 'true'
      : Array.isArray(raw)
        ? raw.join(', ')
        : typeof raw === 'string'
          ? raw
          : '';
  }
  if (i.id === 'github') out.authMode = cfg.authMode === 'app' ? 'app' : 'token';
  if (i.id === 'gdrive') out.mode = cfg.mode === 'google' ? 'google' : 'json'; // sem o campo, a conexão é de antes do login com o Google: tem o JSON
  return out;
}

/** Monta o que o servidor recebe: a configuração (a partir da atual, sem perder campos que a tela não conhece) e o segredo. */
export function buildPayload(
  i: Integration,
  v: Values,
  current: Record<string, unknown> = {},
): { config: Record<string, unknown>; credentials: string } {
  const config: Record<string, unknown> = { ...current };
  for (const f of i.fields) {
    if (f.key === 'credentials') continue;
    const value = (v[f.key] ?? '').trim();
    if (!isVisible(f, v) || value === '') {
      delete config[f.key];
      continue;
    }
    config[f.key] = f.bool
      ? value === 'true'
      : f.list
        ? value
            .split(',')
            .map((s) => s.trim())
            .filter(Boolean)
        : value;
  }
  if (i.id === 'github' && v.authMode !== 'app') delete config.authMode;
  // uma chave nova invalida o login anterior: é preciso entrar com o Google de novo
  if (i.id === 'gdrive' && (v.credentials ?? '') !== '') {
    delete config.connected;
    delete config.account;
  }
  if (i.category === 'identity') config.preset = i.preset ?? '';
  const secret = i.fields.find((f) => f.key === 'credentials' && isVisible(f, v));
  return { config, credentials: secret ? (v.credentials ?? '') : '' };
}

/** Rótulo (chave i18n) do primeiro campo obrigatório vazio, ou "" se está tudo preenchido. */
export function missingField(i: Integration, v: Values, editing: boolean): string {
  for (const f of i.fields) {
    if (!(f.required || f.requiredWhen?.(v)) || !isVisible(f, v)) continue;
    if (f.key === 'credentials' && editing) continue; // vazio mantém o segredo gravado
    if ((v[f.key] ?? '').trim() === '') return f.label;
  }
  return '';
}

/** O GitHub registra o App por manifesto: o Averitor só precisa da organização. */
export function usesManifest(i: Integration, v: Values): boolean {
  return i.id === 'github' && isManifest(v);
}

/** Endereço que leva ao registro do App no GitHub (a página do servidor envia o manifesto). */
export function githubRegisterPath(org: string, apiUrl: string): string {
  const q = new URLSearchParams();
  if (org.trim()) q.set('org', org.trim());
  if (apiUrl.trim()) q.set('baseUrl', apiUrl.trim());
  return `/api/v1/github-app/register?${q}`;
}
