import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { Operations, WorkspaceOps } from '../src/api/types';
import { setLocale } from '../src/i18n';

beforeAll(async () => {
  HTMLElement.prototype.attachInternals = function () {
    return { setFormValue() {}, setValidity() {}, checkValidity: () => true, reportValidity: () => true, form: null, labels: [], states: new Set<string>() } as unknown as ElementInternals;
  };
  setLocale('pt-BR');
  await import('../src/pages/OperationsPage');
});

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

const MB = 1024 ** 2;
const ws = (name: string, state: string, memMB: number, diskMB: number): WorkspaceOps => ({
  appId: name, appName: name, areaName: 'Área', state, memBytes: memMB * MB, cpuMillis: 0, memLimitBytes: 2048 * MB, cpuLimitMillis: 1000,
  diskBytes: diskMB * MB, diskLimitBytes: 1024 * MB, workspaceId: `w-${name}`,
});

async function draw(workspaces: WorkspaceOps[]): Promise<ShadowRoot> {
  const ops: Operations = { running: 0, max: 5, workspaces };
  vi.stubGlobal('fetch', vi.fn(async (url: string) => new Response(JSON.stringify(String(url).includes('queue') ? [] : ops), { status: 200 })));
  const el = document.createElement('operations-page') as HTMLElement & { updateComplete: Promise<boolean> };
  document.body.append(el);
  await vi.waitFor(() => expect(el.shadowRoot!.querySelector('.ws-grid')).toBeTruthy());
  return el.shadowRoot!;
}

const names = (g: Element) => [...g.querySelectorAll('.ws-title strong')].map((n) => n.textContent);

describe('tela de operações: ambientes', () => {
  it('separa ligados e desligados e ordena cada grupo pelo maior consumo de memória', async () => {
    const root = await draw([
      ws('parado-pequeno', 'stopped', 0, 10),
      ws('leve', 'running', 100, 5),
      ws('parado-grande', 'stopped', 0, 500),
      ws('pesado', 'running', 900, 5),
      ws('ligando', 'starting', 300, 5),
    ]);
    const groups = [...root.querySelectorAll('.ws-group')];
    expect(groups).toHaveLength(2);
    expect(groups[0]!.querySelector('h2')!.textContent).toContain('Ambientes ligados');
    expect(names(groups[0]!)).toEqual(['pesado', 'ligando', 'leve']);
    expect(groups[1]!.querySelector('h2')!.textContent).toContain('Ambientes desligados');
    expect(names(groups[1]!)).toEqual(['parado-grande', 'parado-pequeno']);
    expect(root.querySelector<HTMLSelectElement>('select.filter')!.value).toBe('memory');
  });

  it('não mostra o grupo que está vazio', async () => {
    const root = await draw([ws('a', 'stopped', 0, 10)]);
    const groups = [...root.querySelectorAll('.ws-group')];
    expect(groups).toHaveLength(1);
    expect(groups[0]!.querySelector('h2')!.textContent).toContain('desligados');
  });
});
