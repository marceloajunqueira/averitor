import { css, html, nothing, type TemplateResult } from 'lit';
import { ifDefined } from 'lit/directives/if-defined.js';
import '@material/web/button/filled-button.js';
import '@material/web/button/outlined-button.js';
import '@material/web/button/text-button.js';
import '@material/web/checkbox/checkbox.js';
import '@material/web/dialog/dialog.js';
import '@material/web/menu/menu.js';
import '@material/web/menu/menu-item.js';
import '@material/web/progress/linear-progress.js';
import '@material/web/select/outlined-select.js';
import '@material/web/select/select-option.js';
import '@material/web/switch/switch.js';
import '@material/web/textfield/outlined-text-field.js';
import { logoStyles } from './BrandLogo';
import { icon, type IconName } from './icons';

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
    border-radius: var(--averitor-radius);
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
  .chip.warn,
  .chip.bad {
    background: var(--md-sys-color-error-container);
    color: var(--md-sys-color-on-error-container);
  }
  .chip.ok {
    background: color-mix(in srgb, #4caf50 26%, transparent);
    color: #a5e3a9;
  }
  .chip.busy {
    background: color-mix(in srgb, #ffb300 24%, transparent);
    color: #ffd98a;
  }
  .chip.idle {
    background: color-mix(in srgb, var(--md-sys-color-on-surface) 12%, transparent);
    color: var(--md-sys-color-on-surface-variant);
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
    white-space: nowrap;
  }
  .page-head {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 12px;
  }
  .page-head h1 {
    flex: 1;
    margin: 0;
  }
  .filters {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin: 0 0 14px;
  }
  .filters .count {
    margin-left: auto;
    font-size: 0.8rem;
  }
  select.filter,
  input.filter {
    height: 36px;
    padding: 0 12px;
    border: 1px solid var(--md-sys-color-outline-variant);
    border-radius: 18px;
    background: var(--md-sys-color-surface-container-high);
    color: var(--md-sys-color-on-surface);
    font: inherit;
    font-size: 0.85rem;
  }
  select.filter:focus-visible,
  input.filter:focus-visible {
    outline: 2px solid var(--md-sys-color-primary);
    outline-offset: 1px;
  }
  .ibtn {
    display: inline-grid;
    place-items: center;
    width: 32px;
    height: 32px;
    border: 0;
    border-radius: 50%;
    background: none;
    color: var(--md-sys-color-on-surface-variant);
    cursor: pointer;
  }
  .ibtn:hover:not(:disabled),
  .ibtn:focus-visible {
    background: color-mix(in srgb, var(--md-sys-color-on-surface) 10%, transparent);
    color: var(--md-sys-color-on-surface);
  }
  .ibtn:disabled {
    opacity: 0.38;
    cursor: default;
  }
  .ibtn.danger:hover:not(:disabled) {
    color: var(--md-sys-color-error);
  }
  .ibtn.cap {
    display: inline-flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 2px;
    width: auto;
    min-width: 68px;
    height: auto;
    padding: 6px 8px;
    border-radius: 12px;
    font: inherit;
    font-size: 0.72rem;
    line-height: 1.1;
  }
  @media (max-width: 599px) {
    .ibtn.cap {
      min-width: 0;
      padding: 4px 5px;
      gap: 1px;
      font-size: 0.66rem;
    }
    .ibtn.cap svg {
      width: 16px;
      height: 16px;
    }
  }
  .ibtn.primary {
    width: 40px;
    height: 40px;
    background: var(--md-sys-color-primary);
    color: var(--md-sys-color-on-primary);
  }
  .ibtn.primary:hover:not(:disabled),
  .ibtn.primary:focus-visible {
    background: color-mix(in srgb, var(--md-sys-color-primary) 88%, white);
    color: var(--md-sys-color-on-primary);
  }
  md-linear-progress {
    width: 100%;
  }
  fieldset.agent {
    display: grid;
    gap: 12px;
    margin: 0;
    padding: 12px 16px 16px;
    border: 1px solid var(--md-sys-color-outline-variant);
    border-radius: 12px;
  }
  fieldset.agent legend {
    padding: 0 8px;
    font-weight: 500;
  }
  .stats {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(215px, 1fr));
    gap: 10px;
    margin-bottom: 20px;
  }
  .stat {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 12px 14px;
    border-radius: 16px;
    background: var(--md-sys-color-surface-container-high);
  }
  .stat .ico {
    display: grid;
    place-items: center;
    flex: none;
    width: 40px;
    height: 40px;
    border-radius: 12px;
    background: var(--md-sys-color-primary-container);
    color: var(--md-sys-color-on-primary-container);
  }
  .stat .label {
    font-size: 0.75rem;
    color: var(--md-sys-color-on-surface-variant);
  }
  .stat .value {
    font-size: 1.6rem;
    font-weight: 500;
    line-height: 1.1;
  }
  .stat .sub {
    font-size: 0.72rem;
    color: var(--md-sys-color-on-surface-variant);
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
  .pick {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 8px;
    max-height: 168px;
    overflow-y: auto;
  }
  .pick button {
    font: inherit;
    font-size: 0.85rem;
    padding: 4px 14px;
    border-radius: 999px;
    border: 1px solid var(--md-sys-color-outline-variant);
    background: transparent;
    color: var(--md-sys-color-on-surface-variant);
    cursor: pointer;
  }
  .pick button:hover {
    background: color-mix(in srgb, var(--md-sys-color-on-surface) 8%, transparent);
  }
  .pick button[aria-pressed='true'] {
    background: var(--md-sys-color-secondary-container);
    color: var(--md-sys-color-on-secondary-container);
    border-color: transparent;
  }
  .pick button:focus-visible {
    outline: 2px solid var(--md-sys-color-primary);
    outline-offset: 2px;
  }
  .pick button:disabled {
    opacity: 0.5;
    cursor: default;
  }
  md-outlined-text-field,
  md-outlined-select {
    width: 100%;
  }
`;

/** Abas (WAI-ARIA tablist) das páginas com seções separadas: Integrações e Configurações. */
export const tabStyles = css`
  .tabs {
    display: flex;
    gap: 8px;
    margin-bottom: 16px;
    overflow-x: auto;
    border-bottom: 1px solid var(--md-sys-color-outline-variant);
  }
  .tabs button {
    padding: 14px 20px;
    border: 0;
    border-bottom: 3px solid transparent;
    background: none;
    color: var(--md-sys-color-on-surface-variant);
    font: inherit;
    white-space: nowrap;
    cursor: pointer;
  }
  .tabs button:hover {
    background: color-mix(in srgb, var(--md-sys-color-on-surface) 8%, transparent);
  }
  .tabs button[aria-selected='true'] {
    border-bottom-color: var(--md-sys-color-primary);
    color: var(--md-sys-color-primary);
    font-weight: 500;
  }
`;

/** Tabela compacta dentro de um `.wrap` (usada na auditoria, nas pessoas, nas áreas e nas chaves de IA). */
export const tableStyles = css`
  .wrap {
    overflow-x: auto;
    border-radius: 12px;
    background: var(--md-sys-color-surface-container-high);
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.85rem;
  }
  th,
  td {
    padding: 6px 12px;
    text-align: left;
    vertical-align: middle;
    border-bottom: 1px solid var(--md-sys-color-outline-variant);
  }
  tbody tr:last-child td {
    border-bottom: 0;
  }
  tbody tr:hover {
    background: color-mix(in srgb, var(--md-sys-color-on-surface) 5%, transparent);
  }
  th {
    background: var(--md-sys-color-surface-container-highest);
    font-weight: 500;
    white-space: nowrap;
  }
  td.actions,
  th.actions {
    width: 1%;
    white-space: nowrap;
    text-align: right;
  }
  td .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  input.filter.search {
    min-width: 220px;
  }
  md-dialog {
    min-width: min(480px, 92vw);
  }
  .dialog-body {
    display: grid;
    gap: 16px;
    padding-top: 4px;
  }
`;

/** Janela modal; `onClose` roda ao fechar por Esc ou clicando fora (e o chamador a remove do template). */
export function dialog(
  title: string,
  body: TemplateResult,
  actions: TemplateResult,
  onClose: () => void,
): TemplateResult {
  return html`<md-dialog
    open
    @closed=${(e: Event) => {
      if (e.target === e.currentTarget) onClose();
    }}
  >
    <div slot="headline">${title}</div>
    <div slot="content" class="dialog-body">${body}</div>
    <div slot="actions">${actions}</div>
  </md-dialog>`;
}

/** Botão com ícone; o rótulo vira dica e nome acessível e, com caption, uma legenda pequena sob o ícone. */
export function iconButton(
  name: IconName,
  label: string,
  onClick: () => void,
  opts: { cls?: string; disabled?: boolean; caption?: string } = {},
): TemplateResult {
  return html`<button
    class="ibtn ${opts.caption ? 'cap' : ''} ${opts.cls ?? ''}"
    aria-label=${label}
    title=${label}
    ?disabled=${opts.disabled ?? false}
    @click=${onClick}
  >
    ${icon(name, 18)}${opts.caption ? html`<span>${opts.caption}</span>` : nothing}
  </button>`;
}

/** Cartão de resumo (ícone, rótulo, valor grande e detalhe opcional), usado dentro de um bloco `.stats`. */
export function statCard(ico: IconName, label: string, value: string, sub = ''): TemplateResult {
  return html`<div class="stat">
    <span class="ico">${icon(ico, 22)}</span>
    <div>
      <div class="label">${label}</div>
      <div class="value">${value}</div>
      ${sub ? html`<div class="sub">${sub}</div>` : nothing}
    </div>
  </div>`;
}

/** Barra de progresso fina; sem value fica indeterminada (value de 0 a 1). */
export function activityBar(label: string, value?: number): TemplateResult {
  return html`<md-linear-progress
    aria-label=${label}
    ?indeterminate=${value === undefined}
    .value=${value ?? 0}
  ></md-linear-progress>`;
}

/** Lista de seleção compacta para filtros; options são [valor, rótulo]. */
export function filterSelect(
  label: string,
  value: string,
  options: [string, string][],
  onChange: (v: string) => void,
): TemplateResult {
  return html`<select
    class="filter"
    aria-label=${label}
    .value=${value}
    @change=${(e: Event) => onChange((e.target as HTMLSelectElement).value)}
  >
    ${options.map(([v, l]) => html`<option value=${v} ?selected=${v === value}>${l}</option>`)}
  </select>`;
}

/** Campo de texto Material ligado a um callback. */
export function textField(
  label: string,
  value: string | number,
  onInput: (v: string) => void,
  opts: {
    type?: string;
    rows?: number;
    supporting?: string;
    placeholder?: string;
    step?: string;
    required?: boolean;
  } = {},
): TemplateResult {
  return html`<md-outlined-text-field
    label=${label}
    type=${opts.type ?? 'text'}
    rows=${opts.rows ?? 1}
    step=${ifDefined(opts.step)}
    ?required=${opts.required ?? false}
    supporting-text=${opts.supporting ?? ''}
    placeholder=${opts.placeholder ?? ''}
    .value=${String(value)}
    @input=${(e: Event) => onInput((e.target as HTMLInputElement).value)}
  ></md-outlined-text-field>`;
}

/**
 * Escolha de vários itens em botões-etiqueta que quebram de linha (cabem muitos em pouco espaço), com "Todas" na frente:
 * ele marca todos e, com todos marcados, desmarca todos.
 */
export function chipPicker(
  items: { id: string; name: string; locked?: boolean }[],
  selected: string[],
  allLabel: string,
  onChange: (ids: string[]) => void,
  opts: { disabled?: boolean; lockedHint?: string } = {},
): TemplateResult {
  // itens travados não mudam nem com "Todas"
  const free = items.filter((i) => !i.locked).map((i) => i.id);
  const all = free.length > 0 && free.every((id) => selected.includes(id));
  const toggle = (id: string) =>
    onChange(selected.includes(id) ? selected.filter((x) => x !== id) : [...selected, id]);
  const toggleAll = () =>
    onChange(all ? selected.filter((id) => !free.includes(id)) : [...new Set([...selected, ...free])]);
  return html`<div class="pick" role="group">
    <button type="button" aria-pressed=${all ? 'true' : 'false'} ?disabled=${opts.disabled || free.length === 0} @click=${toggleAll}>
      ${allLabel}
    </button>
    ${items.map(
      (i) =>
        html`<button
          type="button"
          aria-pressed=${selected.includes(i.id) ? 'true' : 'false'}
          ?disabled=${opts.disabled || i.locked}
          title=${ifDefined(i.locked ? opts.lockedHint : undefined)}
          @click=${() => toggle(i.id)}
        >
          ${i.name}
        </button>`,
    )}
  </div>`;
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
