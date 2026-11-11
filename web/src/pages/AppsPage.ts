import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { api, canOperatePlatform, del, errorMessage, get, post, type Me } from '../api/client';
import type { AIKey, Area, AppInfo, Folder, Recipe, StepView } from '../api/types';
import { icon, type IconName } from '../components/icons';
import { stepError, stepIcon } from '../components/steps';
import {
  activityBar,
  filterSelect,
  iconButton,
  pageStyles,
  selectField,
  textField,
} from '../components/ui';
import { workspaceStateLabel, workspaceStateTone } from '../components/workspace-state';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';
import { withBase } from '../base';

interface EditDraft {
  appId: string;
  areaId: string;
  folderId: string;
  aiKeyId: string;
  recipeId: string;
  terminalEnabled: boolean;
  publicationMgmtEnabled: boolean;
  memoryMB: string;
  diskMB: string;
}

interface DeleteDraft {
  appId: string;
  keepRepo: boolean;
  keepPublication: boolean;
  typed: string;
}

const NO_FOLDER = '__none';
const FILTERS_KEY = 'averitor.apps.filters';

/** Filtros da listagem guardados na sessão do navegador, para voltar filtrado ao sair e entrar na tela. */
function readFilters(): { area: string; folder: string; state: string } {
  try {
    const v = JSON.parse(sessionStorage.getItem(FILTERS_KEY) ?? '{}') as Record<string, unknown>;
    const str = (x: unknown) => (typeof x === 'string' ? x : '');
    return { area: str(v.area), folder: str(v.folder), state: str(v.state) };
  } catch {
    return { area: '', folder: '', state: '' };
  }
}

interface RowAction {
  icon: IconName;
  label: string;
  caption: string;
  run: () => void;
  disabled?: boolean;
  danger?: boolean;
}

