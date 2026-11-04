import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { isSuspended, type Me } from '../src/api/client';
import { parseCentralRoute } from '../src/central/api';

beforeAll(async () => {
  HTMLElement.prototype.attachInternals = function () {
    return {
      setFormValue() {},
      setValidity() {},
      checkValidity: () => true,
      reportValidity: () => true,
      form: null,
      labels: [],
      states: new Set<string>(),
    } as unknown as ElementInternals;
  };
  await import('../src/central/CentralApp');
});

afterEach(() => {
  document.body.innerHTML = '';
  location.hash = '';
  vi.unstubAllGlobals();
});

function stubApi(routes: Record<string, { status?: number; body?: unknown }>) {
  const calls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const path = String(url);
      calls.push(`${init?.method ?? 'GET'} ${path.split('?')[0]}`);
      const r = routes[path.split('?')[0]!];
      if (!r) return new Response('{"error":{"code":"not_found"}}', { status: 404 });
      if (r.status === 204) return new Response(null, { status: 204 });
      return new Response(JSON.stringify(r.body ?? {}), { status: r.status ?? 200 });
    }),
  );
  return calls;
}

describe('rotas da central', () => {
  it('lê a seção e o identificador do hash', () => {
    expect(parseCentralRoute('')).toEqual({ view: 'tenants', id: '' });
    expect(parseCentralRoute('#/audit')).toEqual({ view: 'audit', id: '' });
    expect(parseCentralRoute('#/tenants/abc%20d')).toEqual({ view: 'tenants', id: 'abc d' });
  });

  it('tenant em remoção também mostra o ambiente suspenso', () => {
    const me = { user: { id: '1', email: 'a@b.c', name: 'A', role: 'user' }, areas: [] } as Me;
    expect(isSuspended({ ...me, tenantState: 'removing' })).toBe(true);
    expect(isSuspended({ ...me, tenantState: 'active' })).toBe(false);
    expect(isSuspended(me)).toBe(false);
  });
});

