import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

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
  await import('../src/pages/BackupsPage');
  await import('../src/pages/AppBackupsPage');
});

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

const settings = { backupStorage: 'local', backupConnectionId: '', backupRetentionDays: 7, backupHour: 3, language: 'pt-BR' };
const overview = (over: Record<string, unknown> = {}) => ({
  storage: 'local',
  connectionId: '',
  externalName: '',
  externalError: false,
  count: 3,
  localBytes: 5 * 1024 * 1024,
  externalBytes: 0,
  apps: [
    { appId: 'a1', appName: 'orcamento', areaId: 'ar1', count: 2, localBytes: 3 * 1024 * 1024, externalBytes: 0, lastAt: '2026-10-20T03:00:00Z', busy: '', unavailable: false },
    { appId: 'a2', appName: 'estoque', areaId: 'ar1', count: 1, localBytes: 2 * 1024 * 1024, externalBytes: 0, lastAt: '', busy: 'backup', unavailable: false },
  ],
  ...over,
});

function stub(routes: Record<string, unknown>) {
  const calls: { url: string; method: string; body?: string }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ url: String(url), method, body: init?.body as string | undefined });
      const key = Object.keys(routes).find((k) => String(url).startsWith(k));
      if (!key) return new Response('{}', { status: 404 });
      return new Response(JSON.stringify(routes[key]), { status: 200 });
    }),
  );
  return calls;
}

describe('página central de backups', () => {
  it('lista os apps com área, quantidade e tamanho, e os cartões somam o espaço', async () => {
    stub({
      '/api/v1/settings': settings,
      '/api/v1/connections': [],
      '/api/v1/areas': [{ id: 'ar1', name: 'Financeiro', slug: 'fin' }],
      '/api/v1/backups': overview(),
    });
    const el = document.createElement('backups-page');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('estoque'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('orcamento');
    expect(text).toContain('Financeiro');
    expect(text).toContain('5 MB');
    expect(text).toContain('Fazendo backup');
    // sem destino externo não há coluna nem cartão do externo
    expect(text).not.toContain('No externo');
    const rows = el.shadowRoot!.querySelectorAll('tbody tr.app');
    expect(rows.length).toBe(2);
  });

  it('clicar num app abre os backups dele', async () => {
    stub({
      '/api/v1/settings': settings,
      '/api/v1/connections': [],
      '/api/v1/areas': [],
      '/api/v1/backups': overview(),
    });
    const push = vi.spyOn(history, 'pushState');
    const el = document.createElement('backups-page');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('tbody tr.app')).toBeTruthy());
    (el.shadowRoot!.querySelector('tbody tr.app button.link') as HTMLElement).click();
    expect(push.mock.calls.at(-1)?.[2]).toContain('/admin/apps/a1/backups');
    push.mockRestore();
  });

  it('com destino externo mostra o tamanho no externo e o aviso quando ele não responde', async () => {
    stub({
      '/api/v1/settings': { ...settings, backupStorage: 'both', backupConnectionId: 'c1' },
      '/api/v1/connections': [{ id: 'c1', kind: 'backup', provider: 'gdrive', name: 'Drive da empresa', config: {}, credentialsSet: true }],
      '/api/v1/areas': [],
      '/api/v1/backups': overview({
        storage: 'both',
        connectionId: 'c1',
        externalName: 'Drive da empresa',
        externalError: true,
        externalBytes: 7 * 1024 * 1024,
      }),
    });
    const el = document.createElement('backups-page');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('estoque'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('No externo');
    expect(text).toContain('7 MB');
    expect(text).toContain('Drive da empresa não respondeu');
  });

  it('com o servidor desligado como destino, não mostra o tamanho local (só o externo)', async () => {
    stub({
      '/api/v1/settings': { ...settings, backupStorage: 'external', backupConnectionId: 'c1' },
      '/api/v1/connections': [{ id: 'c1', kind: 'backup', provider: 'gdrive', name: 'Drive da empresa', config: {}, credentialsSet: true }],
      '/api/v1/areas': [],
      '/api/v1/backups': overview({
        storage: 'external',
        connectionId: 'c1',
        externalName: 'Drive da empresa',
        localBytes: 0,
        externalBytes: 5 * 1024 * 1024,
        apps: overview().apps.map((a) => ({ ...a, localBytes: 0, externalBytes: 2 * 1024 * 1024 })),
      }),
    });
    const el = document.createElement('backups-page');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('estoque'));
    const headers = [...el.shadowRoot!.querySelectorAll('th')].map((h) => h.textContent?.trim());
    expect(headers).toContain('No externo');
    expect(headers).not.toContain('Averitor Padrão');
    expect(el.shadowRoot!.querySelectorAll('.stat .label').length).toBe(3);
  });

  it('mostra o destino atual e leva às Configurações para mudá-lo', async () => {
    stub({ '/api/v1/areas': [], '/api/v1/backups': overview({ storage: 'both', externalName: 'Drive da empresa' }) });
    const push = vi.spyOn(history, 'pushState');
    const el = document.createElement('backups-page');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('estoque'));
    expect(el.shadowRoot!.textContent).toContain('Destino dos backups: No Averitor Padrão e no backup externo (Drive da empresa).');
    expect(el.shadowRoot!.querySelector('md-outlined-select')).toBeNull();
    const change = [...el.shadowRoot!.querySelectorAll('md-text-button')].find((b) => b.textContent?.includes('Alterar em Configurações')) as HTMLElement;
    change.click();
    expect(push.mock.calls.at(-1)?.[2]).toContain('/admin/settings?tab=backups');
    push.mockRestore();
  });
});

