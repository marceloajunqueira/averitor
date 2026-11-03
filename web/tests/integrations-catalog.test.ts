import { describe, expect, it } from 'vitest';
import {
  CATALOG,
  buildPayload,
  githubRegisterPath,
  usesManifest,
  initialValues,
  integrationOf,
  missingField,
} from '../src/pages/integrations-catalog';
import { NAV, navFor } from '../src/components/nav';
import type { Connection } from '../src/api/types';

const byId = (id: string) => CATALOG.find((i) => i.id === id)!;

describe('menu lateral', () => {
  it('agrupa Operação, Servidores, Consumo de IA, Segurança e Auditoria em Governança', () => {
    const gov = NAV.find((s) => s.title === 'nav.governance');
    expect(gov?.items.map((i) => i.href)).toEqual([
      '/admin/operations',
      '/admin/hosts',
      '/admin/backups',
      '/admin/ai-usage',
      '/admin/security',
      '/admin/audit',
    ]);
    // Servidores é função de plataforma: só o admin da instalação vê (o resto do menu é do admin)
    expect(gov?.items.filter((i) => i.platformOnly).map((i) => i.href)).toEqual(['/admin/hosts']);
    const outside = NAV.filter((s) => s !== gov).flatMap((s) => s.items.map((i) => i.href));
    for (const h of [
      '/admin/operations',
      '/admin/backups',
      '/admin/ai-usage',
      '/admin/security',
      '/admin/audit',
    ])
      expect(outside).not.toContain(h);
  });

  it('não repete o sino de alertas nem a marca no menu', () => {
    const all = NAV.flatMap((s) => s.items.map((i) => i.href));
    expect(all).not.toContain('/admin/alerts');
    expect(all).not.toContain('/admin/branding');
    expect(all).not.toContain('/admin/connections');
  });

  it('o user só vê os apps dele; o admin vê o menu completo', () => {
    const hrefs = (role: string) => navFor(role).flatMap((s) => s.items.map((i) => i.href));
    expect(hrefs('user')).toEqual(['/my']);
    expect(navFor('admin')).toBe(NAV);
  });

  it('o admin de área vê só a lista de apps da área; o admin da organização ignora a flag', () => {
    const hrefs = (role: string, areaAdmin: boolean) =>
      navFor(role, areaAdmin).flatMap((s) => s.items.map((i) => i.href));
    expect(hrefs('user', true)).toEqual(['/admin/apps']);
    expect(navFor('admin', true)).toBe(NAV);
  });
});

