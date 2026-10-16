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
  const base = {
    external: false,
    provider: 'cloudflare',
    mode: 'areas',
    areas: [
      { id: 'a1', name: 'Financeiro', selected: true, locked: false },
      { id: 'a2', name: 'Vendas', selected: false, locked: true },
    ],
    emails: [],
    canPublic: false,
    domains: [] as string[],
    canDomain: false,
    members: 3,
    loginConfigured: false,
  };

  async function mount(view: unknown, ready = 'Financeiro') {
    stubApi({ '/api/v1/apps/app1/publication/access': view });
    const el = document.createElement('access-panel') as HTMLElement & { appId: string };
    el.appId = 'app1';
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain(ready));
    return el;
  }

  it('mostra as três opções; para quem não é admin, público fica desativado e avisa', async () => {
    const el = await mount({ ...base, sync: { state: 'error', error: 'falhou' } });
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('Aberto para as áreas selecionadas');
    expect(text).toContain('Aberto para e-mails específicos');
    expect(text).toContain('Público');
    expect(text).toContain('Somente o administrador pode tornar um app público');
    expect(text).toContain('3 membros da área têm acesso');
    const chips = [...el.shadowRoot!.querySelectorAll<HTMLButtonElement>('.pick button')];
    expect(chips.map((c) => c.textContent!.trim())).toEqual(['Todas', 'Financeiro', 'Vendas']);
    expect(chips.map((c) => c.disabled)).toEqual([false, false, true]);
    expect(chips[2]!.title).toBe('(você não faz parte desta área)');
    expect(text).toContain('Falha ao sincronizar');
    expect(text).toContain('falhou');
    const radios = [...el.shadowRoot!.querySelectorAll<HTMLInputElement>('input[type=radio]')];
    expect(radios.map((r) => r.disabled)).toEqual([false, false, true, true]); // áreas, e-mails, domínio e público
    const save = el.shadowRoot!.querySelector<HTMLElement & { disabled: boolean }>(
      'md-filled-button',
    )!;
    expect(save.disabled).toBe(true); // nada mudou
  });

  it('"Todas" marca as áreas liberadas, sem mexer nas travadas, e desmarca ao clicar de novo', async () => {
    const areas = [
      { id: 'a1', name: 'Financeiro', selected: false, locked: false },
      { id: 'a2', name: 'Vendas', selected: false, locked: false },
      { id: 'a3', name: 'Diretoria', selected: false, locked: true },
    ];
    const el = await mount({ ...base, areas });
    const chips = () => [...el.shadowRoot!.querySelectorAll<HTMLButtonElement>('.pick button')];
    const pressed = () => chips().map((c) => c.getAttribute('aria-pressed'));
    chips()[0]!.click();
    await vi.waitFor(() => expect(pressed()).toEqual(['true', 'true', 'true', 'false']));
    chips()[0]!.click();
    await vi.waitFor(() => expect(pressed()).toEqual(['false', 'false', 'false', 'false']));
  });

  it('o admin escolhe público e só salva depois de confirmar o aviso', async () => {
    const el = await mount({ ...base, canPublic: true });
    const radios = el.shadowRoot!.querySelectorAll<HTMLInputElement>('input[type=radio]');
    expect(radios[3]!.disabled).toBe(false);
    radios[3]!.click();
    await vi.waitFor(() =>
      expect(el.shadowRoot?.textContent).toContain('Qualquer pessoa na internet'),
    );
    expect(el.shadowRoot!.querySelector('[role=alertdialog]')).not.toBeNull();
    const save = el.shadowRoot!.querySelector<HTMLElement & { disabled: boolean }>(
      'md-filled-button',
    )!;
    expect(save.disabled).toBe(true);
    const box = el.shadowRoot!.querySelector<HTMLElement & { checked: boolean }>(
      '[role=alertdialog] md-checkbox',
    )!;
    box.checked = true;
    box.dispatchEvent(new Event('change'));
    await vi.waitFor(() => expect(save.disabled).toBe(false));
  });

  it('modo e-mails mostra a lista e sem provedor externo explica que o acesso é de fora', async () => {
    const el = await mount({ ...base, mode: 'emails', emails: ['ana@acme.com'] }, 'Entram só');
    const field = el.shadowRoot!.querySelector<HTMLElement & { value: string }>(
      'md-outlined-text-field',
    )!;
    expect(field.value).toBe('ana@acme.com');
    document.body.innerHTML = '';
    const ext = await mount({ ...base, external: true, provider: '' }, 'Nenhum provedor');
    expect(ext.shadowRoot!.textContent).toContain('Nenhum provedor de acesso está configurado');
    expect(ext.shadowRoot!.querySelector('input[type=radio]')).toBeNull();
  });
});

describe('access-panel: aberto para o domínio', () => {
  const base = {
    external: false,
    provider: 'gateway',
    mode: 'areas',
    areas: [{ id: 'a1', name: 'Financeiro', selected: true, locked: false }],
    emails: [],
    canPublic: true,
    domains: [] as string[],
    canDomain: false,
    members: 1,
    loginConfigured: true,
  };

  async function mount(view: unknown, ready = 'Financeiro') {
    stubApi({ '/api/v1/apps/app1/publication/access': view });
    const el = document.createElement('access-panel') as HTMLElement & { appId: string };
    el.appId = 'app1';
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain(ready));
    return el;
  }
  const radio = (el: HTMLElement, mode: string) =>
    el.shadowRoot!.querySelector<HTMLInputElement>(`#mode-${mode}`);

  it('mostra a opção travada, com o motivo, quando o login dos apps não tem domínios', async () => {
    const el = await mount(base);
    expect(radio(el, 'domain')?.disabled).toBe(true);
    expect(el.shadowRoot!.textContent).toContain('Indisponível: o login dos apps');
  });

  it('oferece a opção a quem gere o acesso quando há domínios, mesmo sem poder tornar público', async () => {
    const el = await mount({ ...base, domains: ['acme.com'], canDomain: true, canPublic: false });
    expect(radio(el, 'domain')?.disabled).toBe(false);
    expect(radio(el, 'public')?.disabled).toBe(true);
  });

  it('mostra a opção travada, com o motivo, se o app está nesse modo mas o login ficou sem domínios', async () => {
    const el = await mount(
      { ...base, mode: 'domain', domains: [], canDomain: false },
      'Aberto para o domínio',
    );
    expect(radio(el, 'domain')?.disabled).toBe(true);
    expect(el.shadowRoot!.textContent).toContain('Indisponível: o login dos apps');
  });

  it('mantém a opção enquanto o app estiver nesse modo e lista os domínios', async () => {
    const el = await mount(
      { ...base, mode: 'domain', domains: ['acme.com'], canDomain: true },
      'Aberto para o domínio',
    );
    expect(radio(el, 'domain')?.checked).toBe(true);
    expect(el.shadowRoot!.textContent).toContain('Domínios liberados: acme.com');
  });
});
