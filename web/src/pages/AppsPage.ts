import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { api, del, errorMessage, get, post } from '../api/client';
import type { AIKey, Area, AppInfo, Folder, Recipe, StepView } from '../api/types';
import { pageStyles, selectField, textField } from '../components/ui';
import { workspaceStateLabel } from '../components/workspace-state';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';

interface MoveDraft {
  appId: string;
  areaId: string;
  folderId: string;
}

interface DeleteDraft {
  appId: string;
  keepRepo: boolean;
  keepPublication: boolean;
  typed: string;
}

@customElement('apps-page')
export class AppsPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
      ul.steps {
        list-style: none;
        padding: 0;
        margin: 8px 0 12px;
        display: grid;
        gap: 4px;
      }
      h3 {
        margin: 24px 0 8px;
        font-weight: 500;
        font-size: 1.1rem;
      }
      h4 {
        margin: 12px 0 4px;
        font-weight: 400;
        color: var(--md-sys-color-on-surface-variant);
      }
    `,
  ];

  @state() private apps: AppInfo[] = [];
  @state() private areas: Area[] = [];
  @state() private folders: Folder[] = [];
  @state() private aiKeys: AIKey[] = [];
  @state() private recipes: Recipe[] = [];
  @state() private move: MoveDraft | null = null;
  @state() private removal: DeleteDraft | null = null;
  @state() private newFolder: { areaId: string; name: string } | null = null;
  @state() private error = '';
  @state() private retrying = '';
  @state() private loading = true;
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => {
      if (
        this.apps.some(
          (a) => a.activity || (a.run && (a.run.state === 'pending' || a.run.state === 'running')),
        )
      )
        void this.load();
    }, 3000);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      [this.apps, this.areas, this.folders, this.aiKeys, this.recipes] = await Promise.all([
        get<AppInfo[]>('/api/v1/apps'),
        get<Area[]>('/api/v1/areas'),
        get<Folder[]>('/api/v1/folders'),
        get<AIKey[]>('/api/v1/ai-keys'),
        get<Recipe[]>('/api/v1/recipes'),
      ]);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private async run(fn: () => Promise<unknown>): Promise<void> {
    try {
      await fn();
      this.error = '';
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async retry(a: AppInfo): Promise<void> {
    this.retrying = a.id;
    try {
      await this.run(() => post(`/api/v1/apps/${a.id}/retry`));
      await new Promise((r) => setTimeout(r, 1500)); // a nova tentativa roda em segundo plano
      await this.load();
    } finally {
      this.retrying = '';
    }
  }

  private act(a: AppInfo, path: string): void {
    void this.run(() => post(`/api/v1/apps/${a.id}/workspace/${path}`));
  }

  private async takeover(a: AppInfo): Promise<void> {
    try {
      await post(`/api/v1/apps/${a.id}/workspace/takeover`);
      navigate(`/open/${a.id}`);
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async submitMove(): Promise<void> {
    const m = this.move;
    if (!m) return;
    await this.run(() =>
      post(`/api/v1/apps/${m.appId}/move`, { areaId: m.areaId, folderId: m.folderId }),
    );
    if (!this.error) this.move = null;
  }

  private async submitDelete(a: AppInfo): Promise<void> {
    const d = this.removal;
    if (!d) return;
    await this.run(() =>
      api('DELETE', `/api/v1/apps/${a.id}`, {
        keepRepo: d.keepRepo,
        keepPublication: d.keepPublication,
        confirm: true,
      }),
    );
    if (!this.error) this.removal = null;
  }

  private stepIcon(s: StepView): string {
    return { done: '✔', running: '…', failed: '✖', pending: '○' }[s.state];
  }

  private stepError(s: StepView): string {
    if (s.state !== 'failed' || !s.errorCode) return '';
    const reason = s.params?.reason;
    const key = `error.provisioning.reason.${reason}`;
    const specific = reason ? t(key) : '';
    return specific && specific !== key ? specific : t(`error.${s.errorCode}`, s.params ?? {});
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    return html`
      <h1>${t('apps.title')}</h1>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="toolbar">
        <md-filled-button @click=${() => navigate('/admin/apps/new')}
          >${t('apps.new')}</md-filled-button
        >
      </div>
      ${this.apps.length === 0 ? html`<p class="muted">${t('apps.empty')}</p>` : nothing}
      ${this.areas.map((area) => this.renderArea(area))}
    `;
  }

  private renderArea(area: Area) {
    const inArea = this.apps.filter((a) => a.areaId === area.id);
    const folders = this.folders.filter((f) => f.areaId === area.id);
    if (inArea.length === 0 && folders.length === 0) return nothing;
    const loose = inArea.filter((a) => !a.folderId || !folders.some((f) => f.id === a.folderId));
    const creating = this.newFolder?.areaId === area.id ? this.newFolder : null;
    return html`
      <h3>${area.name}</h3>
      ${loose.map((a) => this.renderApp(a))}
      ${folders.map(
        (f) => html`
          <h4>
            ${t('apps.folder')}: ${f.name}
            <md-text-button @click=${() => void this.run(() => del(`/api/v1/folders/${f.id}`))}
              >${t('apps.folder_delete')}</md-text-button
            >
          </h4>
          ${inArea.filter((a) => a.folderId === f.id).map((a) => this.renderApp(a))}
        `,
      )}
      ${
        creating
          ? html`<div class="toolbar">
              ${textField(t('apps.folder_name'), creating.name, (v) => (this.newFolder = { areaId: area.id, name: v }))}
              <md-filled-button
                ?disabled=${creating.name.trim() === ''}
                @click=${() => {
                  const name = creating.name;
                  this.newFolder = null;
                  void this.run(() => post('/api/v1/folders', { areaId: area.id, name }));
                }}
                >${t('common.save')}</md-filled-button
              >
              <md-text-button @click=${() => (this.newFolder = null)}
                >${t('common.cancel')}</md-text-button
              >
            </div>`
          : html`<md-text-button @click=${() => (this.newFolder = { areaId: area.id, name: '' })}
              >${t('apps.folder_new')}</md-text-button
            >`
      }
    `;
  }

  private renderApp(a: AppInfo) {
    const run = a.run;
    const inProgress = run && run.state !== 'done';
    return html`
      <div class="card">
        <header>
          <h2 class="grow">${a.name}</h2>
          <span class="chip"
            >${workspaceStateLabel(a.workspaceState || 'preparing', a.activity)}</span
          >
        </header>
        ${a.publicUrl ? html`<a href=${a.publicUrl} target="_blank" rel="noopener noreferrer">${a.publicUrl}</a>` : nothing}
        ${
          a.lastPublicationStatus
            ? html`<span class="muted"
                >${t('apps.last_publication')}: ${t(`publication.${a.lastPublicationStatus}`)}</span
              >`
            : nothing
        }
        ${this.renderAIKey(a)}
        ${inProgress && run ? this.renderRun(a, run.state, run.steps) : this.renderActions(a)}
        ${this.move?.appId === a.id ? this.renderMove(this.move) : nothing}
        ${this.removal?.appId === a.id ? this.renderDelete(a, this.removal) : nothing}
      </div>
    `;
  }

  private renderAIKey(a: AppInfo) {
    const recipes = this.recipes.filter((r) => r.areaIds.includes(a.areaId));
    const recipePicker =
      recipes.length > 1
        ? html`<div>
            ${selectField(
              t('create_app.recipe'),
              a.recipeId,
              recipes.map((r) => [r.id, r.name] as [string, string]),
              (v) => void this.run(() => post(`/api/v1/apps/${a.id}/recipe`, { recipeId: v })),
            )}
            <span class="muted">${t('apps.recipe_hint')}</span>
          </div>`
        : nothing;
    if (this.aiKeys.length === 0 && !a.aiKeyId) return recipePicker;
    return html`${recipePicker}
      <div>
        ${selectField(
          t('apps.ai_key'),
          a.aiKeyId ?? '',
          [
            ['', t('create_app.no_ai')],
            ...this.aiKeys.map((k) => [k.id, k.name] as [string, string]),
          ],
          (v) => void this.run(() => api('PATCH', `/api/v1/apps/${a.id}`, { aiKeyId: v })),
        )}
        <span class="muted">${t('apps.ai_key_hint')}</span>
      </div>`;
  }

  private renderRun(a: AppInfo, state: string, steps: StepView[]) {
    return html`<div>
      <strong
        >${state === 'failed' ? t('apps.provisioning_failed') : t('apps.provisioning')}</strong
      >
      <ul class="steps">
        ${steps.map(
          (s) =>
            html`<li class=${s.state === 'failed' ? 'error' : s.state === 'done' ? 'ok' : 'muted'}>
              ${this.stepIcon(s)} ${t(`step.${s.name}`)}
              ${s.state === 'failed' ? html`<div class="error">${this.stepError(s)}</div>` : nothing}
              ${
                s.state === 'failed'
                  ? html`<div class="muted">
                      ${t('apps.attempts', { n: s.attempts })}${s.detail ? html` · ${s.detail}` : nothing}
                    </div>`
                  : nothing
              }
            </li>`,
        )}
      </ul>
      ${
        state === 'failed'
          ? html`<div class="toolbar">
              <md-filled-button
                ?disabled=${this.retrying === a.id}
                @click=${() => void this.retry(a)}
                >${t('apps.retry')}</md-filled-button
              >
              <md-text-button
                @click=${() => (this.removal = { appId: a.id, keepRepo: false, keepPublication: false, typed: '' })}
                >${t('common.delete')}</md-text-button
              >
              ${this.retrying === a.id ? html`<span class="muted" role="status">${t('apps.retrying')}</span>` : nothing}
            </div>`
          : nothing
      }
    </div>`;
  }

  private renderActions(a: AppInfo) {
    return html`<div class="toolbar">
      <md-filled-button @click=${() => navigate(`/open/${a.id}`)}
        >${t('apps.open')}</md-filled-button
      >
      ${
        a.workspaceState === 'running'
          ? html`<md-outlined-button @click=${() => this.act(a, 'stop')}
                >${t('apps.stop')}</md-outlined-button
              >
              <md-outlined-button @click=${() => void this.takeover(a)}
                >${t('apps.takeover')}</md-outlined-button
              >
              <md-text-button @click=${() => this.act(a, 'lock/release')}
                >${t('apps.release')}</md-text-button
              >`
          : html`<md-outlined-button
              ?disabled=${a.workspaceState === 'preparing'}
              @click=${() => this.act(a, 'start')}
              >${t('apps.start')}</md-outlined-button
            >`
      }
      <md-text-button @click=${() => navigate(`/terminal/${a.id}`)}
        >${t('apps.terminal')}</md-text-button
      >
      <md-text-button
        @click=${() => void this.run(() => api('PATCH', `/api/v1/apps/${a.id}`, { terminalEnabled: !a.terminalEnabled }))}
        >${a.terminalEnabled ? t('apps.terminal_disable') : t('apps.terminal_enable')}</md-text-button
      >
      <md-text-button
        @click=${() => (this.move = { appId: a.id, areaId: a.areaId, folderId: a.folderId ?? '' })}
        >${t('apps.move')}</md-text-button
      >
      <md-text-button
        @click=${() => (this.removal = { appId: a.id, keepRepo: false, keepPublication: false, typed: '' })}
        >${t('common.delete')}</md-text-button
      >
    </div>`;
  }

  private renderMove(m: MoveDraft) {
    const folders = this.folders.filter((f) => f.areaId === m.areaId);
    return html`<div class="form">
      <strong>${t('apps.move')}</strong>
      ${selectField(
        t('create_app.area'),
        m.areaId,
        this.areas.map((a) => [a.id, a.name]),
        (v) => (this.move = { ...m, areaId: v, folderId: '' }),
      )}
      ${selectField(t('apps.folder'), m.folderId, [['', t('apps.no_folder')], ...folders.map((f) => [f.id, f.name] as [string, string])], (v) => (this.move = { ...m, folderId: v }))}
      <div class="toolbar">
        <md-filled-button @click=${() => void this.submitMove()}
          >${t('apps.move')}</md-filled-button
        >
        <md-text-button @click=${() => (this.move = null)}>${t('common.cancel')}</md-text-button>
      </div>
    </div>`;
  }

  private renderDelete(a: AppInfo, d: DeleteDraft) {
    return html`<div class="form">
      <div class="warning" role="alert">${t('apps.delete_warning', { name: a.name })}</div>
      <label class="check"
        ><md-checkbox
          ?checked=${d.keepRepo}
          @change=${(e: Event) => (this.removal = { ...d, keepRepo: (e.target as HTMLInputElement).checked })}
        ></md-checkbox
        >${t('apps.keep_repo')}</label
      >
      <label class="check"
        ><md-checkbox
          ?checked=${d.keepPublication}
          @change=${(e: Event) => (this.removal = { ...d, keepPublication: (e.target as HTMLInputElement).checked })}
        ></md-checkbox
        >${t('apps.keep_publication')}</label
      >
      ${textField(t('apps.delete_type_name', { name: a.name }), d.typed, (v) => (this.removal = { ...d, typed: v }))}
      <div class="toolbar">
        <md-filled-button ?disabled=${d.typed !== a.name} @click=${() => void this.submitDelete(a)}
          >${t('apps.delete_confirm')}</md-filled-button
        >
        <md-text-button @click=${() => (this.removal = null)}>${t('common.cancel')}</md-text-button>
      </div>
    </div>`;
  }
}

registerRoute({ pattern: '/admin/apps', tag: 'apps-page', adminOnly: true });
