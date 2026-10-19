import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { api, errorMessage, get } from '../api/client';
import type { LocalEnv } from '../api/types';
import { t } from '../i18n';
import { icon } from './icons';
import { textField } from './ui';

/** Linha da lista: uma variável do .env ou uma que o compose.yaml usa (compose), que só vai para o .env se tiver valor. */
interface Row {
  name: string;
  value: string;
  compose: boolean;
  required: boolean;
}

/** As do compose primeiro, com o valor do .env quando houver; depois as demais do .env. */
function buildRows(env: LocalEnv): Row[] {
  const values = new Map(env.vars.map((v) => [v.name, v.value]));
  const declared = (env.declared ?? []).map((d) => ({
    name: d.name,
    value: values.get(d.name) ?? '',
    compose: true,
    required: d.required,
  }));
  const names = new Set(declared.map((d) => d.name));
  const others = env.vars
    .filter((v) => !names.has(v.name))
    .map((v) => ({ name: v.name, value: v.value, compose: false, required: false }));
  return [...declared, ...others];
}

/** Variáveis do ambiente local: ficam em texto claro, segredos inclusive, no .env da pasta do app. */
@customElement('local-env-panel')
export class LocalEnvPanel extends LitElement {
  static override styles = css`
    :host {
      display: contents;
    }
    .panel {
      position: fixed;
      top: calc(var(--shell-top, 64px) + 40px);
      right: 12px;
      z-index: 5;
      width: min(560px, 92vw);
      max-height: 70vh;
      overflow: auto;
      box-sizing: border-box;
      padding: 16px;
      display: grid;
      gap: 12px;
      border-radius: 12px;
      border: 1px solid var(--md-sys-color-outline-variant);
      background: var(--md-sys-color-surface-container-high);
      color: var(--md-sys-color-on-surface);
    }
    h2 {
      margin: 0;
      font-size: 1rem;
      font-weight: 500;
    }
    p {
      margin: 0;
      font-size: 0.85rem;
      color: var(--md-sys-color-on-surface-variant);
    }
    .vars {
      display: grid;
      gap: 8px;
    }
    .var {
      display: grid;
      grid-template-columns: 1fr 1.4fr auto;
      gap: 8px;
      align-items: center;
    }
    .row {
      display: flex;
      flex-wrap: wrap;
      justify-content: flex-end;
      gap: 8px;
    }
    .declared {
      display: grid;
      gap: 4px;
      min-width: 0;
    }
    .mono {
      font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      overflow-wrap: anywhere;
    }
    .tags {
      display: flex;
      flex-wrap: wrap;
      gap: 4px;
    }
    .tag {
      padding: 0 8px;
      border-radius: 999px;
      border: 1px solid var(--md-sys-color-outline-variant);
      font-size: 0.7rem;
      line-height: 18px;
      color: var(--md-sys-color-on-surface-variant);
    }
    .tag.warn {
      color: var(--md-sys-color-error);
      border-color: var(--md-sys-color-error);
    }
    .ibtn {
      display: inline-grid;
      place-items: center;
      width: 36px;
      height: 36px;
      border: 0;
      border-radius: 50%;
      background: none;
      color: var(--md-sys-color-on-surface-variant);
      cursor: pointer;
    }
    .ibtn:hover,
    .ibtn:focus-visible {
      background: var(--md-sys-color-surface-container-highest);
      color: var(--md-sys-color-error);
    }
    .error {
      color: var(--md-sys-color-error);
    }
    .ok {
      color: var(--md-sys-color-primary);
    }
  `;

  @property({ attribute: false }) appId = '';

  @state() private rows: Row[] = [];
  @state() private loaded = false;
  @state() private busy = false;
  @state() private error = '';
  @state() private notice = '';

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private get url(): string {
    return `/api/v1/my/apps/${this.appId}/local-env`;
  }

  private async load(): Promise<void> {
    try {
      this.rows = buildRows(await get<LocalEnv>(this.url));
      this.loaded = true;
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async save(): Promise<void> {
    this.busy = true;
    this.error = '';
    this.notice = '';
    const vars = this.rows
      .filter((r) => (r.compose ? r.value !== '' : r.name.trim() !== '' || r.value !== ''))
      .map((r) => ({ name: r.name.trim(), value: r.value }));
    try {
      const saved = await api<LocalEnv>('PUT', this.url, { vars });
      const restarted = saved.restarted === true;
      this.rows = buildRows(saved);
      this.notice = t(restarted ? 'chat.env.saved_restarted' : 'chat.env.saved');
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private edit(i: number, patch: Partial<Row>): void {
    this.rows = this.rows.map((r, j) => (j === i ? { ...r, ...patch } : r));
    this.notice = '';
  }

  private close(): void {
    this.dispatchEvent(new CustomEvent('close', { bubbles: true, composed: true }));
  }

  private renderRow(r: Row, i: number) {
    return html`<div class="var">
      ${
        r.compose
          ? html`<div class="declared">
              <span class="mono">${r.name}</span>
              <span class="tags"
                ><span class="tag">${t('chat.env.from_compose')}</span>${r.required
                  ? html`<span class="tag warn">${t('chat.env.required')}</span>`
                  : nothing}</span
              >
            </div>`
          : textField(t('env.name'), r.name, (v) => this.edit(i, { name: v.toUpperCase() }))
      }
      ${textField(t('env.value'), r.value, (v) => this.edit(i, { value: v }))}
      ${
        r.compose
          ? html`<button
              class="ibtn"
              aria-label=${t('chat.env.clear')}
              title=${t('chat.env.clear')}
              ?disabled=${r.value === ''}
              @click=${() => this.edit(i, { value: '' })}
            >
              ${icon('close', 18)}
            </button>`
          : html`<button
              class="ibtn"
              aria-label=${t('env.delete')}
              title=${t('env.delete')}
              @click=${() => (this.rows = this.rows.filter((_, j) => j !== i))}
            >
              ${icon('trash', 18)}
            </button>`
      }
    </div>`;
  }

  override render() {
    return html`<div
      class="panel"
      role="dialog"
      aria-label=${t('chat.env.title')}
      @keydown=${(e: KeyboardEvent) => e.key === 'Escape' && this.close()}
    >
      <h2>${t('chat.env.title')}</h2>
      <p>${t('chat.env.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.notice ? html`<p class="ok" role="status">${this.notice}</p>` : nothing}
      ${
        this.loaded
          ? html`<div class="vars">
              ${this.rows.map((r, i) => this.renderRow(r, i))}
              ${this.rows.length === 0 ? html`<p>${t('chat.env.empty')}</p>` : nothing}
            </div>`
          : nothing
      }
      <div class="row">
        <md-text-button
          ?disabled=${!this.loaded}
          @click=${() => (this.rows = [...this.rows, { name: '', value: '', compose: false, required: false }])}
          ><span slot="icon">${icon('add', 18)}</span>${t('chat.env.add')}</md-text-button
        >
        <md-text-button @click=${() => this.close()}>${t('chat.close')}</md-text-button>
        <md-filled-button ?disabled=${this.busy || !this.loaded} @click=${() => void this.save()}
          >${t('common.save')}</md-filled-button
        >
      </div>
    </div>`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'local-env-panel': LocalEnvPanel;
  }
}
