import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { setLocale } from '../src/i18n';

beforeAll(async () => {
  HTMLElement.prototype.attachInternals = function () {
    return { setFormValue() {}, setValidity() {}, checkValidity: () => true, reportValidity: () => true, form: null, labels: [], states: new Set<string>() } as unknown as ElementInternals;
  };
  setLocale('pt-BR');
  await import('../src/pages/AppsPage');
});

beforeEach(() => sessionStorage.clear());
afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

const app = (id: string, areaId: string, state: string) => ({
  id, name: `app-${id}`, areaId, areaName: areaId, recipeId: 'r', publicUrl: '', terminalEnabled: false, publicationMgmtEnabled: false,
  visibility: 'private', workspaceState: state, lastPublicationStatus: '', createdAt: '2026-01-01T00:00:00Z',
});
const data: Record<string, unknown> = {
  '/api/v1/apps': [app('1', 'a1', 'running'), app('2', 'a2', 'stopped'), app('3', 'a1', 'stopped')],
  '/api/v1/areas': [{ id: 'a1', name: 'Vendas' }, { id: 'a2', name: 'RH' }],
  '/api/v1/folders': [],
  '/api/v1/ai-keys': [],
  '/api/v1/recipes': [],
};

async function open(): Promise<ShadowRoot> {
  vi.stubGlobal('fetch', vi.fn(async (url: string) => new Response(JSON.stringify(data[String(url).split('?')[0]] ?? []), { status: 200 })));
  const el = document.createElement('apps-page') as HTMLElement;
  document.body.append(el);
  await vi.waitFor(() => expect(el.shadowRoot!.querySelector('select.filter')).toBeTruthy());
  return el.shadowRoot!;
}

const selects = (r: ShadowRoot) => [...r.querySelectorAll<HTMLSelectElement>('select.filter')];
const pick = async (s: HTMLSelectElement, v: string) => {
  s.value = v;
  s.dispatchEvent(new Event('change'));
  await new Promise((r) => setTimeout(r, 0));
};

describe('listagem de apps: filtros na sessão do navegador', () => {
  it('guarda os filtros e volta filtrado ao reabrir a tela', async () => {
    let root = await open();
    await pick(selects(root)[0]!, 'a1');
    await pick(selects(root)[2]!, 'stopped');
    expect(JSON.parse(sessionStorage.getItem('averitor.apps.filters')!)).toEqual({ area: 'a1', folder: '', state: 'stopped' });
    document.body.innerHTML = '';

    root = await open();
    expect(selects(root)[0]!.value).toBe('a1');
    expect(selects(root)[2]!.value).toBe('stopped');
    expect(root.textContent).toContain('app-3');
    expect(root.textContent).not.toContain('app-1');
    expect(root.textContent).not.toContain('app-2');
  });

  it('descarta o filtro de uma área que não existe mais', async () => {
    sessionStorage.setItem('averitor.apps.filters', JSON.stringify({ area: 'apagada', folder: 'x', state: '' }));
    const root = await open();
    expect(selects(root)[0]!.value).toBe('');
    expect(root.textContent).toContain('app-1');
    expect(JSON.parse(sessionStorage.getItem('averitor.apps.filters')!)).toEqual({ area: '', folder: '', state: '' });
  });

  it('ignora um valor corrompido na sessão', async () => {
    sessionStorage.setItem('averitor.apps.filters', '{nao é json');
    const root = await open();
    expect(selects(root)[0]!.value).toBe('');
  });
});
