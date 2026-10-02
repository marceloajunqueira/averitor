/** Cores da marca sobre o tema escuro Material, sempre com contraste AA (4,5:1) entre texto e fundo. */

const SURFACE = '#0e1513'; // --md-sys-color-surface do tema escuro

type RGB = [number, number, number];

export function hexToRgb(hex: string): RGB {
  const h = hex.replace('#', '');
  return [parseInt(h.slice(0, 2), 16), parseInt(h.slice(2, 4), 16), parseInt(h.slice(4, 6), 16)];
}

function toHex([r, g, b]: RGB): string {
  return (
    '#' +
    [r, g, b]
      .map((v) =>
        Math.max(0, Math.min(255, Math.round(v)))
          .toString(16)
          .padStart(2, '0'),
      )
      .join('')
  );
}

/** Luminância relativa (WCAG 2.1). */
export function luminance(rgb: RGB): number {
  const [r, g, b] = rgb.map((v) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
  }) as RGB;
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

/** Razão de contraste (WCAG 2.1) entre duas cores #RRGGBB. */
export function contrast(a: string, b: string): number {
  const la = luminance(hexToRgb(a));
  const lb = luminance(hexToRgb(b));
  const [hi, lo] = la > lb ? [la, lb] : [lb, la];
  return (hi + 0.05) / (lo + 0.05);
}

function mix(a: string, b: string, t: number): string {
  const [ar, ag, ab] = hexToRgb(a);
  const [br, bg, bb] = hexToRgb(b);
  return toHex([ar + (br - ar) * t, ag + (bg - ag) * t, ab + (bb - ab) * t]);
}

/** Clareia `fg` em direção ao branco até atingir o contraste mínimo contra `bg`. */
export function ensureContrast(fg: string, bg: string, min = 4.5): string {
  let out = fg;
  for (let t = 0; contrast(out, bg) < min && t <= 1; t += 0.05) out = mix(fg, '#ffffff', t);
  return contrast(out, bg) >= min ? out : '#ffffff';
}

/** Preto ou branco, o que tiver mais contraste sobre `bg` (texto sobre botões e chips). */
export function onColor(bg: string): string {
  return contrast('#000000', bg) >= contrast('#ffffff', bg) ? '#000000' : '#ffffff';
}

export interface BrandTokens {
  primary: string;
  onPrimary: string;
  primaryContainer: string;
  onPrimaryContainer: string;
}

/** Deriva os tokens da cor da empresa, garantindo o contraste AA. */
export function deriveTokens(primaryHex: string): BrandTokens {
  const primary = ensureContrast(primaryHex.toLowerCase(), SURFACE); // cor usada como texto/borda sobre o fundo escuro
  const container = mix(primary, SURFACE, 0.65);
  return {
    primary,
    onPrimary: onColor(primary),
    primaryContainer: container,
    onPrimaryContainer: ensureContrast(mix(primary, '#ffffff', 0.5), container),
  };
}

const VARS: Record<keyof BrandTokens, string> = {
  primary: '--md-sys-color-primary',
  onPrimary: '--md-sys-color-on-primary',
  primaryContainer: '--md-sys-color-primary-container',
  onPrimaryContainer: '--md-sys-color-on-primary-container',
};

/** Aplica a cor da marca; vazio volta ao tema padrão. */
export function applyBrand(
  primaryHex: string | undefined,
  root: HTMLElement = document.documentElement,
): void {
  if (!primaryHex || !/^#[0-9a-f]{6}$/i.test(primaryHex)) {
    Object.values(VARS).forEach((v) => root.style.removeProperty(v));
    return;
  }
  const tokens = deriveTokens(primaryHex);
  (Object.keys(VARS) as (keyof BrandTokens)[]).forEach((k) =>
    root.style.setProperty(VARS[k], tokens[k]),
  );
}