describe('central', () => {
  it('sem sessão e sem provedor ativo oferece o token de configuração', async () => {
    stubApi({
      '/api/v1/central/me': { status: 401, body: { error: { code: 'unauthorized' } } },
      '/central/auth/setup': { body: { open: true } },
    });
    const el = document.createElement('averitor-central');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('token de configuração'));
    expect(el.shadowRoot!.querySelector('md-filled-button')).not.toBeNull();
  });

  it('com provedor ativo oferece o botão de entrar', async () => {
    stubApi({
      '/api/v1/central/me': { status: 401, body: { error: { code: 'unauthorized' } } },
      '/central/auth/setup': { body: { open: false } },
    });
    const el = document.createElement('averitor-central');
    document.body.append(el);
    await vi.waitFor(() =>
      expect(
        el.shadowRoot?.querySelector('md-filled-button[href="/central/auth/login"]'),
      ).not.toBeNull(),
    );
  });

  it('super admin vê a navegação e a lista de tenants com o estado de cada um', async () => {
    stubApi({
      '/api/v1/central/me': { body: { email: 'ana@acme.com', displayName: 'Ana', source: 'env' } },
      '/api/v1/central/tenants': {
        body: {
          total: 2,
          items: [
            {
              id: 't1',
              slug: 'acme',
              name: 'Acme',
              state: 'active',
              host: 'acme.exemplo.com',
              company: {},
            },
            {
              id: 't2',
              slug: 'beta',
              name: 'Beta',
              state: 'suspended',
              host: 'beta.exemplo.com',
              company: {},
            },
          ],
        },
      },
    });
    const el = document.createElement('averitor-central');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('central-shell')).not.toBeNull());
    const shell = el.shadowRoot!.querySelector('central-shell')!;
    await vi.waitFor(() => expect(shell.shadowRoot?.querySelectorAll('nav a').length).toBe(7));
    const links = [...shell.shadowRoot!.querySelectorAll('nav a')].map((a) =>
      a.textContent?.trim(),
    );
    expect(links).toEqual([
      'Tenants',
      'Operação',
      'Servidores',
      'Backup',
      'Super admins',
      'Auditoria',
      'Login da central',
    ]);
    expect(shell.shadowRoot!.querySelector('nav a[aria-current="page"]')?.textContent?.trim()).toBe(
      'Tenants',
    );
    const page = el.shadowRoot!.querySelector('central-tenants-page')!;
    await vi.waitFor(() => expect(page.shadowRoot?.textContent).toContain('beta.exemplo.com'));
    const text = page.shadowRoot!.textContent!;
    expect(text).toContain('Ativo');
    expect(text).toContain('Suspenso');
  });

  it('o detalhe só oferece as ações que o estado permite', async () => {
    const detail = (state: string) => ({
      body: {
        tenant: {
          id: 't1',
          slug: 'acme',
          name: 'Acme',
          state,
          host: 'acme.exemplo.com',
          company: {},
          appsStopped: false,
        },
        admins: ['dono@acme.com'],
        invites: [],
        hosts: [{ host: 'acme.exemplo.com', kind: 'primary', expiresAt: '' }],
      },
    });
    stubApi({ '/api/v1/central/tenants/t1': detail('suspended') });
    const el = document.createElement('central-tenant-page');
    el.tenantId = 't1';
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('dono@acme.com'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('Reativar');
    expect(text).not.toContain('Suspender');
    expect(text).toContain('Remover tenant');
  });

  it('abre uma sessão de suporte com motivo obrigatório e mostra o link de uso único', async () => {
    const opened = vi.fn();
    vi.stubGlobal('open', opened);
    // o diálogo do Material usa a rolagem e o <dialog> nativo, que o jsdom não tem
    HTMLDialogElement.prototype.showModal = function () {
      this.open = true;
    };
    HTMLDialogElement.prototype.close = function () {
      this.open = false;
    };
    Element.prototype.animate = function () {
      return { finished: Promise.resolve(), cancel() {} } as unknown as Animation;
    };
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    const calls = stubApi({
      '/api/v1/central/tenants/t1': {
        body: {
          tenant: {
            id: 't1',
            slug: 'acme',
            name: 'Acme',
            state: 'active',
            host: 'acme.exemplo.com',
            company: {},
            appsStopped: false,
          },
          admins: ['dono@acme.com'],
          invites: [],
          hosts: [{ host: 'acme.exemplo.com', kind: 'primary', expiresAt: '' }],
        },
      },
      '/api/v1/central/tenants/t1/support-session': {
        status: 201,
        body: {
          sessionId: 's1',
          url: 'https://acme.exemplo.com/auth/support?ticket=abc',
          expiresAt: '2026-10-21T14:00:00Z',
        },
      },
    });
    const el = document.createElement('central-tenant-page');
    el.tenantId = 't1';
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('Entrar como suporte'));
    const button = [...el.shadowRoot!.querySelectorAll('md-outlined-button')].find((b) =>
      b.textContent?.includes('Entrar como suporte'),
    )!;
    (button as HTMLElement).click();
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('md-filled-button')).not.toBeNull());
    const submit = [...el.shadowRoot!.querySelectorAll('md-filled-button')].find((b) =>
      b.textContent?.includes('Abrir sessão de suporte'),
    ) as HTMLElement & { disabled: boolean };
    expect(submit.disabled).toBe(true);
    const field = el.shadowRoot!.querySelector('md-outlined-text-field') as HTMLElement & {
      value: string;
    };
    field.value = 'ajudar com o login';
    field.dispatchEvent(new Event('input', { bubbles: true }));
    await vi.waitFor(() => expect(submit.disabled).toBe(false));
    submit.click();
    await vi.waitFor(() =>
      expect(calls).toContain('POST /api/v1/central/tenants/t1/support-session'),
    );
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('auth/support?ticket=abc'));
    expect(opened).toHaveBeenCalledWith(
      'https://acme.exemplo.com/auth/support?ticket=abc',
      '_blank',
      'noopener',
    );
  });

  it('edita o nome e os dados da empresa do tenant', async () => {
    HTMLDialogElement.prototype.showModal = function () {
      this.open = true;
    };
    HTMLDialogElement.prototype.close = function () {
      this.open = false;
    };
    Element.prototype.animate = function () {
      return { finished: Promise.resolve(), cancel() {} } as unknown as Animation;
    };
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        observe() {}
        unobserve() {}
        disconnect() {}
      },
    );
    const bodies: unknown[] = [];
    const detail = {
      tenant: {
        id: 't1',
        slug: 'avt1',
        name: 'Craftero',
        state: 'active',
        host: 'avt1.exemplo.com',
        company: { legalName: 'Antiga SA' },
        appsStopped: false,
      },
      admins: ['dono@acme.com'],
      invites: [],
      hosts: [{ host: 'avt1.exemplo.com', kind: 'primary', expiresAt: '' }],
    };
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string, init?: RequestInit) => {
        if (init?.method === 'PATCH') {
          bodies.push(JSON.parse(String(init.body)));
          return new Response(JSON.stringify(detail.tenant), { status: 200 });
        }
        return new Response(JSON.stringify(detail), { status: 200 });
      }),
    );
    const el = document.createElement('central-tenant-page');
    el.tenantId = 't1';
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('Editar nome e dados'));
    const open = [...el.shadowRoot!.querySelectorAll('md-outlined-button')].find((b) =>
      b.textContent?.includes('Editar nome e dados'),
    ) as HTMLElement;
    open.click();
    await vi.waitFor(() =>
      expect(el.shadowRoot?.querySelectorAll('md-outlined-text-field').length).toBeGreaterThan(1),
    );
    const name = el.shadowRoot!.querySelector('md-outlined-text-field') as HTMLElement & {
      value: string;
    };
    expect(name.value).toBe('Craftero');
    name.value = 'Marcelo Tenant 1';
    name.dispatchEvent(new Event('input', { bubbles: true }));
    const save = [...el.shadowRoot!.querySelectorAll('md-filled-button')].find((b) =>
      b.textContent?.includes('Salvar'),
    ) as HTMLElement;
    await vi.waitFor(() =>
      expect((save as HTMLElement & { disabled: boolean }).disabled).toBe(false),
    );
    save.click();
    await vi.waitFor(() => expect(bodies.length).toBe(1));
    expect(bodies[0]).toMatchObject({
      name: 'Marcelo Tenant 1',
      company: { legalName: 'Antiga SA' },
    });
  });
});
