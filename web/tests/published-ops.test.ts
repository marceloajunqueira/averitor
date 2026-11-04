import { afterEach, beforeAll, describe, expect, it } from 'vitest';
import type { PublishedOpsApp } from '../src/api/operations-published-types';
import '../src/components/PublishedOpsSection';
import { PublishedOpsSection } from '../src/components/PublishedOpsSection';
import { setLocale } from '../src/i18n';

beforeAll(() => setLocale('pt-BR'));
afterEach(() => (document.body.innerHTML = ''));

const GB = 1024 ** 3;
const app = (over: Partial<PublishedOpsApp> = {}): PublishedOpsApp => ({
  appId: 'a1', appName: 'Orçamentos', areaName: 'Comercial', state: 'running', monitoring: 'ok', monitoringReason: '',
  memBytes: 256 * 1024 * 1024, cpuMillis: 120, storageBytes: 1 * GB, storageMeasuredAt: '2026-11-04T10:00:00Z', storageLimitBytes: 5 * GB, storageBand: 0, ...over,
});

async function draw(apps: PublishedOpsApp[]): Promise<ShadowRoot> {
  const el = document.createElement('published-ops-section') as PublishedOpsSection;
  el.apps = apps;
  document.body.appendChild(el);
  await el.updateComplete;
  return el.shadowRoot!;
}

describe('published-ops-section', () => {
  it('não desenha nada sem apps publicados', async () => {
    const root = await draw([]);
    expect(root.querySelector('section')).toBeNull();
  });

  it('mostra estado, memória, processamento em milésimos e armazenamento com o limite', async () => {
    const root = await draw([app()]);
    const text = root.textContent!;
    expect(text).toContain('Orçamentos');
    expect(text).toContain('Ligado');
    expect(text).toContain('256 MB');
    expect(text).toContain('120 milésimos de núcleo');
    expect(text).toContain('1 GB / 5 GB');
    expect(root.querySelector('.card')!.classList.contains('near')).toBe(false);
  });

  it('destaca 80% e 100% do limite, também em texto', async () => {
    const near = await draw([app({ storageBytes: 4.2 * GB, storageBand: 80 })]);
    expect(near.querySelector('.card')!.classList.contains('near')).toBe(true);
    expect(near.textContent).toContain('perto do limite');
    document.body.innerHTML = '';
    const over = await draw([app({ storageBytes: 6 * GB, storageBand: 100 })]);
    expect(over.querySelector('.card')!.classList.contains('over')).toBe(true);
    expect(over.textContent).toContain('acima do limite');
  });

  it('app parado não mostra memória nem processamento como se fossem atuais', async () => {
    const root = await draw([app({ state: 'stopped', memBytes: 0, cpuMillis: 0 })]);
    expect(root.textContent).toContain('Parado');
    expect(root.textContent).not.toContain('milésimos');
    expect(root.textContent).toContain('1 GB / 5 GB');
  });

  it('sem monitoramento mostra o motivo e nenhum consumo', async () => {
    const root = await draw([app({ monitoring: 'unavailable', monitoringReason: 'not_found_here', memBytes: 0, cpuMillis: 0 })]);
    expect(root.textContent).toContain('Sem monitoramento');
    expect(root.textContent).toContain('não está neste servidor');
    expect(root.textContent).not.toContain('Ligado');
    expect(root.textContent).not.toContain('milésimos');
  });

  it('armazenamento nunca medido não inventa valor', async () => {
    const root = await draw([app({ storageBytes: null, storageMeasuredAt: undefined })]);
    expect(root.textContent).toContain('ainda não medidos');
    expect(root.querySelector('[aria-label="Dados do app"][role="meter"]')).toBeNull();
  });
});
