import { css, html, type TemplateResult } from 'lit';
import '@material/web/button/filled-button.js';
import '@material/web/button/outlined-button.js';
import '@material/web/button/text-button.js';
import '@material/web/checkbox/checkbox.js';
import '@material/web/select/outlined-select.js';
import '@material/web/select/select-option.js';
import '@material/web/switch/switch.js';
import '@material/web/textfield/outlined-text-field.js';
import { logoStyles } from './BrandLogo';

/** Estilos comuns das páginas do admin. */
export const pageStyles = css`
  ${logoStyles}
  :host {
    display: block;
  }
  h1 {
    margin: 0 0 8px;
    font-weight: 400;
    font-size: 1.75rem;
  }
  h2 {
    margin: 0;
    font-weight: 500;
    font-size: 1.25rem;
  }
  p.hint {
    margin: 0 0 16px;
    color: var(--md-sys-color-on-surface-variant);
  }
  .toolbar {
    display: flex;
    gap: 12px;
    align-items: center;
    margin: 16px 0;
    flex-wrap: wrap;
  }
  .grow {
    flex: 1;
  }
  .card {
    background: var(--md-sys-color-surface-container-high);
    border-radius: var(--craftero-radius);
    padding: 20px;
    margin-bottom: 16px;
    display: grid;
    gap: 12px;
  }
  .card header {
    display: flex;
    gap: 12px;
    align-items: center;
    flex-wrap: wrap;
  }
  .form {
    display: grid;
    gap: 16px;
    max-width: 720px;
  }
  .row {
    display: flex;
    gap: 16px;
    flex-wrap: wrap;
  }
  .row > * {
    flex: 1;
    min-width: 200px;
  }
  .chip {
    display: inline-block;
    padding: 2px 10px;
    border-radius: 8px;
    background: var(--md-sys-color-secondary-container);
    color: var(--md-sys-color-on-secondary-container);
    font-size: 0.8rem;
  }
  .chip.warn {
    background: var(--md-sys-color-error-container);
    color: var(--md-sys-color-on-error-container);
  }
  .muted {
    color: var(--md-sys-color-on-surface-variant);
  }
  .error {
    color: var(--md-sys-color-error);
  }
  .ok {
    color: var(--md-sys-color-primary);
  }
  .warning {
    background: var(--md-sys-color-error-container);
    color: var(--md-sys-color-on-error-container);
    padding: 12px 16px;
    border-radius: 12px;
  }
  label.check {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  md-outlined-text-field,
  md-outlined-select {
    width: 100%;
  }
`;

/** Campo de texto Material ligado a um callback. */
export function textField(
  label: string,
  value: string | number,
  onInput: (v: string) => void,
  opts: { type?: string; rows?: number; supporting?: string; placeholder?: string } = {},
): TemplateResult {
  return html`<md-outlined-text-field
    label=${label}
    type=${opts.type ?? 'text'}
    rows=${opts.rows ?? 1}
    supporting-text=${opts.supporting ?? ''}
    placeholder=${opts.placeholder ?? ''}
    .value=${String(value)}
    @input=${(e: Event) => onInput((e.target as HTMLInputElement).value)}
  ></md-outlined-text-field>`;
}

/** Lista de seleção Material; options são [valor, rótulo]. */
export function selectField(
  label: string,
  value: string,
  options: [string, string][],
  onChange: (v: string) => void,
): TemplateResult {
  return html`<md-outlined-select
    label=${label}
    .value=${value}
    @change=${(e: Event) => onChange((e.target as HTMLSelectElement).value)}
  >
    ${options.map(([v, l]) => html`<md-select-option value=${v} ?selected=${v === value}><div slot="headline">${l}</div></md-select-option>`)}
  </md-outlined-select>`;
}