describe('backup de tudo', () => {
  it('o botão pede confirmação, dispara o backup geral e conta quantos apps entraram', async () => {
    const calls: { url: string; method: string }[] = [];
    vi.stubGlobal('confirm', () => true);
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string, init?: RequestInit) => {
        const method = init?.method ?? 'GET';
        calls.push({ url: String(url), method });
        if (method === 'POST') return new Response(JSON.stringify({ started: 2, skipped: 1 }), { status: 202 });
        const body = String(url).startsWith('/api/v1/areas') ? [] : overview();
        return new Response(JSON.stringify(body), { status: 200 });
      }),
    );
    const el = document.createElement('backups-page');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('estoque'));
    const button = [...el.shadowRoot!.querySelectorAll('md-filled-button')].find((b) => b.textContent?.includes('Fazer backup de tudo agora')) as HTMLElement;
    button.click();
    await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST' && c.url === '/api/v1/backups')).toBe(true));
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('Backup iniciado em 2 apps'));
    expect(el.shadowRoot!.textContent).toContain('1 ficaram de fora');
  });
});

describe('backups de um app', () => {
  it('mostra os cartões de tamanho e onde cada backup está guardado', async () => {
    stub({
      '/api/v1/apps/a1/backups': {
        appName: 'orcamento',
        busy: '',
        storage: 'both',
        externalName: 'Drive da empresa',
        externalError: false,
        localBytes: 2 * 1024 * 1024,
        externalBytes: 3 * 1024 * 1024,
        backups: [
          { name: '20261020T030000Z-auto.tar.gz', kind: 'auto', createdAt: '2026-10-20T03:00:00Z', sizeBytes: 2 * 1024 * 1024, local: true, external: true },
          { name: '20261019T030000Z-auto.tar.gz', kind: 'auto', createdAt: '2026-10-19T03:00:00Z', sizeBytes: 1024 * 1024, local: false, external: true },
        ],
      },
    });
    const el = document.createElement('app-backups-page') as HTMLElement & { params: Record<string, string> };
    el.params = { id: 'a1' };
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('Backups de orcamento'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('Averitor Padrão');
    expect(text).toContain('No backup externo');
    expect(text).toContain('5 MB'); // total ocupado
    expect(text).toContain('Drive da empresa');
    expect(el.shadowRoot!.querySelectorAll('tbody tr').length).toBe(2);
    expect(el.shadowRoot!.querySelectorAll('tbody tr')[1]!.textContent).not.toContain('Averitor Padrão');
  });

  it('mostra o andamento do envio ao destino externo e o motivo da última falha', async () => {
    const base = {
      appName: 'orcamento',
      storage: 'external',
      externalName: 'Drive da empresa',
      externalError: false,
      localBytes: 0,
      externalBytes: 0,
      backups: [],
      step: '',
      done: 0,
      total: 0,
      lastError: '',
      lastErrorAt: '',
    };
    stub({ '/api/v1/apps/a1/backups': { ...base, busy: 'backup', step: 'upload', done: 5 * 1024 * 1024, total: 20 * 1024 * 1024 } });
    let el = document.createElement('app-backups-page') as HTMLElement & { params: Record<string, string> };
    el.params = { id: 'a1' };
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('Enviando ao Drive da empresa… 5 MB de 20 MB (25%)'));
    document.body.innerHTML = '';

    stub({ '/api/v1/apps/a1/backups': { ...base, busy: '', lastError: 'envio ao destino externo: Google Drive: Service Accounts do not have storage quota. (HTTP 403)', lastErrorAt: '2026-10-20T03:00:00Z' } });
    el = document.createElement('app-backups-page') as HTMLElement & { params: Record<string, string> };
    el.params = { id: 'a1' };
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('A última operação falhou'));
    expect(el.shadowRoot!.textContent).toContain('do not have storage quota');
  });
});
