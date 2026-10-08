import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import type { PublicationPanel } from '../src/components/PublicationPanel';

// o jsdom não implementa ElementInternals por inteiro, que os botões e campos Material usam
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
  await import('../src/components/PublicationPanel');
});

const summary = {
  state: 'failed',
  address: 'https://orcamento.apps.acme.com',
  visibility: 'public',
  publicationMgmtEnabled: true,
  pendingChanges: 2,
  pinnedCommit: 'aaaa1111dddd4444',
  capabilities: {
    envs: true,
    restart: true,
    appLogs: true,
    pinnedCommit: true,
    deploymentLog: true,
  },
  gateway: { receivingTraffic: false },
  latest: {
    id: 'pf',
    source: 'push',
    state: 'failed',
    stage: 'failed',
    failedStage: 'building',
    active: false,
    startedAt: '2026-01-02T10:00:00Z',
    stages: [{ stage: 'queued', at: '2026-01-02T10:00:00Z' }],
  },
};

function mockFetch(routes: Record<string, unknown>) {
  const calls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const path = String(url).split('?')[0]!;
      calls.push(`${init?.method ?? 'GET'} ${path}`);
      const body = routes[path];
      if (body === undefined)
        return new Response('{"error":{"code":"not_found"}}', { status: 404 });
      return new Response(JSON.stringify(body), { status: 200 });
    }),
  );
  return calls;
}

async function mount(admin: boolean): Promise<PublicationPanel> {
  const el = document.createElement('publication-panel') as PublicationPanel;
  el.appId = 'app1';
  el.admin = admin;
  document.body.append(el);
  await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('Falhou'));
  return el;
}

describe('publication-panel', () => {
  beforeEach(() => {
    mockFetch({
      '/api/v1/apps/app1/publication': summary,
      '/api/v1/apps/app1/publications/pf/log': {
        text: 'npm ERR! build quebrou',
        nextOffset: 22,
        done: true,
        truncated: false,
        source: 'stored',
      },
    });
  });
  afterEach(() => {
    document.body.innerHTML = '';
    vi.unstubAllGlobals();
  });

  it('mostra falha com etapa, log guardado, versão fixada e aviso de público', async () => {
    const el = await mount(true);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('npm ERR! build quebrou'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('Falhou na etapa: Construindo');
    expect(text).toContain('Versão fixada: aaaa1111');
    expect(text).toContain('Público');
    expect(text).toContain('2 variáveis aguardam aplicação');
    // versão fixada: sem "Republicar", com a volta ao código mais recente
    expect(text).not.toContain('Republicar');
    expect(text).toContain('Voltar a seguir o código mais recente');
  });

  it('só o admin tem a aba de acesso', async () => {
    const admin = await mount(true);
    expect(admin.shadowRoot!.querySelector('#tab-access')).not.toBeNull();
    document.body.innerHTML = '';
    const member = await mount(false);
    expect(member.shadowRoot!.querySelector('#tab-access')).toBeNull();
    expect(member.shadowRoot!.querySelector('#tab-summary')?.getAttribute('aria-selected')).toBe(
      'true',
    );
  });
});
