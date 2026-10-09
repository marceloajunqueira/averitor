import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { del, errorMessage, get, post, put } from '../api/client';
import type { AgentId, AgentInfo, Area, Connection, EditorConfig, Recipe } from '../api/types';
import '../components/zoo-editor';
import { pageStyles, selectField, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

interface InitialFile {
  path: string;
  content: string;
}

const toFiles = (raw: unknown): InitialFile[] =>
  Array.isArray(raw)
    ? raw.map((f: { path?: unknown; content?: unknown }) => ({
        path: String(f?.path ?? ''),
        content: String(f?.content ?? ''),
      }))
    : [];

interface Draft {
  id: string; // vazio ao criar
  name: string;
  repoConnectionId: string;
  publisherConnectionId: string;
  agentsMd: string;
  approvalPolicy: 'safe' | 'full';
  agent: AgentId;
  zooCustom: boolean;
  zoo: Record<string, unknown> | null;
  memoryMB: string;
  cpus: string;
  diskMB: string;
  image: string;
  startCommand: string;
  previewPort: string;
  areaIds: string[];
  files: InitialFile[];
  keep: Pick<Recipe, 'editorConfig' | 'approvalLists'>;
}

const emptyDraft = (repo = '', pub = ''): Draft => ({
  id: '',
  name: '',
  repoConnectionId: repo,
  publisherConnectionId: pub,
  agentsMd: '',
  approvalPolicy: 'safe',
  agent: 'zoo-code',
  zooCustom: false,
  zoo: null,
  memoryMB: '',
  cpus: '',
  diskMB: '',
  image: '',
  startCommand: '',
  previewPort: '',
  areaIds: [],
  files: [],
  keep: { editorConfig: {} as EditorConfig, approvalLists: {} },
});

@customElement('recipes-page')
export class RecipesPage extends LitElement {
  static override styles = pageStyles;

  @state() private recipes: Recipe[] = [];
  @state() private areas: Area[] = [];
  @state() private repos: Connection[] = [];
  @state() private pubs: Connection[] = [];
  @state() private agentList: AgentInfo[] = [];
  @state() private draft: Draft | null = null;
  @state() private placeholders: string[] = [];
  @state() private error = '';
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const [recipes, conns, areas, agentList] = await Promise.all([
        get<Recipe[]>('/api/v1/recipes'),
        get<Connection[]>('/api/v1/connections'),
        get<Area[]>('/api/v1/areas').catch(() => [] as Area[]),
        get<AgentInfo[]>('/api/v1/recipes/agents').catch(() => [] as AgentInfo[]),
      ]);
      this.agentList = Array.isArray(agentList) ? agentList : [];
      this.recipes = recipes;
      this.repos = conns.filter((c) => c.kind === 'repo');
      this.pubs = conns.filter((c) => c.kind === 'publisher');
      this.areas = areas;
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private edit(r: Recipe): void {
    this.draft = {
      id: r.id,
      name: r.name,
      repoConnectionId: r.repoConnectionId,
      publisherConnectionId: r.publisherConnectionId,
      agentsMd: r.agentsMd,
      approvalPolicy: r.approvalPolicy,
      agent: r.editorConfig?.agent ?? 'zoo-code',
      zooCustom: Boolean(r.editorConfig?.zoo),
      zoo: r.editorConfig?.zoo ?? null,
      memoryMB: String(r.resources.memoryMB ?? ''),
      cpus: String(r.resources.cpus ?? ''),
      diskMB: String(r.resources.diskMB ?? ''),
      image: r.image,
      startCommand: r.startCommand,
      previewPort: r.previewPort ? String(r.previewPort) : '',
      areaIds: [...r.areaIds],
      files: toFiles(r.initialFiles),
      keep: {
        editorConfig: r.editorConfig,
        approvalLists: r.approvalLists,
      },
    };
    if (this.draft.zooCustom) void this.loadTemplate(false);
  }

  private set(patch: Partial<Draft>): void {
    if (this.draft) this.draft = { ...this.draft, ...patch };
  }

  private setFile(i: number, patch: Partial<InitialFile>): void {
    if (this.draft)
      this.set({ files: this.draft.files.map((f, j) => (j === i ? { ...f, ...patch } : f)) });
  }

  /** Copia os arquivos iniciais de outra Receita (ponto de partida para quem cria uma nova). */
  private copyFiles(recipeId: string): void {
    const from = this.recipes.find((r) => r.id === recipeId);
    if (from) this.set({ files: toFiles(from.initialFiles) });
  }

  /** Nova Receita: já com os arquivos iniciais da primeira Receita que os tem (eles são obrigatórios). */
  private startNew(): void {
    const draft = emptyDraft(this.repos[0]?.id, this.pubs[0]?.id);
    const donor = this.recipes.find((r) => toFiles(r.initialFiles).length > 0);
    this.draft = { ...draft, files: donor ? toFiles(donor.initialFiles) : [] };
  }

  /** Busca o modelo padrão do JSON do Zoo Code (e os placeholders); replace troca o JSON em edição por ele. */
  private async loadTemplate(replace: boolean): Promise<void> {
    try {
      const res = await get<{ template: Record<string, unknown>; placeholders: string[] }>(
        `/api/v1/recipes/zoo-template?policy=${this.draft?.approvalPolicy ?? 'safe'}`,
      );
      this.placeholders = res.placeholders;
      if (replace) this.set({ zoo: res.template });
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async toggleCustom(on: boolean): Promise<void> {
    if (!on) {
      this.set({ zooCustom: false });
      return;
    }
    this.set({ zooCustom: true });
    await this.loadTemplate(this.draft?.zoo == null);
  }

  private async save(): Promise<void> {
    const d = this.draft;
    if (!d) return;
    const num = (v: string) => (v.trim() === '' ? undefined : Number(v));
    const editorConfig: EditorConfig = { ...d.keep.editorConfig, agent: d.agent };
    delete editorConfig.zoo;
    if (d.agent === 'zoo-code' && d.zooCustom && d.zoo) editorConfig.zoo = d.zoo;
    const spec = {
      repoConnectionId: d.repoConnectionId,
      publisherConnectionId: d.publisherConnectionId,
      agentsMd: d.agentsMd,
      approvalPolicy: d.approvalPolicy,
      image: d.image,
      startCommand: d.startCommand,
      previewPort: num(d.previewPort) ?? 0,
      resources: { memoryMB: num(d.memoryMB), cpus: num(d.cpus), diskMB: num(d.diskMB) },
      initialFiles: d.files.filter((f) => f.path.trim() !== ''),
      editorConfig,
      approvalLists: d.keep.approvalLists,
    };
    try {
      if (d.id) {
        await post(`/api/v1/recipes/${d.id}/versions`, spec);
        await put(`/api/v1/recipes/${d.id}/areas`, { areaIds: d.areaIds });
      } else {
        await post('/api/v1/recipes', { name: d.name, areaIds: d.areaIds, ...spec });
      }
      this.draft = null;
      this.error = '';
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async destroy(r: Recipe): Promise<void> {
    if (!confirm(t('recipes.delete_confirm', { name: r.name }))) return;
    try {
      await del(`/api/v1/recipes/${r.id}`);
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private connName(list: Connection[], id: string): string {
    return list.find((c) => c.id === id)?.name ?? '—';
  }

  /** Agentes liberados pelo servidor; o da Receita em edição aparece mesmo que tenha saído da lista. */
  private agentOptions(current: AgentId): [string, string][] {
    const ids: string[] = this.agentList.length
      ? this.agentList.map((a) => a.id)
      : ['zoo-code', 'github-copilot'];
    if (!ids.includes(current)) ids.push(current);
    return ids.map((id) => [id, t(`recipes.agent.${id}`)]);
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    return html`
      <h1>${t('recipes.title')}</h1>
      <p class="hint">${t('recipes.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.draft ? this.renderForm(this.draft) : this.renderList()}
    `;
  }

  private renderList() {
    const blocked = this.repos.length === 0 || this.pubs.length === 0;
    return html`
      <div class="toolbar">
        <md-filled-button ?disabled=${blocked} @click=${() => this.startNew()}
          >${t('recipes.new')}</md-filled-button
        >
        ${blocked ? html`<span class="muted">${t('recipes.need_connections')}</span>` : nothing}
      </div>
      ${this.recipes.map(
        (r) => html`
          <div class="card">
            <header>
              <h2 class="grow">${r.name}</h2>
              <span class="chip">${t('recipes.version', { n: r.version })}</span>
              <span class="chip">${t(`recipes.agent.${r.editorConfig?.agent ?? 'zoo-code'}`)}</span>
              ${
                (r.editorConfig?.agent ?? 'zoo-code') === 'zoo-code'
                  ? html`<span class="chip ${r.approvalPolicy === 'full' ? 'warn' : ''}"
                      >${r.editorConfig?.zoo ? t('recipes.zoo.custom_chip') : t(`recipes.approval.${r.approvalPolicy}`)}</span
                    >`
                  : nothing
              }
            </header>
            <span class="muted"
              >${t('recipes.origin')}: ${this.connName(this.repos, r.repoConnectionId)} ·
              ${t('recipes.destination')}:
              ${this.connName(this.pubs, r.publisherConnectionId)}</span
            >
            <span class="muted"
              >${t('recipes.areas')}:
              ${r.areaIds.length ? r.areaIds.map((id) => this.areas.find((a) => a.id === id)?.name ?? id).join(', ') : t('recipes.no_areas')}</span
            >
            <div class="toolbar">
              <md-outlined-button @click=${() => this.edit(r)}
                >${t('recipes.edit')}</md-outlined-button
              >
              <md-text-button @click=${() => void this.destroy(r)}
                >${t('recipes.delete')}</md-text-button
              >
            </div>
          </div>
        `,
      )}
    `;
  }

  private renderZoo(d: Draft) {
    return html`
      ${selectField(
        t('recipes.approval'),
        d.approvalPolicy,
        [
          ['safe', t('recipes.approval.safe')],
          ['full', t('recipes.approval.full')],
        ],
        (v) => this.set({ approvalPolicy: v as 'safe' | 'full' }),
      )}
      ${d.approvalPolicy === 'full' ? html`<div class="warning" role="alert">${t('recipes.approval.full_warning')}</div>` : nothing}
      <label class="check"
        ><md-checkbox
          ?checked=${d.zooCustom}
          @change=${(e: Event) => void this.toggleCustom((e.target as HTMLInputElement).checked)}
        ></md-checkbox
        >${t('recipes.zoo.custom')}</label
      >
      <p class="hint">${t('recipes.zoo.custom_hint')}</p>
      ${
        d.zooCustom && d.zoo
          ? html`<zoo-editor
              .value=${d.zoo}
              .placeholders=${this.placeholders}
              @zoo-change=${(e: CustomEvent<Record<string, unknown>>) => this.set({ zoo: e.detail })}
              @zoo-reset=${() => void this.loadTemplate(true)}
            ></zoo-editor>`
          : nothing
      }
    `;
  }

  private renderFiles(d: Draft) {
    const donors = this.recipes.filter((r) => r.id !== d.id && toFiles(r.initialFiles).length > 0);
    return html`
      <fieldset class="agent">
        <legend>${t('recipes.files')}</legend>
        <p class="hint">${t('recipes.files_hint')}</p>
        ${d.files.map(
          (f, i) =>
            html`<div class="form">
              ${textField(t('recipes.file_path'), f.path, (v) => this.setFile(i, { path: v }), { placeholder: 'compose.yaml' })}
              ${textField(t('recipes.file_content'), f.content, (v) => this.setFile(i, { content: v }), { type: 'textarea', rows: 8 })}
              <div class="toolbar">
                <md-text-button
                  @click=${() => this.set({ files: d.files.filter((_, j) => j !== i) })}
                  >${t('recipes.file_remove')}</md-text-button
                >
              </div>
            </div>`,
        )}
        <div class="toolbar">
          <md-outlined-button
            @click=${() => this.set({ files: [...d.files, { path: '', content: '' }] })}
            >${t('recipes.file_add')}</md-outlined-button
          >
          ${
            donors.length
              ? selectField(
                  t('recipes.files_copy'),
                  '',
                  [['', '—'], ...donors.map((r): [string, string] => [r.id, r.name])],
                  (v) => this.copyFiles(v),
                )
              : nothing
          }
        </div>
      </fieldset>
    `;
  }

  private renderForm(d: Draft) {
    const conns = (l: Connection[]): [string, string][] => l.map((c) => [c.id, c.name]);
    return html`
      <div class="form">
        <h2>${d.id ? t('recipes.new_version') : t('recipes.new')}</h2>
        ${d.id ? nothing : textField(t('recipes.name'), d.name, (v) => this.set({ name: v }))}
        <div class="row">
          ${selectField(t('recipes.origin'), d.repoConnectionId, conns(this.repos), (v) => this.set({ repoConnectionId: v }))}
          ${selectField(t('recipes.destination'), d.publisherConnectionId, conns(this.pubs), (v) => this.set({ publisherConnectionId: v }))}
        </div>
        ${textField(t('recipes.agents'), d.agentsMd, (v) => this.set({ agentsMd: v }), { type: 'textarea', rows: 10, supporting: t('recipes.agents_hint') })}
        <fieldset class="agent">
          <legend>${t('recipes.agent_section')}</legend>
          <p class="muted">${t('recipes.editor_fixed')}</p>
          ${selectField(t('recipes.agent'), d.agent, this.agentOptions(d.agent), (v) =>
            this.set({ agent: v as Draft['agent'] }),
          )}
          <p class="hint">${t(`recipes.agent.${d.agent}.desc`)}</p>
          ${
            this.agentList.find((a) => a.id === d.agent)?.actionAudit === 'files'
              ? html`<p class="hint" role="note">${t('recipes.agent.audit_files')}</p>`
              : nothing
          }
          ${
            d.agent === 'github-copilot'
              ? html`<p class="hint">${t('recipes.agent.copilot_hint')}</p>`
              : d.agent === 'zoo-code'
                ? this.renderZoo(d)
                : nothing
          }
        </fieldset>
        ${this.renderFiles(d)}
        <div class="row">
          ${textField(t('recipes.memory'), d.memoryMB, (v) => this.set({ memoryMB: v }), { type: 'number' })}
          ${textField(t('recipes.cpus'), d.cpus, (v) => this.set({ cpus: v }), { type: 'number' })}
          ${textField(t('recipes.disk'), d.diskMB, (v) => this.set({ diskMB: v }), { type: 'number' })}
        </div>
        <div class="row">
          ${textField(t('recipes.image'), d.image, (v) => this.set({ image: v }), { supporting: t('recipes.image_hint') })}
          ${textField(t('recipes.start_command'), d.startCommand, (v) => this.set({ startCommand: v }), { supporting: t('recipes.start_command_hint') })}
          ${textField(t('recipes.preview_port'), d.previewPort, (v) => this.set({ previewPort: v }), { type: 'number', supporting: t('recipes.preview_port_hint') })}
        </div>
        <div>
          <strong>${t('recipes.available_in')}</strong>
          ${this.areas.length === 0 ? html`<p class="muted">${t('recipes.no_areas_yet')}</p>` : nothing}
          ${this.areas.map(
            (a) =>
              html`<label class="check"
                ><md-checkbox
                  ?checked=${d.areaIds.includes(a.id)}
                  @change=${(e: Event) => {
                    const on = (e.target as HTMLInputElement).checked;
                    this.set({
                      areaIds: on ? [...d.areaIds, a.id] : d.areaIds.filter((x) => x !== a.id),
                    });
                  }}
                ></md-checkbox
                >${a.name}</label
              >`,
          )}
        </div>
        ${d.id ? html`<p class="muted">${t('recipes.version_note')}</p>` : nothing}
        <div class="toolbar">
          <md-filled-button @click=${() => void this.save()}>${t('common.save')}</md-filled-button>
          <md-text-button @click=${() => (this.draft = null)}>${t('common.cancel')}</md-text-button>
        </div>
      </div>
    `;
  }
}

registerRoute({ pattern: '/admin/recipes', tag: 'recipes-page', adminOnly: true });
