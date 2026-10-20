import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { api, del, errorMessage, get, post } from '../api/client';
import type { AIKey, Area } from '../api/types';
import { icon } from '../components/icons';
import { chipPicker, iconButton, pageStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

interface Form {
  id: string;
  name: string;
  baseUrl: string;
  model: string;
  contextWindow: number;
  supportsImages: boolean;
  inputPrice: number;
  outputPrice: number;
  cacheReadsPrice: number;
  cacheWritesPrice: number;
  supportsPromptCache: boolean;
  apiKey: string;
  areaIds: string[];
}

const blank = (): Form => ({
  id: '',
  name: '',
  baseUrl: '',
  model: '',
  contextWindow: 128000,
  supportsImages: false,
  inputPrice: 0,
  outputPrice: 0,
  cacheReadsPrice: 0,
  cacheWritesPrice: 0,
  supportsPromptCache: false,
  apiKey: '',
  areaIds: [],
});

/** Cadastro de chaves de IA: cada app escolhe uma; alterar o cadastro vale para todos os apps que a usam. */
@customElement('ai-keys-page')
export class AIKeysPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
      .key {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 6px 10px;
        min-height: 40px;
        margin-bottom: 6px;
        padding: 6px 10px;
        border-radius: 12px;
        background: var(--md-sys-color-surface-container-high);
      }
      .keyico {
        display: grid;
        place-items: center;
        flex: none;
        width: 32px;
        height: 32px;
        border-radius: 10px;
        background: var(--md-sys-color-secondary-container);
        color: var(--md-sys-color-on-secondary-container);
      }
      .main {
        flex: 1;
        min-width: 180px;
      }
      .title {
        display: flex;
        align-items: center;
        flex-wrap: wrap;
        gap: 4px 8px;
      }
      .title strong {
        font-weight: 500;
      }
      .sub {
        display: flex;
        flex-wrap: wrap;
        gap: 2px 12px;
        font-size: 0.78rem;
        color: var(--md-sys-color-on-surface-variant);
        overflow-wrap: anywhere;
      }
      .actions {
        display: flex;
        align-items: center;
        gap: 2px;
        flex: none;
      }
    `,
  ];

  @state() private list: AIKey[] = [];
  @state() private areas: Area[] = [];
  @state() private form: Form | null = null;
  @state() private error = '';
  @state() private busy = false;
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      [this.list, this.areas] = await Promise.all([
        get<AIKey[]>('/api/v1/ai-keys'),
        get<Area[]>('/api/v1/areas'),
      ]);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private set(patch: Partial<Form>): void {
    if (this.form) this.form = { ...this.form, ...patch };
  }

  private edit(k: AIKey): void {
    this.form = { ...k, apiKey: '', areaIds: k.areaIds ?? [] };
    this.error = '';
  }

  private async save(): Promise<void> {
    const f = this.form;
    if (!f) return;
    const body = {
      name: f.name.trim(),
      baseUrl: f.baseUrl.trim(),
      model: f.model.trim(),
      contextWindow: Number(f.contextWindow) || 0,
      supportsImages: f.supportsImages,
      inputPrice: Number(f.inputPrice) || 0,
      outputPrice: Number(f.outputPrice) || 0,
      cacheReadsPrice: Number(f.cacheReadsPrice) || 0,
      cacheWritesPrice: f.supportsPromptCache ? Number(f.cacheWritesPrice) || 0 : 0,
      supportsPromptCache: f.supportsPromptCache,
      apiKey: f.apiKey,
      areaIds: f.areaIds,
    };
    this.busy = true;
    try {
      if (f.id) await api('PATCH', `/api/v1/ai-keys/${f.id}`, body);
      else await post('/api/v1/ai-keys', body);
      this.form = null;
      this.error = '';
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private async destroy(k: AIKey): Promise<void> {
    if (!confirm(t('ai_keys.delete_confirm', { name: k.name }))) return;
    try {
      await del(`/api/v1/ai-keys/${k.id}`);
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    return html`
      <h1>${t('ai_keys.title')}</h1>
      <p class="hint">${t('ai_keys.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.form ? this.renderForm(this.form) : this.renderList()}
    `;
  }

  private renderList() {
    return html`
      <div class="toolbar">
        <md-filled-button @click=${() => (this.form = blank())}
          >${t('ai_keys.new')}</md-filled-button
        >
      </div>
      ${this.list.length === 0 ? html`<p class="muted">${t('ai_keys.empty')}</p>` : nothing}
      ${this.list.map(
        (k) => html`
          <div class="key">
            <span class="keyico">${icon('key', 18)}</span>
            <div class="main">
              <div class="title">
                <strong>${k.name}</strong>
                <span class="chip">${t('ai_keys.apps_using', { n: k.apps })}</span>
                ${
                  (k.areaIds ?? []).length === 0
                    ? html`<span class="chip warn">${t('ai_keys.admin_only')}</span>`
                    : (k.areaIds ?? []).map(
                        (id) => html`<span class="chip">${this.areas.find((a) => a.id === id)?.name ?? id}</span>`,
                      )
                }
              </div>
              <div class="sub">
                <span>${k.model || t('ai_keys.default_model')} · ${k.baseUrl}</span>
                ${
                  k.inputPrice > 0 || k.outputPrice > 0
                    ? html`<span>${t('ai_keys.cost_line', { input: k.inputPrice, output: k.outputPrice })}</span>`
                    : nothing
                }
              </div>
            </div>
            <div class="actions">
              ${iconButton('edit', t('common.edit'), () => this.edit(k))}
              ${iconButton('trash', t('common.delete'), () => void this.destroy(k), { cls: 'danger' })}
            </div>
          </div>
        `,
      )}
    `;
  }

  private renderForm(f: Form) {
    const ready =
      f.name.trim() !== '' && f.baseUrl.trim() !== '' && (f.id !== '' || f.apiKey !== '');
    return html`
      <div class="form">
        <h2>${f.id ? t('common.edit') : t('ai_keys.new')}</h2>
        ${f.id ? html`<p class="hint">${t('ai_keys.edit_note')}</p>` : nothing}
        ${textField(t('ai_keys.name'), f.name, (v) => this.set({ name: v }), { supporting: t('ai_keys.name_hint') })}
        ${textField(t('ai_keys.url'), f.baseUrl, (v) => this.set({ baseUrl: v }), { placeholder: 'https://', supporting: t('ai_keys.url_hint') })}
        ${textField(t('ai_keys.model'), f.model, (v) => this.set({ model: v }))}
        ${textField(t('ai_keys.secret'), f.apiKey, (v) => this.set({ apiKey: v }), {
          type: 'password',
          supporting: f.id ? t('ai_keys.secret_keep') : t('ai_keys.secret_hint'),
        })}
        ${textField(t('ai_keys.context'), f.contextWindow, (v) => this.set({ contextWindow: Number(v) }), { type: 'number' })}
        <label class="check"
          ><md-switch
            ?selected=${f.supportsImages}
            @change=${(e: Event) => this.set({ supportsImages: (e.target as HTMLInputElement & { selected: boolean }).selected })}
          ></md-switch
          >${t('ai_keys.images')}</label
        >
        <fieldset class="agent">
          <legend>${t('ai_keys.areas')}</legend>
          <p class="hint">${t('ai_keys.areas_hint')}</p>
          ${
            this.areas.length === 0
              ? html`<p class="muted">${t('recipes.no_areas_yet')}</p>`
              : chipPicker(this.areas, f.areaIds, t('recipes.all_areas'), (ids) => this.set({ areaIds: ids }))
          }
        </fieldset>
        <fieldset class="agent">
          <legend>${t('ai_keys.cost')}</legend>
          <p class="hint">${t('ai_keys.cost_hint')}</p>
          <div class="row">
            ${textField(t('ai_keys.input_price'), f.inputPrice, (v) => this.set({ inputPrice: Number(v) }), { type: 'number', step: '0.01' })}
            ${textField(t('ai_keys.output_price'), f.outputPrice, (v) => this.set({ outputPrice: Number(v) }), { type: 'number', step: '0.01' })}
          </div>
          <div class="row">
            ${textField(t('ai_keys.cache_reads_price'), f.cacheReadsPrice, (v) => this.set({ cacheReadsPrice: Number(v) }), { type: 'number', step: '0.01' })}
          </div>
          <p class="hint">${t('ai_keys.cache_reads_hint')}</p>
          <label class="check"
            ><md-switch
              ?selected=${f.supportsPromptCache}
              @change=${(e: Event) => this.set({ supportsPromptCache: (e.target as HTMLInputElement & { selected: boolean }).selected })}
            ></md-switch
            >${t('ai_keys.prompt_cache')}</label
          >
          ${
            f.supportsPromptCache
              ? html`<div class="row">
                  ${textField(t('ai_keys.cache_writes_price'), f.cacheWritesPrice, (v) => this.set({ cacheWritesPrice: Number(v) }), { type: 'number', step: '0.01' })}
                </div>`
              : nothing
          }
        </fieldset>
        <div class="toolbar">
          <md-filled-button ?disabled=${!ready || this.busy} @click=${() => void this.save()}
            >${t('common.save')}</md-filled-button
          >
          <md-text-button @click=${() => (this.form = null)}>${t('common.cancel')}</md-text-button>
        </div>
      </div>
    `;
  }
}

registerRoute({ pattern: '/admin/ai-keys', tag: 'ai-keys-page', adminOnly: true });
