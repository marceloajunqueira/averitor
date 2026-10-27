import { render } from 'lit';
import { beforeAll, describe, expect, it } from 'vitest';
import { setLocale } from '../src/i18n';
import { bandOf, meter } from '../src/components/meter';

beforeAll(() => setLocale('pt-BR'));

const draw = (o: Parameters<typeof meter>[0]) => {
  const el = document.createElement('div');
  render(meter(o), el);
  return el;
};

describe('meter', () => {
  it('bandOf devolve as faixas 0, 80 e 100 e ignora a ausência de limite', () => {
    expect(bandOf(79, 100)).toBe(0);
    expect(bandOf(80, 100)).toBe(80);
    expect(bandOf(100, 100)).toBe(100);
    expect(bandOf(250, 100)).toBe(100);
    expect(bandOf(5, null)).toBe(0);
    expect(bandOf(5, 0)).toBe(0);
  });

  it('com limite mostra a barra com a fração e o valor numérico', () => {
    const el = draw({ label: 'Memória', text: '512 MB / 2048 MB', fraction: 0.25, showState: true });
    const bar = el.querySelector('[role="meter"]')!;
    expect(bar.getAttribute('aria-valuenow')).toBe('25');
    expect(bar.getAttribute('aria-label')).toBe('Memória');
    expect(el.textContent).toContain('512 MB / 2048 MB');
    expect(el.querySelector('.mstate')).toBeNull();
  });

  it('a 80% e a 100% o estado vai em texto, não só em cor', () => {
    const near = draw({ label: 'Disco', text: '85 / 100', fraction: 0.85, showState: true });
    expect(near.querySelector('.mstate')!.textContent).toBe('perto do limite');
    expect(near.querySelector('.meter')!.classList.contains('near')).toBe(true);
    const over = draw({ label: 'Disco', text: '120 / 100', fraction: 1.2, showState: true });
    expect(over.querySelector('.mstate')!.textContent).toBe('acima do limite');
    expect(over.querySelector('[role="meter"]')!.getAttribute('aria-valuenow')).toBe('100');
    expect(over.querySelector('[role="meter"]')!.getAttribute('aria-valuetext')).toContain('acima do limite');
  });

  it('sem limite mostra o valor e "sem limite", sem barra', () => {
    const el = draw({ label: 'CPU', text: '1,5 CPU', showState: true });
    expect(el.querySelector('[role="meter"]')).toBeNull();
    expect(el.querySelector('.mstate')!.textContent).toBe('sem limite');
    expect(el.textContent).toContain('1,5 CPU');
  });

  it('sem showState não acrescenta texto de estado (visual antigo da operação)', () => {
    const el = draw({ label: 'Memória', text: 'x', fraction: 0.95 });
    expect(el.querySelector('.mstate')).toBeNull();
    expect(el.querySelector('[role="meter"]')).not.toBeNull();
  });
});
