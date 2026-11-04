import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { api, del, errorMessage, get, post, put } from '../api/client';
import type { AgentId, AgentInfo, Area, Connection, EditorConfig, PromptBlocks, Recipe } from '../api/types';
import type { InitialFile } from '../components/recipe-files';
import '../components/zoo-editor';
import { chipPicker, pageStyles, selectField, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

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
  stack: string;
  promptProfile: string;
  promptWorkflow: string;
  /** Escolha de cada opção das instruções (nome -> valor); o que falta vale o padrão do servidor. */
  promptOptions: Record<string, string>;
  visualIdentity: boolean;
  /** Receita sem stack, perfil nem fluxo (só o texto livre): mantém os arquivos que já tem. */
  legacy: boolean;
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
  stack: '',
  promptProfile: '',
  promptWorkflow: '',
  promptOptions: {},
  visualIdentity: false,
  legacy: false,
  approvalPolicy: 'full',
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
  static override styles = [
    pageStyles,
    css`
      .form {
        max-width: 1200px;
      }
      .row > * {
        min-width: 260px;
      }
      .recipe {
        display: flex;
        align-items: center;
        gap: 10px;
        padding: 4px 8px 4px 14px;
        margin-bottom: 6px;
        border-radius: var(--averitor-radius);
        background: var(--md-sys-color-surface-container-high);
      }
      .recipe h2 {
        flex: none;
        font-size: 1rem;
      }
      .recipe .meta {
        flex: 1;
        min-width: 0;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        font-size: 0.8rem;
      }
      .recipe md-text-button {
        flex: none;
        --md-text-button-container-height: 32px;
      }
      @media (max-width: 839px) {
        .recipe {
          flex-wrap: wrap;
        }
        .recipe .meta {
          flex-basis: 100%;
          white-space: normal;
        }
      }
      .options {
        display: grid;
        grid-template-columns: repeat(2, minmax(0, 1fr));
        gap: 16px;
      }
      md-outlined-select {
        --md-outlined-select-text-field-input-text-size: 0.8125rem;
        --md-menu-item-label-text-size: 0.8125rem;
        --md-menu-item-label-text-line-height: 1.25rem;
      }
    `,
  ];

  @state() private recipes: Recipe[] = [];
  @state() private areas: Area[] = [];
  @state() private repos: Connection[] = [];
  @state() private pubs: Connection[] = [];
  @state() private agentList: AgentInfo[] = [];
  @state() private blocks: PromptBlocks | null = null;
  @state() private promptText = '';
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
      const [recipes, conns, areas, agentList, blocks] = await Promise.all([
        get<Recipe[]>('/api/v1/recipes'),
        get<Connection[]>('/api/v1/connections'),
        get<Area[]>('/api/v1/areas').catch(() => [] as Area[]),
        get<AgentInfo[]>('/api/v1/recipes/agents').catch(() => [] as AgentInfo[]),
        get<PromptBlocks>('/api/v1/recipes/prompt-blocks').catch(() => null),
      ]);
      this.blocks = blocks;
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
      stack: r.stack ?? '',
      promptProfile: r.promptProfile ?? '',
      promptWorkflow: r.promptWorkflow ?? '',
      promptOptions: { ...(r.promptOptions ?? {}) },
      visualIdentity: r.visualIdentity ?? false,
      legacy: !r.stack,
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

  /** Padrão de cada opção das instruções, como o servidor informa. */
  private optionDefaults(): Record<string, string> {
    return Object.fromEntries((this.blocks?.options ?? []).map((o) => [o.name, o.default]));
  }

  /** Nova Receita: com a primeira stack e os blocos padrão (os arquivos iniciais vêm da stack); sem stacks, copia os arquivos de outra Receita. */
  private startNew(): void {
    const draft = emptyDraft(this.repos[0]?.id, this.pubs[0]?.id);
    this.promptText = '';
    const stack = this.blocks?.stacks[0];
    if (this.blocks && stack) {
      this.draft = {
        ...draft,
        stack: stack.id,
        promptProfile: this.blocks.defaults.profile,
        promptWorkflow: this.blocks.defaults.workflow,
        promptOptions: this.optionDefaults(),
      };
      return;
    }
    const donor = this.recipes.find((r) => toFiles(r.initialFiles).length > 0);
    this.draft = { ...draft, legacy: true, files: donor ? toFiles(donor.initialFiles) : [] };
  }

  /** Troca a stack; o comando e a porta da prévia voltam a vir da stack se ainda eram os da stack anterior. */
  private changeStack(id: string): void {
    const d = this.draft;
    if (!d) return;
    const prev = this.blocks?.stacks.find((s) => s.id === d.stack);
    const stock =
      prev !== undefined && d.startCommand === prev.startCommand && d.previewPort === String(prev.previewPort);
    this.set(stock ? { stack: id, startCommand: '', previewPort: '' } : { stack: id });
  }

  /** Mostra o AGENTS.md que a Receita em edição montaria. */
  private async previewPrompt(): Promise<void> {
    const d = this.draft;
    if (!d) return;
    try {
      const res = await post<{ prompt: string }>('/api/v1/recipes/prompt-preview', {
        agentsMd: d.agentsMd,
        stack: d.stack,
        promptProfile: d.promptProfile,
        promptWorkflow: d.promptWorkflow,
        promptOptions: d.promptOptions,
        visualIdentity: d.visualIdentity,
      });
      this.promptText = res.prompt;
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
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
    const blocksUsed = d.stack !== '' || d.promptProfile !== '' || d.promptWorkflow !== '';
    const spec = {
      repoConnectionId: d.repoConnectionId,
      publisherConnectionId: d.publisherConnectionId,
      agentsMd: d.agentsMd,
      stack: d.stack,
      promptProfile: d.promptProfile,
      promptWorkflow: d.promptWorkflow,
      promptOptions: blocksUsed ? d.promptOptions : {},
      visualIdentity: blocksUsed && d.visualIdentity,
      approvalPolicy: d.approvalPolicy,
      image: d.image,
      startCommand: d.startCommand,
      previewPort: num(d.previewPort) ?? 0,
      resources: { memoryMB: num(d.memoryMB), cpus: num(d.cpus), diskMB: num(d.diskMB) },
      // com stack, os arquivos iniciais são sempre o modelo padrão dela (o servidor preenche); sem stack, ficam os que a Receita já tem
      initialFiles: d.stack !== '' ? [] : d.files.filter((f) => f.path.trim() !== ''),
      editorConfig,
      approvalLists: d.keep.approvalLists,
    };
    try {
      if (d.id) {
        const current = this.recipes.find((r) => r.id === d.id)?.name;
        if (d.name.trim() !== '' && d.name.trim() !== current)
          await api('PATCH', `/api/v1/recipes/${d.id}`, { name: d.name.trim() });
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
    if (id === '') return t('recipes.no_publish');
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
    const blocked = this.repos.length === 0;
    return html`
      <div class="toolbar">
        <md-filled-button ?disabled=${blocked} @click=${() => this.startNew()}
          >${t('recipes.new')}</md-filled-button
        >
        ${blocked ? html`<span class="muted">${t('recipes.need_connections')}</span>` : nothing}
      </div>
      ${this.recipes.map((r) => {
        const agent = r.editorConfig?.agent ?? 'zoo-code';
        const areas = r.areaIds.length
          ? r.areaIds.map((id) => this.areas.find((a) => a.id === id)?.name ?? id).join(', ')
          : t('recipes.no_areas');
        const meta = `${t('recipes.origin')}: ${this.connName(this.repos, r.repoConnectionId)} · ${t('recipes.destination')}: ${this.connName(this.pubs, r.publisherConnectionId)} · ${t('recipes.areas')}: ${areas}`;
        return html`
          <div class="recipe">
            <h2>${r.name}</h2>
            <span class="chip">${t('recipes.version', { n: r.version })}</span>
            <span class="chip">${t(`recipes.agent.${agent}`)}</span>
            ${
              agent === 'zoo-code' || agent === 'opencode'
                ? html`<span class="chip ${r.approvalPolicy === 'full' ? 'warn' : ''}"
                    >${agent === 'zoo-code' && r.editorConfig?.zoo ? t('recipes.zoo.custom_chip') : t(`recipes.approval.${r.approvalPolicy}`)}</span
                  >`
                : nothing
            }
            <span class="muted meta" title=${meta}>${meta}</span>
            <md-text-button @click=${() => this.edit(r)}>${t('recipes.edit')}</md-text-button>
            <md-text-button @click=${() => void this.destroy(r)}>${t('recipes.delete')}</md-text-button>
          </div>
        `;
      })}
    `;
  }

  private renderApproval(d: Draft) {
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
    `;
  }

  private renderZoo(d: Draft) {
    return html`
      ${this.renderApproval(d)}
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

  /** Opções das instruções (cada uma é uma lista) e a identidade visual da empresa. */
  private renderPromptOptions(d: Draft, b: PromptBlocks) {
    return html`
      <p class="hint">${t('recipes.options_hint')}</p>
      <div class="options">
        ${(b.options ?? []).map((o) =>
          selectField(
            t(`recipes.option.${o.name}`),
            d.promptOptions[o.name] ?? o.default,
            o.values.map((v): [string, string] => [v, t(`recipes.option.${o.name}.${v}`)]),
            (v) => this.set({ promptOptions: { ...d.promptOptions, [o.name]: v } }),
          ),
        )}
      </div>
      <label class="check"
        ><md-checkbox
          ?checked=${d.visualIdentity}
          @change=${(e: Event) => this.set({ visualIdentity: (e.target as HTMLInputElement).checked })}
        ></md-checkbox
        >${t('recipes.visual_identity')}</label
      >
      <p class="hint">${t('recipes.visual_identity_hint')}</p>
    `;
  }

  private renderPrompt(d: Draft) {
    const b = this.blocks;
    // sem stack, perfil nem fluxo (Receita antiga) a lista aceita "—"; nas demais, sempre há uma escolha
    const opts = (ids: string[], key: string): [string, string][] => [
      ...(d.legacy ? ([['', '—']] as [string, string][]) : []),
      ...ids.map((id): [string, string] => [id, t(`recipes.${key}.${id}`)]),
    ];
    const unused = d.stack === '' && d.promptProfile === '' && d.promptWorkflow === '';
    return html`
      <fieldset class="agent">
        <legend>${t('recipes.prompt_section')}</legend>
        ${
          b
            ? html`
                <p class="hint">${t('recipes.stack_hint')}</p>
                ${selectField(t('recipes.stack'), d.stack, opts(b.stacks.map((s) => s.id), 'stack'), (v) =>
                  this.changeStack(v),
                )}
                <div class="row">
                  ${selectField(t('recipes.profile'), d.promptProfile, opts(b.profiles, 'profile'), (v) =>
                    this.set({ promptProfile: v }),
                  )}
                  ${selectField(t('recipes.workflow'), d.promptWorkflow, opts(b.workflows, 'workflow'), (v) =>
                    this.set({ promptWorkflow: v }),
                  )}
                </div>
                ${unused ? html`<p class="hint">${t('recipes.prompt_legacy')}</p>` : this.renderPromptOptions(d, b)}
              `
            : nothing
        }
        ${textField(
          unused ? t('recipes.agents') : t('recipes.agents_extra'),
          d.agentsMd,
          (v) => this.set({ agentsMd: v }),
          { type: 'textarea', rows: 6, supporting: t(unused ? 'recipes.agents_hint' : 'recipes.agents_extra_hint') },
        )}
        ${
          unused
            ? nothing
            : html`<div class="toolbar">
                  <md-outlined-button @click=${() => void this.previewPrompt()}
                    >${t('recipes.prompt_preview')}</md-outlined-button
                  >
                  ${
                    this.promptText
                      ? html`<md-text-button @click=${() => (this.promptText = '')}
                          >${t('recipes.prompt_preview_close')}</md-text-button
                        >`
                      : nothing
                  }
                </div>
                ${
                  this.promptText
                    ? html`<p class="hint">${t('recipes.prompt_preview_hint')}</p>
                        <pre style="white-space: pre-wrap; max-height: 24rem; overflow: auto">${this.promptText}</pre>`
                    : nothing
                }`
        }
      </fieldset>
    `;
  }

  private renderForm(d: Draft) {
    const conns = (l: Connection[]): [string, string][] => l.map((c) => [c.id, c.name]);
    return html`
      <div class="form">
        <h2>${d.id ? t('recipes.new_version') : t('recipes.new')}</h2>
        ${textField(t('recipes.name'), d.name, (v) => this.set({ name: v }))}
        <div class="row">
          ${selectField(t('recipes.origin'), d.repoConnectionId, conns(this.repos), (v) => this.set({ repoConnectionId: v }))}
          ${selectField(t('recipes.destination'), d.publisherConnectionId, [['', t('recipes.no_publish')], ...conns(this.pubs)], (v) =>
            this.set({ publisherConnectionId: v }),
          )}
        </div>
        ${d.publisherConnectionId === '' ? html`<p class="hint">${t('recipes.no_publish_hint')}</p>` : nothing}
        ${this.renderPrompt(d)}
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
                : d.agent === 'opencode'
                  ? this.renderApproval(d)
                  : nothing
          }
        </fieldset>
        <div class="row">
          ${textField(t('recipes.memory'), d.memoryMB, (v) => this.set({ memoryMB: v }), { type: 'number' })}
          ${textField(t('recipes.cpus'), d.cpus, (v) => this.set({ cpus: v }), { type: 'number' })}
          ${textField(t('recipes.disk'), d.diskMB, (v) => this.set({ diskMB: v }), { type: 'number' })}
        </div>
        <p class="hint">${t('recipes.resources_hint')}</p>
        <div class="row">
          ${textField(t('recipes.image'), d.image, (v) => this.set({ image: v }), { supporting: t('recipes.image_hint') })}
          ${textField(t('recipes.start_command'), d.startCommand, (v) => this.set({ startCommand: v }), { supporting: t('recipes.start_command_hint') })}
          ${textField(t('recipes.preview_port'), d.previewPort, (v) => this.set({ previewPort: v }), { type: 'number', supporting: t('recipes.preview_port_hint') })}
        </div>
        <div>
          <strong>${t('recipes.available_in')}</strong>
          ${this.areas.length === 0 ? html`<p class="muted">${t('recipes.no_areas_yet')}</p>` : chipPicker(this.areas, d.areaIds, t('recipes.all_areas'), (ids) => this.set({ areaIds: ids }))}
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
