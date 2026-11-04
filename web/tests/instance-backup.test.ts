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
  await import('../src/components/InstanceBackupPanel');
});

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const listing = (over: Record<string, unknown> = {}) => ({
  backups: [
    {
      name: 'averitor-20261104-030000-auto.tar.gz.enc',
      kind: 'auto',
      createdAt: '2026-11-04T03:00:00Z',
      sizeBytes: 2 * 1024 * 1024,
      local: true,
      external: true,
    },
  ],
  busy: false,
  storage: 'both',
  externalName: 'B2',
  externalError: false,
  localBytes: 2 * 1024 * 1024,
  externalBytes: 2 * 1024 * 1024,
  retentionDays: 7,
  hour: 3,
  lastError: '',
  lastErrorAt: '',
  ...over,
});

function stub(routes: Record<string, { status?: number; body: unknown }>) {
  const calls: { url: string; method: string }[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const method = init?.method ?? 'GET';
      calls.push({ url: String(url), method });
      const r = routes[`${method} ${url}`];
      if (!r) return new Response('{}', { status: 404 });
      return new Response(JSON.stringify(r.body), { status: r.status ?? 200 });
    }),
  );
  return calls;
}

async function mount(attrs: Record<string, string> = {}) {
  const el = document.createElement('instance-backup-panel');
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  document.body.append(el);
  await el.updateComplete;
  return el;
}

describe('painel de backup do Averitor', () => {
  it('mostra o destino, o tamanho e a lista de backups', async () => {
    stub({ 'GET /api/v1/instance-backups': { body: listing() } });
    const el = await mount();
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('Backup do Averitor'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('B2');
    expect(text).toContain('2 MB');
    expect(text).toContain('Automático');
    expect(text).toContain('Averitor Padrão + Backup externo');
  });

  it('some quando a rota não existe (multi-tenant)', async () => {
    stub({});
    const el = await mount();
    await new Promise((r) => setTimeout(r, 20));
    expect(el.shadowRoot?.querySelector('h2')).toBeNull();
  });

  it('fazer agora pede confirmação e chama o POST', async () => {
    const calls = stub({
      'GET /api/v1/instance-backups': { body: listing() },
      'POST /api/v1/instance-backups': { status: 202, body: {} },
    });
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    const el = await mount();
    await vi.waitFor(() => expect(el.shadowRoot?.querySelector('md-filled-button')).not.toBeNull());
    (el.shadowRoot!.querySelector('md-filled-button') as HTMLElement).click();
    await vi.waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
    await vi.waitFor(() =>
      expect(el.shadowRoot?.textContent).toContain('Backup do Averitor iniciado.'),
    );
  });

  it('mostra o motivo da última falha', async () => {
    stub({
      'GET /api/v1/instance-backups': {
        body: listing({ lastError: 'disco cheio', lastErrorAt: '2026-11-04T03:00:00Z' }),
      },
    });
    const el = await mount();
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('disco cheio'));
  });

  it('na central lê o listing e usa as rotas da central', async () => {
    const calls = stub({
      'GET /api/v1/central/backup': {
        body: { settings: {}, listing: listing({ backups: null, storage: 'local' }) },
      },
      'POST /api/v1/central/backup/run': { status: 202, body: {} },
    });
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    const el = await mount({
      central: '',
      'list-url': '/api/v1/central/backup',
      'run-url': '/api/v1/central/backup/run',
    });
    await vi.waitFor(() =>
      expect(el.shadowRoot?.textContent).toContain('Nenhum backup do Averitor ainda.'),
    );
    (el.shadowRoot!.querySelector('md-filled-button') as HTMLElement).click();
    await vi.waitFor(() =>
      expect(calls.some((c) => c.url === '/api/v1/central/backup/run')).toBe(true),
    );
  });
});