@customElement('apps-page')
export class AppsPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
      ul.steps {
        list-style: none;
        padding: 0;
        margin: 8px 0 4px;
        display: grid;
        gap: 4px;
      }
      .group-head {
        display: flex;
        align-items: center;
        gap: 8px;
        margin: 18px 0 6px;
      }
      .group-head h2 {
        margin: 0;
        font-size: 1rem;
        font-weight: 500;
      }
      .group-head .count {
        font-size: 0.8rem;
      }
      .group-head .grow {
        flex: 1;
      }
      .folder-head {
        display: flex;
        align-items: center;
        gap: 6px;
        margin: 10px 0 4px 4px;
        font-size: 0.85rem;
        color: var(--md-sys-color-on-surface-variant);
      }
      .app {
        margin-bottom: 6px;
        padding: 6px 10px;
        border-radius: 12px;
        background: var(--md-sys-color-surface-container-high);
      }
      .line {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 6px 10px;
        min-height: 40px;
      }
      .bulk {
        display: flex;
        flex-wrap: wrap;
        align-items: center;
        gap: 6px 12px;
        margin: 4px 0 8px;
      }
      .bulk md-outlined-button.danger {
        --md-outlined-button-label-text-color: var(--md-sys-color-error);
        --md-outlined-button-icon-color: var(--md-sys-color-error);
      }
      .bulk-delete {
        margin-bottom: 12px;
      }
      md-checkbox.sel {
        flex: none;
        margin: 0 -4px 0 -2px;
      }
      .appico {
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
        align-items: center;
        flex-wrap: wrap;
        gap: 2px 12px;
        font-size: 0.78rem;
        color: var(--md-sys-color-on-surface-variant);
      }
      .sub .m {
        display: inline-flex;
        align-items: center;
        gap: 4px;
      }
      .sub a {
        color: inherit;
      }
      .sub .user {
        color: var(--md-sys-color-on-surface);
      }
      .pub.ok {
        color: #a5e3a9;
      }
      .pub.bad {
        color: var(--md-sys-color-error);
      }
      .more {
        display: inline-flex;
        position: relative;
      }
      .more .danger {
        color: var(--md-sys-color-error);
      }
      .more md-menu {
        min-width: 260px;
        --md-menu-item-label-text-size: 0.8125rem;
        --md-menu-item-label-text-line-height: 1.25rem;
      }
      .more md-menu-item {
        white-space: nowrap;
      }
      .app md-linear-progress {
        margin: 2px 0 4px;
      }
      .actions {
        display: flex;
        align-items: center;
        gap: 2px;
        flex: none;
      }
      @media (max-width: 599px) {
        .actions {
          flex: 0 1 auto;
          flex-wrap: wrap;
          gap: 0;
          max-width: 100%;
        }
      }
      .extra {
        display: grid;
        gap: 12px;
        padding: 8px 4px 6px;
      }
      .filters select.filter {
        min-width: 150px;
      }
    `,
  ];

  @property({ attribute: false }) me?: Me;
  @state() private apps: AppInfo[] = [];
  @state() private areas: Area[] = [];
  @state() private folders: Folder[] = [];
  @state() private aiKeys: AIKey[] = [];
  @state() private recipes: Recipe[] = [];
  @state() private edit: EditDraft | null = null;
  @state() private removal: DeleteDraft | null = null;
  @state() private newFolder: { areaId: string; name: string } | null = null;
  @state() private areaFilter = readFilters().area;
  @state() private folderFilter = readFilters().folder;
  @state() private stateFilter = readFilters().state;
  @state() private selected: string[] = [];
  @state() private bulkBusy = false;
  @state() private bulkRecipe: { items: { app: AppInfo; warnings: string[] }[] } | null = null;
  @state() private bulkDelete: {
    keepRepo: boolean;
    keepPublication: boolean;
    typed: string;
  } | null = null;
  @state() private error = '';
  @state() private notice = '';
  @state() private cardError: { appId: string; message: string } | null = null;
  @state() private retrying = '';
  @state() private loading = true;
  private timer: number | undefined;

  /** O admin de área não muda Receita, terminal nem gestão da publicação dos apps (só o admin). */
  /** Memória e disco do app só quem opera a plataforma muda (no standalone, o admin). */
  private get canResources(): boolean {
    return !!this.me && canOperatePlatform(this.me);
  }

  private get orgAdmin(): boolean {
    return !this.me || this.me.user.role === 'admin';
  }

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
      this.selected = this.selected.filter((id) => this.apps.some((a) => a.id === id));
      this.dropStaleFilters();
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

  /** Recria, vazio, o ambiente que ficou num servidor perdido: o código volta do Git e se perde só o que não foi enviado. */
  private async recreate(a: AppInfo): Promise<void> {
    if (!window.confirm(t('apps.recreate_confirm', { name: a.name }))) return;
    try {
      await post(`/api/v1/apps/${a.id}/recreate`);
      this.cardError = null;
      await this.load();
    } catch (e) {
      this.cardError = { appId: a.id, message: errorMessage(e) };
    }
  }

  private act(a: AppInfo, path: string): void {
    void this.doAct(a, path);
  }

  // o erro aparece no card do app: com muitos apps, a mensagem no topo da página fica fora da tela
  private async doAct(a: AppInfo, path: string): Promise<void> {
    try {
      await post(`/api/v1/apps/${a.id}/workspace/${path}`);
      this.cardError = null;
      this.error = '';
      await this.load();
    } catch (e) {
      this.cardError = { appId: a.id, message: errorMessage(e) };
    }
  }

  private startEdit(a: AppInfo): void {
    this.removal = null;
    this.edit =
      this.edit?.appId === a.id
        ? null
        : {
            appId: a.id,
            areaId: a.areaId,
            folderId: a.folderId ?? '',
            aiKeyId: a.aiKeyId ?? '',
            recipeId: a.recipeId,
            terminalEnabled: a.terminalEnabled,
            publicationMgmtEnabled: a.publicationMgmtEnabled,
            memoryMB: a.memoryMB ? String(a.memoryMB) : '',
            diskMB: a.diskMB ? String(a.diskMB) : '',
          };
  }

  private toggleMenu(id: string): void {
    const menu = this.renderRoot.querySelector<HTMLElement & { open: boolean }>(
      `#${CSS.escape(id)}-menu`,
    );
    if (menu) menu.open = !menu.open;
  }

  private async submitEdit(a: AppInfo): Promise<void> {
    const d = this.edit;
    if (!d) return;
    this.notice = '';
    await this.run(async () => {
      if (d.areaId !== a.areaId || d.folderId !== (a.folderId ?? ''))
        await post(`/api/v1/apps/${a.id}/move`, { areaId: d.areaId, folderId: d.folderId });
      if (d.aiKeyId !== (a.aiKeyId ?? ''))
        await api('PATCH', `/api/v1/apps/${a.id}`, { aiKeyId: d.aiKeyId });
      if (this.orgAdmin && d.recipeId !== a.recipeId)
        await post(`/api/v1/apps/${a.id}/recipe`, { recipeId: d.recipeId });
      if (this.orgAdmin && d.terminalEnabled !== a.terminalEnabled)
        await api('PATCH', `/api/v1/apps/${a.id}`, { terminalEnabled: d.terminalEnabled });
      if (this.orgAdmin && d.publicationMgmtEnabled !== a.publicationMgmtEnabled)
        await api('PATCH', `/api/v1/apps/${a.id}`, {
          publicationMgmtEnabled: d.publicationMgmtEnabled,
        });
      if (this.canResources && (d.memoryMB !== (a.memoryMB ? String(a.memoryMB) : '') || d.diskMB !== (a.diskMB ? String(a.diskMB) : ''))) {
        const r = await api<{ restartNeeded: boolean }>('PUT', `/api/v1/apps/${a.id}/resources`, {
          memoryMB: Number(d.memoryMB) || 0,
          diskMB: Number(d.diskMB) || 0,
        });
        this.notice = r.restartNeeded ? t('apps.resources_restart') : '';
      }
    });
    if (!this.error) this.edit = null;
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

  private toggleSelected(id: string, on: boolean): void {
    this.selected = on ? [...this.selected, id] : this.selected.filter((x) => x !== id);
  }

  private toggleAll(shown: AppInfo[], on: boolean): void {
    this.selected = on ? shown.map((a) => a.id) : [];
  }

  /** Aplica Pausar ou Retomar aos apps selecionados que estão no estado certo, um de cada vez. */
  private async bulkRun(kind: 'stop' | 'start', list: AppInfo[]): Promise<void> {
    this.bulkBusy = true;
    const failed: string[] = [];
    for (const a of list) {
      try {
        await post(`/api/v1/apps/${a.id}/workspace/${kind}`);
      } catch {
        failed.push(a.name);
      }
    }
    await this.finishBulk(failed);
  }

  /** Verifica, app por app, o que a versão mais recente da Receita de cada um não atende, antes de pedir a confirmação. */
  private async bulkRecipeCheck(list: AppInfo[]): Promise<void> {
    this.bulkBusy = true;
    const items: { app: AppInfo; warnings: string[] }[] = [];
    const failed: string[] = [];
    for (const a of list) {
      try {
        const res = await post<{ warnings: { code: string }[] }>(
          `/api/v1/apps/${a.id}/recipe/check`,
          { recipeId: a.recipeId },
        );
        items.push({ app: a, warnings: res.warnings.map((w) => w.code) });
      } catch {
        failed.push(a.name);
      }
    }
    this.bulkBusy = false;
    this.bulkRecipe = items.length > 0 ? { items } : null;
    if (failed.length > 0) this.error = t('apps.bulk_failed', { names: failed.join(', ') });
  }

  private async bulkRecipeApply(): Promise<void> {
    const d = this.bulkRecipe;
    if (!d) return;
    this.bulkBusy = true;
    const failed: string[] = [];
    for (const { app } of d.items) {
      try {
        await post(`/api/v1/apps/${app.id}/recipe`, { recipeId: app.recipeId });
      } catch {
        failed.push(app.name);
      }
    }
    this.bulkRecipe = null;
    await this.finishBulk(failed);
  }

  private async bulkRemove(list: AppInfo[]): Promise<void> {
    const d = this.bulkDelete;
    if (!d) return;
    this.bulkBusy = true;
    const failed: string[] = [];
    for (const a of list) {
      try {
        await api('DELETE', `/api/v1/apps/${a.id}`, {
          keepRepo: d.keepRepo,
          keepPublication: d.keepPublication,
          confirm: true,
        });
      } catch {
        failed.push(a.name);
      }
    }
    this.bulkDelete = null;
    await this.finishBulk(failed);
  }

  private async finishBulk(failed: string[]): Promise<void> {
    this.selected = [];
    this.bulkBusy = false;
    await this.load();
    if (failed.length > 0) this.error = t('apps.bulk_failed', { names: failed.join(', ') });
  }

  private startDelete(a: AppInfo): void {
    this.edit = null;
    this.removal = { appId: a.id, keepRepo: false, keepPublication: false, typed: '' };
  }

  private passesFilter(a: AppInfo): boolean {
    if (this.areaFilter && a.areaId !== this.areaFilter) return false;
    if (
      this.folderFilter === NO_FOLDER
        ? a.folderId
        : this.folderFilter && a.folderId !== this.folderFilter
    )
      return false;
    const on = a.workspaceState === 'running' || a.workspaceState === 'starting';
    switch (this.stateFilter) {
      case 'running':
        return on;
      case 'stopped':
        return a.workspaceState === 'stopped' || a.workspaceState === 'stopping';
      case 'in_use':
        return Boolean(a.inUseBy);
      default:
        return true;
    }
  }

  private setArea(v: string): void {
    this.areaFilter = v;
    const f = this.folders.find((x) => x.id === this.folderFilter);
    if (f && v && f.areaId !== v) this.folderFilter = '';
    this.saveFilters();
  }

  private setFolder(v: string): void {
    this.folderFilter = v;
    this.saveFilters();
  }

  private setState(v: string): void {
    this.stateFilter = v;
    this.saveFilters();
  }

  private saveFilters(): void {
    try {
      sessionStorage.setItem(
        FILTERS_KEY,
        JSON.stringify({ area: this.areaFilter, folder: this.folderFilter, state: this.stateFilter }),
      );
    } catch {
      // sessionStorage indisponível: o filtro só não sobrevive à troca de tela
    }
  }

  /** Área ou pasta apagada desde a última visita não pode deixar a lista vazia sem o filtro aparecer. */
  private dropStaleFilters(): void {
    if (this.areaFilter && !this.areas.some((a) => a.id === this.areaFilter)) this.areaFilter = '';
    if (
      this.folderFilter &&
      this.folderFilter !== NO_FOLDER &&
      !this.folders.some((f) => f.id === this.folderFilter)
    )
      this.folderFilter = '';
    this.saveFilters();
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    const folderOptions: [string, string][] = [
      ['', t('apps.all_folders')],
      [NO_FOLDER, t('apps.no_folder')],
      ...this.folders
        .filter((f) => !this.areaFilter || f.areaId === this.areaFilter)
        .map(
          (f) =>
            [
              f.id,
              this.areaFilter
                ? f.name
                : `${this.areas.find((a) => a.id === f.areaId)?.name ?? ''} / ${f.name}`,
            ] as [string, string],
        ),
    ];
    const shown = this.apps.filter((a) => this.passesFilter(a));
    const filtering = this.areaFilter !== '' || this.folderFilter !== '' || this.stateFilter !== '';
    return html`
      <div class="page-head">
        <h1>${t('apps.title')}</h1>
        <md-filled-button @click=${() => navigate('/admin/apps/new')}
          ><span slot="icon">${icon('add', 18)}</span>${t('apps.new')}</md-filled-button
        >
      </div>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.notice ? html`<p role="status">${this.notice}</p>` : nothing}
      <div class="filters">
        ${filterSelect(t('apps.filter_area'), this.areaFilter, [['', t('apps.all_areas')], ...this.areas.map((a) => [a.id, a.name] as [string, string])], (v) => this.setArea(v))}
        ${filterSelect(t('apps.filter_folder'), this.folderFilter, folderOptions, (v) => this.setFolder(v))}
        ${filterSelect(
          t('apps.filter_state'),
          this.stateFilter,
          [
            ['', t('apps.all_states')],
            ['running', t('apps.state_running')],
            ['stopped', t('apps.state_stopped')],
            ['in_use', t('apps.state_in_use')],
          ],
          (v) => this.setState(v),
        )}
        <span class="count muted" role="status">${t('apps.count', { n: shown.length })}</span>
      </div>
      ${this.renderBulk(shown)}
      ${this.apps.length === 0 ? html`<p class="muted">${t('apps.empty')}</p>` : nothing}
      ${this.apps.length > 0 && shown.length === 0 ? html`<p class="muted">${t('apps.no_match')}</p>` : nothing}
      ${this.areas.map((area) => this.renderArea(area, shown, filtering))}
    `;
  }

  private renderBulk(shown: AppInfo[]) {
    if (shown.length === 0) return nothing;
    const chosen = shown.filter((a) => this.selected.includes(a.id));
    const idle = (a: AppInfo) => !a.activity && !(a.run && a.run.state !== 'done');
    const stoppable = chosen.filter((a) => a.workspaceState === 'running' && idle(a));
    const startable = chosen.filter((a) => a.workspaceState === 'stopped' && idle(a));
    const removable = chosen.filter((a) => a.activity?.kind !== 'delete');
    const all = chosen.length === shown.length;
    const d = this.bulkDelete;
    const word = t('apps.bulk_delete_word');
    return html`
      <div class="bulk">
        <label class="check"
          ><md-checkbox
            aria-label=${t('apps.select_all')}
            ?checked=${all}
            ?indeterminate=${chosen.length > 0 && !all}
            @change=${(e: Event) => this.toggleAll(shown, (e.target as HTMLInputElement).checked)}
          ></md-checkbox
          >${t('apps.select_all')}</label
        >
        ${
          chosen.length > 0
            ? html`<span class="muted" role="status"
                  >${t('apps.selected', { n: chosen.length })}</span
                >
                <md-outlined-button
                  ?disabled=${stoppable.length === 0 || this.bulkBusy}
                  @click=${() => void this.bulkRun('stop', stoppable)}
                  ><span slot="icon">${icon('stop', 18)}</span>${t('apps.stop')}
                  (${stoppable.length})</md-outlined-button
                >
                <md-outlined-button
                  ?disabled=${startable.length === 0 || this.bulkBusy}
                  @click=${() => void this.bulkRun('start', startable)}
                  ><span slot="icon">${icon('play', 18)}</span>${t('apps.start')}
                  (${startable.length})</md-outlined-button
                >
                ${
                  this.orgAdmin
                    ? html`<md-outlined-button
                        ?disabled=${chosen.length === 0 || this.bulkBusy}
                        @click=${() => void this.bulkRecipeCheck(chosen)}
                        >${t('apps.bulk_apply_recipe')} (${chosen.length})</md-outlined-button
                      >`
                    : nothing
                }
                <md-outlined-button
                  class="danger"
                  ?disabled=${removable.length === 0 || this.bulkBusy}
                  @click=${() => (this.bulkDelete = { keepRepo: false, keepPublication: false, typed: '' })}
                  ><span slot="icon">${icon('trash', 18)}</span>${t('common.delete')}
                  (${removable.length})</md-outlined-button
                >
                <md-text-button @click=${() => (this.selected = [])}
                  >${t('apps.bulk_clear')}</md-text-button
                >`
            : nothing
        }
      </div>
      ${
        this.bulkRecipe && chosen.length > 0
          ? html`<div class="form bulk-delete">
              <h2>${t('apps.bulk_recipe_title', { n: this.bulkRecipe.items.length })}</h2>
              <p class="muted">${t('apps.bulk_recipe_hint')}</p>
              <ul>
                ${this.bulkRecipe.items.map(
                  ({ app, warnings }) =>
                    html`<li>
                      <strong>${app.name}</strong>
                      ${
                        warnings.length === 0
                          ? html`<span class="muted">${t('apps.bulk_recipe_ok')}</span>`
                          : warnings.map(
                              (w) =>
                                html`<span class="warn" role="note"
                                  >${t(`apps.warning.${w}`)}</span
                                >`,
                            )
                      }
                    </li>`,
                )}
              </ul>
              <div class="toolbar">
                <md-filled-button
                  ?disabled=${this.bulkBusy}
                  @click=${() => void this.bulkRecipeApply()}
                  >${t('apps.bulk_recipe_confirm')}</md-filled-button
                >
                <md-text-button @click=${() => (this.bulkRecipe = null)}
                  >${t('common.cancel')}</md-text-button
                >
              </div>
            </div>`
          : nothing
      }
      ${
        d && chosen.length > 0
          ? html`<div class="form bulk-delete">
              <div class="warning" role="alert">
                ${t('apps.bulk_delete_warning', { n: removable.length, names: removable.map((a) => a.name).join(', ') })}
              </div>
              <label class="check"
                ><md-checkbox
                  ?checked=${d.keepRepo}
                  @change=${(e: Event) => (this.bulkDelete = { ...d, keepRepo: (e.target as HTMLInputElement).checked })}
                ></md-checkbox
                >${t('apps.keep_repo')}</label
              >
              <label class="check"
                ><md-checkbox
                  ?checked=${d.keepPublication}
                  @change=${(e: Event) => (this.bulkDelete = { ...d, keepPublication: (e.target as HTMLInputElement).checked })}
                ></md-checkbox
                >${t('apps.keep_publication')}</label
              >
              ${textField(t('apps.bulk_delete_type', { word }), d.typed, (v) => (this.bulkDelete = { ...d, typed: v }))}
              <div class="toolbar">
                <md-filled-button
                  ?disabled=${d.typed.trim().toLowerCase() !== word || this.bulkBusy}
                  @click=${() => void this.bulkRemove(removable)}
                  >${t('apps.delete_confirm')}</md-filled-button
                >
                <md-text-button @click=${() => (this.bulkDelete = null)}
                  >${t('common.cancel')}</md-text-button
                >
              </div>
            </div>`
          : nothing
      }
    `;
  }

  private renderArea(area: Area, shown: AppInfo[], filtering: boolean) {
    const inArea = shown.filter((a) => a.areaId === area.id);
    const folders = this.folders.filter((f) => f.areaId === area.id);
    if (inArea.length === 0 && (filtering || folders.length === 0)) return nothing;
    const loose = inArea.filter((a) => !a.folderId || !folders.some((f) => f.id === a.folderId));
    const creating = this.newFolder?.areaId === area.id ? this.newFolder : null;
    return html`
      <div class="group-head">
        ${icon('person', 18)}
        <h2>${area.name}</h2>
        <span class="count muted">${inArea.length}</span>
        <span class="grow"></span>
        ${iconButton('folder', t('apps.folder_new'), () => (this.newFolder = { areaId: area.id, name: '' }))}
      </div>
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
          : nothing
      }
      ${loose.map((a) => this.renderApp(a))}
      ${folders.map((f) => {
        const inFolder = inArea.filter((a) => a.folderId === f.id);
        if (filtering && inFolder.length === 0) return nothing;
        return html`
          <div class="folder-head">
            ${icon('folder', 16)}<span>${f.name}</span>
            ${iconButton('trash', t('apps.folder_delete'), () => void this.run(() => del(`/api/v1/folders/${f.id}`)), { cls: 'danger' })}
          </div>
          ${inFolder.map((a) => this.renderApp(a))}
        `;
      })}
    `;
  }

  private host(url: string): string {
    try {
      return new URL(url).host;
    } catch {
      return url;
    }
  }

  private renderApp(a: AppInfo) {
    const run = a.run;
    const inProgress = run && run.state !== 'done';
    const failed = run?.state === 'failed';
    const tone = workspaceStateTone(a.workspaceState || 'preparing', a.activity, failed);
    const label = failed
      ? t('apps.status_failed')
      : workspaceStateLabel(a.workspaceState || 'preparing', a.activity);
    const deleting = a.activity?.kind === 'delete';
    const running = a.workspaceState === 'running' || a.workspaceState === 'starting';
    const folder = this.folders.find((f) => f.id === a.folderId);
    const pub = a.lastPublicationStatus;
    const menuId = `more-${a.id}`;
    const secondary: RowAction[] = [
      ...(a.workspaceState === 'lost'
        ? [{ icon: 'sync' as IconName, label: t('apps.recreate'), caption: t('apps.recreate'), run: () => void this.recreate(a) }]
        : []),
      ...(deleting || inProgress
        ? []
        : [
            {
              icon: 'unlock' as IconName,
              label: t('apps.release'),
              caption: t('apps.release'),
              run: () => this.act(a, 'lock/release'),
              disabled: !a.inUseBy,
            },
          ]),
      {
        icon: 'bug',
        label: t('apps.debug'),
        caption: t('apps.debug_short'),
        run: () => navigate(`/admin/apps/${a.id}/log`),
      },
      ...(deleting || inProgress
        ? []
        : [
            {
              icon: 'disk' as IconName,
              label: t('apps.backups'),
              caption: t('apps.backups_short'),
              run: () => navigate(`/admin/apps/${a.id}/backups`),
            },
            {
              icon: 'edit' as IconName,
              label: t('apps.edit'),
              caption: t('apps.edit'),
              run: () => this.startEdit(a),
            },
          ]),
      ...(deleting
        ? []
        : [
            {
              icon: 'trash' as IconName,
              label: t('common.delete'),
              caption: t('common.delete'),
              run: () => this.startDelete(a),
              danger: true,
            },
          ]),
    ];
    return html`
      <div class="app">
        <div class="line">
          <md-checkbox
            class="sel"
            aria-label=${t('apps.select_one', { name: a.name })}
            ?checked=${this.selected.includes(a.id)}
            @change=${(e: Event) => this.toggleSelected(a.id, (e.target as HTMLInputElement).checked)}
          ></md-checkbox>
          <span class="appico">${icon('code', 18)}</span>
          <div class="main">
            <div class="title">
              <strong>${a.name}</strong>
              <span class="chip ${tone}">${label}</span>
              <span class="chip">${t(`recipes.agent.${a.agent ?? 'zoo-code'}`)}</span>
              ${a.visibility === 'public' ? html`<span class="chip warn">${t('apps.badge_public')}</span>` : nothing}
            </div>
            <div class="sub">
              ${a.inUseBy ? html`<span class="m user">${icon('person', 14)}${t('my_apps.in_use_by', { name: a.inUseBy })}</span>` : nothing}
              ${folder ? html`<span class="m">${icon('folder', 14)}${folder.name}</span>` : nothing}
              ${
                a.publicUrl
                  ? html`<a class="m" href=${a.publicUrl} target="_blank" rel="noopener noreferrer"
                      >${icon('external', 14)}${this.host(a.publicUrl)}</a
                    >`
                  : nothing
              }
              ${
                pub
                  ? html`<span
                      class="m pub ${pub === 'success' ? 'ok' : pub === 'failed' ? 'bad' : ''}"
                      title="${t('apps.last_publication')}: ${t(`publication.${pub}`)}"
                      >${icon(pub === 'failed' ? 'error' : 'check', 14)}<span class="sr"
                        >${t('apps.last_publication')}: ${t(`publication.${pub}`)}</span
                      ></span
                    >`
                  : nothing
              }
            </div>
          </div>
          <div class="actions">
            ${
              deleting || inProgress
                ? nothing
                : html`
                    ${iconButton('code', t('apps.open'), () => navigate(`/open/${a.id}`), { caption: t('apps.open'), disabled: a.workspaceState === 'preparing' })}
                    ${iconButton('terminal', t('apps.terminal'), () => navigate(`/terminal/${a.id}`), { caption: t('apps.terminal'), disabled: a.workspaceState === 'preparing' })}
                    ${iconButton('preview', t('chat.view_app'), () => void window.open(withBase(`/preview/${a.id}`), '_blank', 'noopener,noreferrer'), { caption: t('chat.view_app'), disabled: a.workspaceState !== 'running' })}
                    ${
                      running
                        ? iconButton('stop', t('apps.stop'), () => this.act(a, 'stop'), {
                            caption: t('apps.stop'),
                          })
                        : iconButton('play', t('apps.start'), () => this.act(a, 'start'), {
                            caption: t('apps.start'),
                            disabled: a.workspaceState === 'preparing',
                          })
                    }
                    ${iconButton('shield', t('apps.publication'), () => navigate(`/apps/${a.id}/publication`), { caption: t('apps.publication'), disabled: !a.publicUrl })}
                  `
            }
            <span class="more">
              <button
                class="ibtn"
                id=${menuId}
                aria-label=${t('apps.more')}
                title=${t('apps.more')}
                aria-haspopup="menu"
                @click=${() => this.toggleMenu(menuId)}
              >
                ${icon('more', 18)}
              </button>
              <md-menu id="${menuId}-menu" anchor=${menuId}>
                ${secondary.map(
                  (x) =>
                    html`<md-menu-item ?disabled=${x.disabled} @click=${x.run}>
                      <span slot="start" class=${x.danger ? 'danger' : ''}
                        >${icon(x.icon, 18)}</span
                      >
                      <div slot="headline">${x.caption}</div>
                    </md-menu-item>`,
                )}
              </md-menu>
            </span>
          </div>
        </div>
        ${this.cardError?.appId === a.id ? html`<p class="error" role="alert">${this.cardError.message}</p>` : nothing}
        ${a.activity ? activityBar(label) : nothing}
        ${!deleting && inProgress && run ? html`<div class="extra">${this.renderRun(a, run.state, run.steps)}</div>` : nothing}
        ${this.edit?.appId === a.id ? html`<div class="extra">${this.renderEdit(a, this.edit)}</div>` : nothing}
        ${this.removal?.appId === a.id ? html`<div class="extra">${this.renderDelete(a, this.removal)}</div>` : nothing}
      </div>
    `;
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
              ${stepIcon(s)} ${t(`step.${s.name}`)}
              ${s.state === 'failed' ? html`<div class="error">${stepError(s)}</div>` : nothing}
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
              ${this.retrying === a.id ? html`<span class="muted" role="status">${t('apps.retrying')}</span>` : nothing}
            </div>`
          : nothing
      }
    </div>`;
  }

  private renderEdit(a: AppInfo, d: EditDraft) {
    const folders = this.folders.filter((f) => f.areaId === d.areaId);
    const recipes = this.recipes.filter((r) => r.areaIds.includes(d.areaId));
    return html`<div class="form">
      <strong>${t('apps.edit')}</strong>
      <div class="row">
        ${selectField(
          t('create_app.area'),
          d.areaId,
          this.areas.map((x) => [x.id, x.name] as [string, string]),
          (v) => (this.edit = { ...d, areaId: v, folderId: '' }),
        )}
        ${selectField(
          t('apps.folder'),
          d.folderId,
          [['', t('apps.no_folder')], ...folders.map((f) => [f.id, f.name] as [string, string])],
          (v) => (this.edit = { ...d, folderId: v }),
        )}
      </div>
      <div class="row">
        <div>
          ${selectField(
            t('apps.ai_key'),
            d.aiKeyId,
            [
              ['', t('create_app.no_ai')],
              ...this.aiKeys.map((k) => [k.id, k.name] as [string, string]),
            ],
            (v) => (this.edit = { ...d, aiKeyId: v }),
          )}
          <span class="muted">${t('apps.ai_key_hint')}</span>
        </div>
        ${
          this.orgAdmin && recipes.length > 1
            ? html`<div>
                ${selectField(
                  t('create_app.recipe'),
                  d.recipeId,
                  recipes.map((r) => [r.id, r.name] as [string, string]),
                  (v) => (this.edit = { ...d, recipeId: v }),
                )}
                <span class="muted">${t('apps.recipe_hint')}</span>
              </div>`
            : nothing
        }
      </div>
      ${
        this.orgAdmin
          ? html`<label class="check"
                ><md-checkbox
                  ?checked=${d.terminalEnabled}
                  @change=${(e: Event) => (this.edit = { ...d, terminalEnabled: (e.target as HTMLInputElement).checked })}
                ></md-checkbox
                >${t('apps.terminal_allowed')}</label
              >
              <label class="check"
                ><md-checkbox
                  ?checked=${d.publicationMgmtEnabled}
                  @change=${(e: Event) => (this.edit = { ...d, publicationMgmtEnabled: (e.target as HTMLInputElement).checked })}
                ></md-checkbox
                >${t('apps.publication_mgmt')}</label
              >
              <span class="muted">${t('apps.publication_mgmt_hint')}</span>`
          : nothing
      }
      ${
        this.canResources
          ? html`<div class="row">
                ${textField(t('apps.memory_mb'), d.memoryMB, (v) => (this.edit = { ...d, memoryMB: v }), { type: 'number' })}
                ${textField(t('apps.disk_mb'), d.diskMB, (v) => (this.edit = { ...d, diskMB: v }), { type: 'number' })}
              </div>
              <span class="muted">${t('apps.resources_hint')}</span>`
          : nothing
      }
      <div class="toolbar">
        <md-filled-button @click=${() => void this.submitEdit(a)}
          >${t('common.save')}</md-filled-button
        >
        <md-text-button @click=${() => (this.edit = null)}>${t('common.cancel')}</md-text-button>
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

registerRoute({ pattern: '/admin/apps', tag: 'apps-page', adminOnly: true, areaAdmin: true });
