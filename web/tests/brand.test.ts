import { describe, expect, it } from 'vitest';
import { applyBrand, contrast, deriveTokens, ensureContrast, onColor } from '../src/theme/brand';

describe('brand', () => {
  it('calcula o contraste como a WCAG', () => {
    expect(contrast('#000000', '#ffffff')).toBeCloseTo(21, 0);
    expect(contrast('#777777', '#777777')).toBeCloseTo(1, 5);
  });

  it('garante contraste AA em qualquer cor escolhida pelo admin', () => {
    for (const color of [
      '#000000',
      '#111111',
      '#1a237e',
      '#7fd6c9',
      '#ff0000',
      '#00ff00',
      '#0000ff',
      '#ffffff',
      '#336699',
    ]) {
      const t = deriveTokens(color);
      expect(contrast(t.primary, '#0e1513'), `primária de ${color}`).toBeGreaterThanOrEqual(4.5);
      expect(
        contrast(t.onPrimary, t.primary),
        `texto sobre botão de ${color}`,
      ).toBeGreaterThanOrEqual(4.5);
      expect(
        contrast(t.onPrimaryContainer, t.primaryContainer),
        `texto no contêiner de ${color}`,
      ).toBeGreaterThanOrEqual(4.5);
    }
  });

  it('não mexe em cor que já passa', () => {
    expect(ensureContrast('#7fd6c9', '#0e1513')).toBe('#7fd6c9');
  });

  it('escolhe preto ou branco conforme o fundo', () => {
    expect(onColor('#ffffff')).toBe('#000000');
    expect(onColor('#101010')).toBe('#ffffff');
  });

  it('aplica e remove as variáveis do tema', () => {
    const root = document.createElement('div');
    applyBrand('#ff8800', root);
    expect(root.style.getPropertyValue('--md-sys-color-primary')).toMatch(/^#[0-9a-f]{6}$/);
    applyBrand('', root);
    expect(root.style.getPropertyValue('--md-sys-color-primary')).toBe('');
    applyBrand('não é cor', root);
    expect(root.style.getPropertyValue('--md-sys-color-primary')).toBe('');
  });
});
