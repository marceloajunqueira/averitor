import { LitElement, css, html, nothing, type PropertyValues, type TemplateResult } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { icon } from './icons';
import { pageStyles, textField } from './ui';
import { t } from '../i18n';

export interface InitialFile {
  path: string;
  content: string;
}

interface TreeNode {
  name: string;
  path: string;
  index: number; // posição em files; -1 nas pastas
  children: TreeNode[];
}

const clean = (p: string): string => p.trim().replace(/^\/+/, '');

function buildTree(files: InitialFile[]): TreeNode[] {
  const root: TreeNode = { name: '', path: '', index: -1, children: [] };
  files.forEach((f, index) => {
    const parts = clean(f.path).split('/').filter(Boolean);
    let at = root;
    parts.forEach((name, i) => {
      const path = parts.slice(0, i + 1).join('/');
      const last = i === parts.length - 1;
      let node = at.children.find((c) => c.name === name && c.index < 0 === !last);
      if (!node) {
        node = { name, path, index: last ? index : -1, children: [] };
        at.children.push(node);
      }
      at = node;
    });
  });
  const sort = (n: TreeNode): void => {
    n.children.sort(
      (a, b) => Number(b.index < 0) - Number(a.index < 0) || a.name.localeCompare(b.name),
    );
    n.children.forEach(sort);
  };
  sort(root);
  return root.children;
}

/**
 * Editor dos arquivos iniciais de uma Receita: árvore à esquerda e, ao escolher um arquivo, o caminho e o conteúdo à
 * direita, com "Salvar arquivo". Emite `files-change` (detail = a lista inteira) a cada arquivo salvo ou excluído.
 */
@customElement('recipe-files')
export class RecipeFiles extends LitElement {
  static override styles = [
    pageStyles,
    css`
      :host {
        display: block;
      }
      .wrap {
        display: grid;
        grid-template-columns: minmax(180px, 260px) 1fr;
        gap: 12px;
      }
      @media (max-width: 720px) {
        .wrap {
          grid-template-columns: 1fr;
        }
      }
      .tree {
        display: flex;
        flex-direction: column;
        gap: 8px;
        min-width: 0;
      }
      .list {
        border: 1px solid var(--md-sys-color-outline-variant);
        border-radius: 12px;
        padding: 6px;
        min-height: 200px;
        max-height: 460px;
        overflow: auto;
      }
      ul {
        list-style: none;
        margin: 0;
        padding: 0;
      }
      ul ul {
        padding-left: 14px;
      }
      .node {
        display: flex;
        align-items: center;
        gap: 6px;
        width: 100%;
        padding: 6px 8px;
        border: 0;
        border-radius: 8px;
        background: none;
        color: inherit;
        font: inherit;
        text-align: left;
        cursor: pointer;
      }
      .node:hover {
        background: var(--md-sys-color-surface-container-high);
      }
      .node[aria-selected='true'] {
        background: var(--md-sys-color-secondary-container);
        color: var(--md-sys-color-on-secondary-container);
      }
      .node:focus-visible {
        outline: 2px solid var(--md-sys-color-primary);
      }
      .node .name {
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .node .dot {
        margin-left: auto;
        color: var(--md-sys-color-primary);
      }
      .editor {
        display: flex;
        flex-direction: column;
        gap: 8px;
        min-width: 0;
      }
      textarea.code {
        box-sizing: border-box;
        width: 100%;
        min-height: 360px;
        padding: 10px 12px;
        border: 1px solid var(--md-sys-color-outline);
        border-radius: 8px;
        background: var(--md-sys-color-surface-container-lowest, var(--md-sys-color-surface));
        color: var(--md-sys-color-on-surface);
        font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
        font-size: 0.85rem;
        line-height: 1.45;
        tab-size: 2;
        white-space: pre;
        overflow: auto;
        resize: vertical;
      }
      textarea.code:focus-visible {
        outline: 2px solid var(--md-sys-color-primary);
      }
      .empty {
        display: grid;
        place-items: center;
        min-height: 200px;
        padding: 16px;
        text-align: center;
      }
    `,
  ];

  @property({ attribute: false }) files: InitialFile[] = [];
  /** Com uma stack escolhida, a lista vazia é válida: o servidor usa os arquivos da stack. */
  @property({ type: Boolean }) optional = false;

  @state() private selected = -1;
  @state() private pathDraft = '';
  @state() private contentDraft = '';
  @state() private collapsed = new Set<string>();
  private lastEmitted: InitialFile[] | null = null;

  override willUpdate(changed: PropertyValues): void {
    // lista trocada de fora (por exemplo, "Copiar de outra Receita"): recomeça a seleção
    if (changed.has('files') && this.files !== this.lastEmitted) {
      const first = this.files.findIndex((f) => clean(f.path) === 'compose.yaml');
      this.load(first >= 0 ? first : this.files.length ? 0 : -1);
    }
  }

  private load(index: number): void {
    this.selected = index;
    this.pathDraft = this.files[index]?.path ?? '';
    this.contentDraft = this.files[index]?.content ?? '';
  }

  private get dirty(): boolean {
    const f = this.files[this.selected];
    return !!f && (this.pathDraft !== f.path || this.contentDraft !== f.content);
  }