describe('catálogo de integrações', () => {
  it('cobre as cinco categorias e todo item tem logotipo e descrição', () => {
    expect(new Set(CATALOG.map((i) => i.category))).toEqual(
      new Set(['repo', 'publisher', 'access', 'identity', 'backup']),
    );
    for (const i of CATALOG) {
      expect(i.logo, i.id).toBeTruthy();
      expect(i.desc, i.id).toMatch(/^integrations\.desc\./);
    }
  });

  it('Cloudflare Zero Trust pede a conta e o token, e a duração da sessão é opcional', () => {
    const cf = byId('cloudflare');
    const v = initialValues(cf);
    expect(v.sessionDuration).toBe('24h');
    expect(missingField(cf, v, false)).toBe('integrations.field.account_id');
    expect(missingField(cf, { ...v, accountId: 'a'.repeat(32) }, false)).toBe(
      'integrations.field.token',
    );
    expect(missingField(cf, { ...v, accountId: 'a'.repeat(32), credentials: 'x' }, false)).toBe('');
  });

  it('Google Drive: entrar com o Google pede ID e chave do cliente; o JSON é a alternativa para conta de serviço', () => {
    const d = byId('gdrive');
    expect(d.category).toBe('backup');
    const v = initialValues(d);
    expect(v.mode).toBe('google');
    expect(missingField(d, v, false)).toBe('integrations.field.drive_client_id');
    expect(missingField(d, { ...v, clientId: 'x.apps.googleusercontent.com' }, false)).toBe(
      'integrations.field.drive_client_secret',
    );
    const ok = {
      ...v,
      clientId: ' x.apps.googleusercontent.com ',
      credentials: 'segredo',
      folderId: ' 1AbC_dEf-GhIj ',
    };
    expect(missingField(d, ok, false)).toBe('');
    expect(buildPayload(d, ok)).toEqual({
      config: {
        mode: 'google',
        clientId: 'x.apps.googleusercontent.com',
        folderId: '1AbC_dEf-GhIj',
      },
      credentials: 'segredo',
    });
    // editar sem digitar a chave mantém o login; uma chave nova o invalida
    expect(missingField(d, { ...v, clientId: 'x' }, true)).toBe('');
    expect(
      buildPayload(d, { ...v, clientId: 'x' }, { connected: true, account: 'a@b.com' }).config,
    ).toMatchObject({ connected: true, account: 'a@b.com' });
    expect(
      buildPayload(
        d,
        { ...v, clientId: 'x', credentials: 'nova' },
        { connected: true, account: 'a@b.com' },
      ).config,
    ).not.toHaveProperty('connected');

    const json = { mode: 'json' };
    expect(missingField(d, json, false)).toBe('integrations.field.drive_credentials');
    expect(missingField(d, { ...json, credentials: '{}' }, false)).toBe('');
    expect(
      buildPayload(d, { ...json, credentials: '{"a":1}' }, { clientId: 'velho' }).config,
    ).toEqual({ mode: 'json' });
  });

  it('S3: bucket, ID da chave e chave secreta são obrigatórios; endereço, região e pasta são opcionais', () => {
    const d = byId('s3');
    expect(d.category).toBe('backup');
    expect(missingField(d, {}, false)).toBe('integrations.field.s3_bucket');
    expect(missingField(d, { bucket: 'b' }, false)).toBe('integrations.field.s3_access_key');
    expect(missingField(d, { bucket: 'b', accessKeyId: 'K' }, false)).toBe(
      'integrations.field.s3_secret',
    );
    const ok = {
      bucket: ' meu-bucket ',
      accessKeyId: 'K0041',
      credentials: 'segredo',
      endpoint: 'https://s3.us-west-004.backblazeb2.com',
      prefix: 'averitor',
    };
    expect(missingField(d, ok, false)).toBe('');
    expect(buildPayload(d, ok)).toEqual({
      config: {
        bucket: 'meu-bucket',
        accessKeyId: 'K0041',
        endpoint: 'https://s3.us-west-004.backblazeb2.com',
        prefix: 'averitor',
      },
      credentials: 'segredo',
    });
    expect(missingField(d, { bucket: 'b', accessKeyId: 'K' }, true)).toBe(''); // editar: a chave secreta em branco é mantida
  });

  it('conexões do Drive criadas antes do login com o Google abrem no modo JSON', () => {
    const legacy: Connection = {
      id: '9',
      kind: 'backup',
      provider: 'gdrive',
      name: 'Drive',
      config: { folderId: 'abc' },
      credentialsSet: true,
    };
    expect(initialValues(byId('gdrive'), legacy).mode).toBe('json');
    expect(
      initialValues(byId('gdrive'), { ...legacy, config: { mode: 'google', clientId: 'x' } }).mode,
    ).toBe('google');
  });

  it('GitHub registra o App por manifesto: a organização é opcional (vazio = conta pessoal)', () => {
    const gh = byId('github');
    const v = initialValues(gh);
    expect(v.authMode).toBe('manifest');
    expect(usesManifest(gh, v)).toBe(true);
    expect(missingField(gh, v, false)).toBe('');
    expect(usesManifest(gh, { ...v, authMode: 'app' })).toBe(false);
  });

  it('GitHub App já existente: exige App, organização e chave privada; o token pessoal exige só o token', () => {
    const gh = byId('github');
    const v = { authMode: 'app', org: '', appId: '', credentials: '' };
    expect(missingField(gh, v, false)).toBe('integrations.field.github_org');
    Object.assign(v, { org: 'acme', appId: '123' });
    expect(missingField(gh, v, false)).toBe('integrations.field.private_key');
    v.credentials = '-----BEGIN RSA PRIVATE KEY-----';
    expect(missingField(gh, v, false)).toBe('');
    expect(missingField(gh, { org: 'acme', authMode: 'token' }, false)).toBe(
      'integrations.field.token',
    );
    // a organização é um recurso pago do GitHub: com token, vazio usa a conta do dono do token
    expect(missingField(gh, { authMode: 'token', credentials: 'ghp' }, false)).toBe('');
    expect(
      buildPayload(gh, { authMode: 'token', org: '', credentials: 'ghp' }, { org: 'velha' }).config,
    ).toEqual({});
  });

  it('o modo de registro por manifesto só existe ao criar', () => {
    const f = byId('github').fields.find((x) => x.key === 'authMode')!;
    expect(f.createOnly).toEqual(['manifest']);
  });

  it('login com GitHub: os domínios são opcionais (em branco, só entram pessoas cadastradas)', () => {
    const g = byId('login-github');
    const v = { ...initialValues(g), clientId: 'Iv1.x', credentials: 's' };
    expect(missingField(g, v, false)).toBe('');
    expect(missingField(g, { ...v, enabled: 'false' }, false)).toBe('');
    expect(buildPayload(g, v).config.allowedEmailDomains ?? []).toEqual([]);
    const p = buildPayload(g, { ...v, allowedEmailDomains: 'acme.com', enabled: 'true' });
    expect(p.config).toEqual({
      clientId: 'Iv1.x',
      allowedEmailDomains: ['acme.com'],
      enabled: true,
      preset: 'github',
    });
    const off = buildPayload(g, { ...v, enabled: 'false' }, { baseUrl: 'https://api.github.com' });
    expect(off.config.enabled).toBe(false);
  });

  it('o login com GitHub criado pelo manifesto volta desligado ao editar', () => {
    const conn: Connection = {
      id: '3',
      kind: 'identity',
      provider: 'github',
      name: 'Login com GitHub (acme)',
      credentialsSet: true,
      config: { clientId: 'Iv1.x', preset: 'github', enabled: false, allowedEmailDomains: [] },
    };
    const i = integrationOf(conn);
    expect(i.id).toBe('login-github');
    expect(initialValues(i, conn).enabled).toBe('false');
  });

  it('o registro por manifesto passa a organização e o endereço da API ao servidor', () => {
    expect(githubRegisterPath(' acme ', '')).toBe('/api/v1/github-app/register?org=acme');
    expect(githubRegisterPath('', '')).toBe('/api/v1/github-app/register?');
    expect(githubRegisterPath('acme', 'https://ghe.acme.com/api/v3')).toBe(
      '/api/v1/github-app/register?org=acme&baseUrl=https%3A%2F%2Fghe.acme.com%2Fapi%2Fv3',
    );
  });

  it('GitHub App: envia authMode e ids; token pessoal não envia dados de App', () => {
    const gh = byId('github');
    const app = buildPayload(gh, {
      authMode: 'app',
      org: ' acme ',
      appId: '123',
      installationId: '',
      credentials: 'pem',
    });
    expect(app.config).toEqual({ authMode: 'app', org: 'acme', appId: '123' });
    expect(app.credentials).toBe('pem');
    const pat = buildPayload(
      gh,
      { authMode: 'token', org: 'acme', appId: '123', credentials: 'ghp' },
      { authMode: 'app', appId: '123', ownerType: 'org' },
    );
    expect(pat.config).toEqual({ org: 'acme', ownerType: 'org' });
    expect(pat.credentials).toBe('ghp');
  });

  it('o sufixo de domínio é campo obrigatório do destino de publicação', () => {
    const c = byId('coolify');
    expect(missingField(c, { baseUrl: 'https://c', credentials: 'x' }, false)).toBe(
      'integrations.field.domain_suffix',
    );
    expect(
      buildPayload(c, { baseUrl: 'https://c', domainSuffix: 'apps.acme.com', credentials: 'x' })
        .config,
    ).toEqual({
      baseUrl: 'https://c',
      domainSuffix: 'apps.acme.com',
    });
  });

  it('provedor de login guarda a marca e os domínios como lista; editar não exige o segredo de novo', () => {
    const g = byId('login-google');
    const v = {
      ...initialValues(g),
      clientId: 'cid',
      allowedEmailDomains: 'acme.com, filial.acme.com',
    };
    expect(missingField(g, v, false)).toBe('integrations.field.client_secret');
    expect(missingField(g, v, true)).toBe('');
    const p = buildPayload(g, { ...v, credentials: 's' });
    expect(p.config).toEqual({
      issuer: 'https://accounts.google.com',
      clientId: 'cid',
      allowedEmailDomains: ['acme.com', 'filial.acme.com'],
      preset: 'google',
    });
  });

  it('reconhece a integração de uma conexão cadastrada e volta os valores ao editar', () => {
    const conn: Connection = {
      id: '1',
      kind: 'identity',
      provider: 'oidc',
      name: 'Google',
      credentialsSet: true,
      config: {
        issuer: 'https://accounts.google.com',
        clientId: 'x',
        preset: 'google',
        allowedEmailDomains: ['acme.com', 'b.com'],
      },
    };
    const i = integrationOf(conn);
    expect(i.id).toBe('login-google');
    expect(initialValues(i, conn).allowedEmailDomains).toBe('acme.com, b.com');
    const gh: Connection = {
      id: '2',
      kind: 'repo',
      provider: 'github',
      name: 'g',
      credentialsSet: true,
      config: { authMode: 'app', org: 'acme', appId: '9' },
    };
    expect(integrationOf(gh).id).toBe('github');
    expect(initialValues(integrationOf(gh), gh)).toMatchObject({
      authMode: 'app',
      org: 'acme',
      appId: '9',
    });
    const legacy: Connection = { ...gh, config: { org: 'acme' } };
    expect(initialValues(integrationOf(legacy), legacy).authMode).toBe('token');
  });
});
