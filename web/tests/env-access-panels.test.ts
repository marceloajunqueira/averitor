import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

beforeAll(async () => {
  // o jsdom não implementa ElementInternals por inteiro, que os botões e campos Material usam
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
  await import('../src/components/EnvPanel');
  await import('../src/components/AccessPanel');
});

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

function stubApi(routes: Record<string, unknown>): void {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      const body = routes[String(url).split('?')[0]!];
      return body === undefined
        ? new Response('{"error":{"code":"not_found"}}', { status: 404 })
        : new Response(JSON.stringify(body), { status: 200 });
    }),
  );
}

describe('env-panel', () => {
  it('nunca mostra o valor de um segredo e só habilita aplicar com mudanças pendentes', async () => {
    stubApi({
      '/api/v1/apps/app1/publication/env': {
        pendingChanges: 1,
        vars: [
          {
            name: 'API_URL',
            isSecret: false,
            required: false,
            source: 'declared',
            state: 'set',
            pending: false,
            set: true,
            value: 'https://api.acme.com',
          },
          {
            name: 'API_TOKEN',
            isSecret: true,
            required: true,
            source: 'declared',
            state: 'set',
            pending: true,
            set: true,
          },
        ],
      },
    });
    const el = document.createElement('env-panel') as HTMLElement & { appId: string };
    el.appId = 'app1';
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('API_TOKEN'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('https://api.acme.com');
    expect(text).toContain('••••••••');
    expect(text).toContain('Aplicar e reiniciar (1)');
    expect(text).toContain('Obrigatória');
    expect(el.shadowRoot!.querySelectorAll('input[type=password]').length).toBe(0);
  });
});

describe('access-panel', () => {
  it('lista as concessões e só mostra a escolha pública depois do aviso', async () => {
    stubApi({
      '/api/v1/apps/app1/publication/access': {
        visibility: 'protected',
        grants: [
          { email: 'ana@acme.com', grantedBy: 'admin@acme.com', createdAt: '2026-01-01T00:00:00Z' },
        ],
        members: 3,
        loginConfigured: false,
      },
      '/api/v1/settings': { revocationMinutes: 7 },
    });
    const el = document.createElement('access-panel') as HTMLElement & { appId: string };
    el.appId = 'app1';
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('ana@acme.com'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('O login dos apps não está configurado');
    expect(text).toContain('3 membros da área têm acesso');
    expect(text).toContain('em até 7 minutos');
    expect(text).not.toContain('Qualquer pessoa na internet');
    el.shadowRoot!.querySelector<HTMLElement>('md-outlined-button')!.click();
    await vi.waitFor(() =>
      expect(el.shadowRoot?.textContent).toContain('Qualquer pessoa na internet'),
    );
    expect(el.shadowRoot!.querySelector('[role=alertdialog]')).not.toBeNull();
  });
});