  /** Código de erro do caminho em edição, ou '' se está certo. */
  private get pathError(): string {
    const p = clean(this.pathDraft);
    if (!p) return 'empty';
    if (p.includes('..') || p.includes('\\') || p.endsWith('/')) return 'invalid';
    for (const [i, f] of this.files.entries()) {
      if (i === this.selected) continue;
      const other = clean(f.path);
      if (other === p) return 'duplicate';
      if (other.startsWith(`${p}/`) || p.startsWith(`${other}/`)) return 'conflict';
    }
    return '';
  }

  private emit(files: InitialFile[]): void {
    this.files = files;
    this.lastEmitted = files;
    this.dispatchEvent(new CustomEvent<InitialFile[]>('files-change', { detail: files }));
  }

  /** Guarda o arquivo em edição; falso se há alteração que não pode ser salva (caminho inválido). */
  flush(): boolean {
    if (!this.dirty) return true;
    if (this.pathError) return false;
    this.saveFile();
    return true;
  }

  private saveFile(): void {
    if (this.selected < 0 || this.pathError) return;
    const saved = { path: clean(this.pathDraft), content: this.contentDraft };
    this.emit(this.files.map((f, i) => (i === this.selected ? saved : f)));
    this.load(this.selected);
  }

  private confirmLeave(): boolean {
    return (
      !this.dirty ||
      confirm(t('recipes.file_discard_confirm', { path: this.files[this.selected]?.path ?? '' }))
    );
  }

  private pick(index: number): void {
    if (index !== this.selected && this.confirmLeave()) this.load(index);
  }

  private add(): void {
    if (!this.confirmLeave()) return;
    const taken = new Set(this.files.map((f) => clean(f.path)));
    let path = 'novo-arquivo.txt';
    for (let n = 2; taken.has(path); n++) path = `novo-arquivo-${n}.txt`;
    this.emit([...this.files, { path, content: '' }]);
    this.load(this.files.length - 1);
  }

  private removeFile(): void {
    const f = this.files[this.selected];
    if (!f || !confirm(t('recipes.file_remove_confirm', { path: f.path }))) return;
    const next = this.files.filter((_, i) => i !== this.selected);
    this.emit(next);
    this.load(Math.min(this.selected, next.length - 1));
  }

  private toggle(path: string): void {
    const next = new Set(this.collapsed);
    if (!next.delete(path)) next.add(path);
    this.collapsed = next;
  }

  private onKey(e: KeyboardEvent): void {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
      e.preventDefault();
      this.saveFile();
    }
  }

  private renderNodes(nodes: TreeNode[]): TemplateResult {
    return html`<ul role="group">
      ${nodes.map((n) => {
        if (n.index < 0) {
          const open = !this.collapsed.has(n.path);
          return html`<li role="none">
            <button
              class="node"
              role="treeitem"
              aria-expanded=${open}
              @click=${() => this.toggle(n.path)}
            >
              ${icon('folder', 18)}<span class="name">${n.name}</span>
            </button>
            ${open ? this.renderNodes(n.children) : nothing}
          </li>`;
        }
        const sel = n.index === this.selected;
        return html`<li role="none">
          <button
            class="node"
            role="treeitem"
            aria-selected=${sel}
            @click=${() => this.pick(n.index)}
          >
            ${icon('code', 18)}<span class="name">${n.name}</span
            >${sel && this.dirty ? html`<span class="dot" aria-hidden="true">●</span>` : nothing}
          </button>
        </li>`;
      })}
    </ul>`;
  }

  override render() {
    const error = this.pathError;
    const hasFile = this.selected >= 0 && this.files[this.selected];
    const noCompose = !this.files.some((f) => clean(f.path) === 'compose.yaml');
    return html`
      ${noCompose && !this.optional ? html`<p class="warning" role="note">${t('recipes.file_need_compose')}</p>` : nothing}
      <div class="wrap">
        <div class="tree">
          <div class="list" role="tree" aria-label=${t('recipes.file_tree')}>
            ${this.files.length ? this.renderNodes(buildTree(this.files)) : html`<p class="muted">${t('recipes.file_none_yet')}</p>`}
          </div>
          <md-outlined-button @click=${() => this.add()}
            >${t('recipes.file_add')}</md-outlined-button
          >
        </div>
        <div class="editor">
          ${
            hasFile
              ? html`
                  ${textField(t('recipes.file_path'), this.pathDraft, (v) => (this.pathDraft = v), { placeholder: 'compose.yaml' })}
                  ${error ? html`<span class="error" role="alert">${t(`recipes.file_error.${error}`)}</span>` : nothing}
                  <textarea
                    class="code"
                    aria-label=${t('recipes.file_content')}
                    spellcheck="false"
                    .value=${this.contentDraft}
                    @input=${(e: Event) => (this.contentDraft = (e.target as HTMLTextAreaElement).value)}
                    @keydown=${(e: KeyboardEvent) => this.onKey(e)}
                  ></textarea>
                  <div class="toolbar">
                    <md-filled-button
                      ?disabled=${!this.dirty || !!error}
                      @click=${() => this.saveFile()}
                      >${t('recipes.file_save')}</md-filled-button
                    >
                    <md-text-button
                      ?disabled=${!this.dirty}
                      @click=${() => this.load(this.selected)}
                      >${t('recipes.file_discard')}</md-text-button
                    >
                    <md-text-button @click=${() => this.removeFile()}
                      >${t('recipes.file_remove')}</md-text-button
                    >
                    ${this.dirty ? html`<span class="muted">${t('recipes.file_unsaved')}</span>` : nothing}
                  </div>
                `
              : html`<div class="empty muted">${t('recipes.file_none')}</div>`
          }
        </div>
      </div>
    `;
  }
}
