import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { api, del, errorMessage, get, post } from '../api/client';
import type { AIKey } from '../api/types';
import { icon } from '../components/icons';
import { pageStyles, textField } from '../components/ui';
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
});

/** Cadastro de chaves de IA: cada app escolhe uma; alterar o cadastro vale para todos os apps que a usam. */
@customElement('ai-keys-page')
export class AIKeysPage extends LitElement {
  static override styles = pageStyles;

  @state() private list: AIKey[] = [];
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
      this.list = await get<AIKey[]>('/api/v1/ai-keys');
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
    this.form = { ...k, apiKey: '' };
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
      cacheReadsPrice: f.supportsPromptCache ? Number(f.cacheReadsPrice) || 0 : 0,
      cacheWritesPrice: f.supportsPromptCache ? Number(f.cacheWritesPrice) || 0 : 0,
      supportsPromptCache: f.supportsPromptCache,
      apiKey: f.apiKey,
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
          <div class="card">
            <header>
              <span aria-hidden="true">${icon('key')}</span>
              <h2 class="grow">${k.name}</h2>
              <span class="chip">${t('ai_keys.apps_using', { n: k.apps })}</span>
            </header>
            <span class="muted">${k.model || t('ai_keys.default_model')} · ${k.baseUrl}</span>
            ${
              k.inputPrice > 0 || k.outputPrice > 0
                ? html`<span class="muted"
                    >${t('ai_keys.cost_line', { input: k.inputPrice, output: k.outputPrice })}</span
                  >`
                : nothing
            }
            <div class="toolbar">
              <md-outlined-button @click=${() => this.edit(k)}
                >${t('common.edit')}</md-outlined-button
              >
              <md-text-button @click=${() => void this.destroy(k)}
                >${t('common.delete')}</md-text-button
              >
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
          <legend>${t('ai_keys.cost')}</legend>
          <p class="hint">${t('ai_keys.cost_hint')}</p>
          <div class="row">
            ${textField(t('ai_keys.input_price'), f.inputPrice, (v) => this.set({ inputPrice: Number(v) }), { type: 'number', step: '0.01' })}
            ${textField(t('ai_keys.output_price'), f.outputPrice, (v) => this.set({ outputPrice: Number(v) }), { type: 'number', step: '0.01' })}
          </div>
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
                  ${textField(t('ai_keys.cache_reads_price'), f.cacheReadsPrice, (v) => this.set({ cacheReadsPrice: Number(v) }), { type: 'number', step: '0.01' })}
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
