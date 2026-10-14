import { LitElement, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post, type Me } from '../api/client';
import type { AIKey, Area, Folder, Recipe } from '../api/types';
import { pageStyles, selectField, textField } from '../components/ui';
import { t } from '../i18n';
import { withBase } from '../base';
import { navigate, registerRoute } from '../router';

@customElement('create-app-page')
export class CreateAppPage extends LitElement {
  static override styles = pageStyles;

  @property({ attribute: false }) me?: Me;
  @state() private areas: Area[] = [];
  @state() private recipes: Recipe[] = [];
  @state() private folders: Folder[] = [];
  @state() private aiKeys: AIKey[] = [];
  @state() private aiKeyId = '';
  @state() private folderId = '';
  @state() private name = '';
  @state() private areaId = '';
  @state() private recipeId = '';
  @state() private error = '';
  @state() private suggestion = '';
  @state() private busy = false;
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      [this.areas, this.recipes, this.aiKeys] = await Promise.all([
        get<Area[]>('/api/v1/areas'),
        get<Recipe[]>('/api/v1/recipes'),
        get<AIKey[]>('/api/v1/ai-keys'),
      ]);
      this.areaId = this.areas[0]?.id ?? '';
      this.syncKey();
      this.syncRecipe();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private get orgAdmin(): boolean {
    return !this.me || this.me.user.role === 'admin';
  }

  /** O admin usa qualquer chave; o admin de área, só as ligadas à área escolhida. */
  private keys(): AIKey[] {
    return this.orgAdmin ? this.aiKeys : this.aiKeys.filter((k) => k.areaIds?.includes(this.areaId));
  }

  private syncKey(): void {
    const list = this.keys();
    if (!list.some((k) => k.id === this.aiKeyId)) this.aiKeyId = list[0]?.id ?? '';
  }

  private available(): Recipe[] {
    return this.recipes.filter((r) => r.areaIds.includes(this.areaId));
  }

  private syncRecipe(): void {
    const list = this.available();
    if (!list.some((r) => r.id === this.recipeId)) this.recipeId = list[0]?.id ?? '';
  }

  private async submit(): Promise<void> {
    this.busy = true;
    this.error = '';
    this.suggestion = '';
    try {
      await post('/api/v1/apps', {
        name: this.name.trim(),
        areaId: this.areaId,
        recipeId: this.recipeId,
        folderId: this.folderId,
        aiKeyId: this.aiKeyId,
      });
      navigate('/admin/apps');
    } catch (e) {
      this.error = errorMessage(e);
      if (e instanceof ApiError && typeof e.params.suggestion === 'string')
        this.suggestion = e.params.suggestion;
    } finally {
      this.busy = false;
    }
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    const list = this.available();
    const keys = this.keys();
    const ready =
      this.name.trim() !== '' && this.areaId !== '' && this.recipeId !== '' && !this.busy;
    return html`
      <h1>${t('create_app.title')}</h1>
      <p class="hint">${t('create_app.hint')}</p>
      <div class="form">
        ${textField(t('create_app.name'), this.name, (v) => (this.name = v), { supporting: t('create_app.name_hint') })}
        ${
          this.areas.length === 0
            ? html`<p class="warning">${t('create_app.no_areas')}</p>`
            : selectField(
                t('create_app.area'),
                this.areaId,
                this.areas.map((a) => [a.id, a.name]),
                (v) => {
                  this.areaId = v;
                  this.folderId = '';
                  this.syncKey();
                  this.syncRecipe();
                },
              )
        }
        ${
          this.areas.length > 0 && list.length === 0
            ? html`<p class="warning">${t('create_app.no_recipes')}</p>`
            : selectField(
                t('create_app.recipe'),
                this.recipeId,
                list.map((r) => [r.id, r.name]),
                (v) => (this.recipeId = v),
              )
        }
        ${
          this.folders.some((f) => f.areaId === this.areaId)
            ? selectField(
                t('create_app.folder'),
                this.folderId,
                [
                  ['', t('apps.no_folder')],
                  ...this.folders
                    .filter((f) => f.areaId === this.areaId)
                    .map((f) => [f.id, f.name] as [string, string]),
                ],
                (v) => (this.folderId = v),
              )
            : nothing
        }
        ${
          keys.length === 0
            ? html`<p class="warning">
                ${this.orgAdmin ? t('create_app.no_ai_keys') : t('create_app.no_ai_keys_area')}
                ${
                  this.orgAdmin
                    ? html`<a
                        href=${withBase('/admin/ai-keys')}
                        @click=${(e: Event) => (e.preventDefault(), navigate('/admin/ai-keys'))}
                        >${t('create_app.go_ai_keys')}</a
                      >`
                    : nothing
                }
              </p>`
            : selectField(
                t('create_app.ai_key'),
                this.aiKeyId,
                [
                  ['', t('create_app.no_ai')],
                  ...keys.map(
                    (k) => [k.id, k.model ? `${k.name} (${k.model})` : k.name] as [string, string],
                  ),
                ],
                (v) => (this.aiKeyId = v),
              )
        }
        ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
        ${
          this.suggestion
            ? html`<md-text-button
                @click=${() => {
                  this.name = this.suggestion;
                  this.suggestion = '';
                  this.error = '';
                }}
                >${t('create_app.use_suggestion', { name: this.suggestion })}</md-text-button
              >`
            : nothing
        }
        <div class="toolbar">
          <md-filled-button ?disabled=${!ready} @click=${() => void this.submit()}
            >${t('create_app.submit')}</md-filled-button
          >
          <md-text-button @click=${() => navigate('/admin/apps')}
            >${t('common.cancel')}</md-text-button
          >
        </div>
      </div>
    `;
  }
}

registerRoute({ pattern: '/admin/apps/new', tag: 'create-app-page', adminOnly: true, areaAdmin: true });
