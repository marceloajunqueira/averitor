import { render } from 'lit';
import { beforeAll, describe, expect, it } from 'vitest';
import '../src/components/QuotaCard';
import { QuotaCard } from '../src/components/QuotaCard';
import { emptyQuota, parseQuota, quotaFormOf } from '../src/components/quota-fields';
import type { QuotaUsage } from '../src/central/api';
import { setLocale } from '../src/i18n';

beforeAll(() => setLocale('pt-BR'));

const gb = 1024 ** 3;
const item = (used: number, limit: number | null) => ({
  used,
  limit,
  available: limit == null ? null : Math.max(0, limit - used),
  band: (limit == null ? 0 : used / limit >= 1 ? 100 : used / limit >= 0.8 ? 80 : 0) as 0 | 80 | 100,
});
const usage = (over: Partial<QuotaUsage> = {}): QuotaUsage => ({
  hasLimits: true,
  limits: {},
  memory: item(2 * gb, 4 * gb),
  cpu: item(2000, 4000),
  disk: item(5 * gb, null),
  running: item(3, 3),
  created: item(4, 10),
  real: { memBytes: gb, cpuMillis: 640 },
  overLimit: true,
  measuredAt: '2026-10-27T14:00:00Z',
  ...over,
});

async function draw(u: QuotaUsage): Promise<QuotaCard> {
  const el = document.createElement('quota-card') as QuotaCard;
  el.usage = u;
  document.body.appendChild(el);
  await el.updateComplete;
  return el;
}

describe('quota-card', () => {
  it('mostra um medidor por limite, "sem limite" quando não há e o estado em texto', async () => {
    const el = await draw(usage());
    const root = el.shadowRoot!;
    expect(root.querySelectorAll('[role="meter"]').length).toBe(4); // o disco não tem limite: sem barra
    expect(root.textContent).toContain('2 GB de 4 GB');
    expect(root.textContent).toContain('sem limite');
    expect(root.textContent).toContain('acima do limite'); // ambientes ligados 3 de 3
    expect(root.textContent).toContain('Disponível: 2 GB');
    expect(root.textContent).toContain('0,64 núcleos');
    const running = [...root.querySelectorAll('[role="meter"]')].find((m) => m.getAttribute('aria-label') === 'ambientes ligados')!;
    expect(running.getAttribute('aria-valuenow')).toBe('100');
    el.remove();
  });

  it('avisa que nada foi desligado quando está acima do limite e diz que ainda está medindo', async () => {
    const el = await draw(usage({ measuredAt: '' }));
    expect(el.shadowRoot!.textContent).toContain('Nada foi desligado');
    expect(el.shadowRoot!.textContent).toContain('Medindo o consumo');
    el.remove();
    const none = await draw(usage({ overLimit: false }));
    expect(none.shadowRoot!.textContent).not.toContain('Nada foi desligado');
    none.remove();
  });

  it('não desenha nada sem dados', async () => {
    const el = document.createElement('quota-card') as QuotaCard;
    document.body.appendChild(el);
    await el.updateComplete;
    expect(el.shadowRoot!.querySelector('.card')).toBeNull();
    el.remove();
    render('', document.createElement('div'));
  });
});

describe('quota-fields', () => {
  it('vazio é sem limite, CPU em núcleos vira milésimos e valores inválidos são recusados', () => {
    expect(parseQuota(emptyQuota())).toEqual({ limits: { memoryMb: null, cpuMillis: null, diskMb: null, maxRunning: null, maxCreated: null } });
    expect(parseQuota({ ...emptyQuota(), cpu: '1,5', memory: '2048', running: '3' })).toEqual({
      limits: { memoryMb: 2048, cpuMillis: 1500, diskMb: null, maxRunning: 3, maxCreated: null },
    });
    for (const bad of [{ memory: '0' }, { running: '-1' }, { created: '2.5' }, { disk: 'abc' }, { cpu: '0' }]) {
      expect('error' in parseQuota({ ...emptyQuota(), ...bad }), JSON.stringify(bad)).toBe(true);
    }
  });

  it('o formulário reflete os limites salvos', () => {
    expect(quotaFormOf({ memoryMb: 4096, cpuMillis: 2500, maxRunning: 3 })).toEqual({ memory: '4096', cpu: '2.5', disk: '', running: '3', created: '' });
  });
});
