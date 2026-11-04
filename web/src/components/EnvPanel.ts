import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, api, del, errorMessage, get, post } from '../api/client';
import type { EnvList, EnvVar } from '../api/types';
import { icon } from './icons';
import { pageStyles, textField } from './ui';
import { t } from '../i18n';

interface Draft {
  /** Nome da variável sendo editada; vazio quando é uma nova. */
  editing: string;
  name: string;
  value: string;
  isSecret: boolean;
}

/** Variáveis de ambiente do app: declaradas no compose.yaml ou manuais; segredos nunca voltam para a tela. */
@customElement('env-panel')
export class EnvPanel extends LitElement {
  static override styles = [
    pageStyles,
    css`
      table {
        width: 100%;
        border-collapse: collapse;
        table-layout: fixed;
      }
      th.col-name {
        width: 40%;
      }
      th.col-acts {
        width: 96px;
      }
      td.name {
        overflow-wrap: anywhere;
      }
      td.val {
        overflow: hidden;
      }
      /* valor longo (chave, token) não alarga a tabela: fica numa linha só, cortado com reticências */
      .val .mono {
        display: block;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
      }
      .form > * {
        min-width: 0;
      }
      th,
      td {
        text-align: left;
        padding: 8px 10px;
        border-bottom: 1px solid var(--md-sys-color-outline-variant);
        vertical-align: middle;
      }
      th {
        font-weight: 500;
        font-size: 0.8rem;
        color: var(--md-sys-color-on-surface-variant);
      }
      .mono {
        font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
      }
      .acts {
        display: flex;
        gap: 2px;
        justify-content: flex-end;
      }
      .wrap {
        overflow-x: auto;
      }
    `,
  ];

  @property() appId = '';

  @state() private data: EnvList | null = null;
  @state() private draft: Draft | null = null;
  @state() private error = '';
  @state() private notice = '';
  @state() private busy = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private get base(): string {
    return `/api/v1/apps/${this.appId}/publication/env`;
  }

  private async load(): Promise<void> {
    try {
      this.data = await get<EnvList>(this.base);
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async run(fn: () => Promise<unknown>, notice = ''): Promise<boolean> {
    this.busy = true;
    this.notice = '';
    try {
      await fn();
      this.error = '';
      this.notice = notice;
      await this.load();
      return true;
    } catch (e) {
      this.error =
        e instanceof ApiError && e.code === 'env.missing_required' && Array.isArray(e.params.names)
          ? t('env.missing_required', { names: (e.params.names as unknown as string[]).join(', ') })
          : errorMessage(e);
      return false;
    } finally {
      this.busy = false;
    }
  }

  private startEdit(v: EnvVar): void {
    this.draft = {
      editing: v.name,
      name: v.name,
      value: v.isSecret ? '' : (v.value ?? ''),
      isSecret: v.isSecret,
    };
  }

  private async save(): Promise<void> {
    const d = this.draft;
    if (!d) return;
    const ok = await this.run(() => {
      if (!d.editing)
        return post(this.base, { name: d.name.trim(), value: d.value, isSecret: d.isSecret });
      const cur = this.data?.vars.find((x) => x.name === d.editing);
      const body: { value?: string; isSecret?: boolean } = {};
      if (d.value !== '' || !cur?.isSecret) body.value = d.value;
      if (cur && cur.isSecret !== d.isSecret) body.isSecret = d.isSecret;
      return api('PUT', `${this.base}/${encodeURIComponent(d.editing)}`, body);
    });
    if (ok) this.draft = null;
  }

  private async apply(): Promise<void> {
    await this.run(async () => {
      const r = await post<{ publicationId: string | null }>(`${this.base}/apply`);
      this.notice = r.publicationId ? t('env.applied') : t('env.nothing_to_apply');
      this.dispatchEvent(new CustomEvent('applied', { bubbles: true, composed: true }));
    });
  }

  override render() {
    const d = this.data;
    if (!d)
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('publication.loading')}</p>`}`;
    return html`
      <h2>${t('env.title')}</h2>
      <p class="muted">${t('env.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.notice ? html`<p class="ok" role="status">${this.notice}</p>` : nothing}
      <div class="toolbar">
        <md-filled-button
          ?disabled=${this.busy || d.pendingChanges === 0}
          @click=${() => void this.apply()}
          >${t('env.apply')}${d.pendingChanges > 0 ? ` (${d.pendingChanges})` : ''}</md-filled-button
        >
        <md-outlined-button
          ?disabled=${this.busy}
          @click=${() => (this.draft = { editing: '', name: '', value: '', isSecret: false })}
          ><span slot="icon">${icon('add', 18)}</span>${t('env.add')}</md-outlined-button
        >
      </div>
      ${this.draft && !this.draft.editing ? this.renderForm(this.draft) : nothing}
      ${
        d.vars.length === 0
          ? html`<p class="muted">${t('env.empty')}</p>`
          : html`<div class="wrap">
              <table>
                <thead>
                  <tr>
                    <th scope="col" class="col-name">${t('env.name')}</th>
                    <th scope="col">${t('env.value')}</th>
                    <th scope="col" class="col-acts"></th>
                  </tr>
                </thead>
                <tbody>
                  ${d.vars.map((v) => this.renderRow(v))}
                </tbody>
              </table>
            </div>`
      }
    `;
  }

  private renderRow(v: EnvVar) {
    const editing = this.draft?.editing === v.name;
    const canDelete = v.source === 'manual' || v.state === 'unused';
    return html`
      <tr>
        <td class="name">
          <span class="mono">${v.name}</span>
          <div class="sub muted">
            ${v.required ? html`<span class="chip warn">${t('env.required')}</span> ` : nothing}
            ${v.isSecret ? html`<span class="chip">${t('env.secret')}</span> ` : nothing}
            ${v.pending ? html`<span class="chip busy">${v.removedOnApply ? t('env.removal') : t('env.pending')}</span> ` : nothing}
            ${v.state === 'unused' ? html`<span class="muted">${t('env.state.unused')}</span>` : html`<span class="muted">${t(`env.source.${v.source}`)}</span>`}
          </div>
        </td>
        <td class="val">
          ${
            v.isSecret
              ? v.set
                ? html`<span aria-label=${t('env.set')}>••••••••</span>`
                : html`<span class="muted">${t('env.not_set')}</span>`
              : v.value
                ? html`<span class="mono" title=${v.value}>${v.value}</span>`
                : html`<span class="muted">${t('env.not_set')}</span>`
          }
        </td>
        <td>
          <div class="acts">
            <button
              class="ibtn"
              aria-label=${t('env.edit')}
              title=${t('env.edit')}
              ?disabled=${this.busy}
              @click=${() => this.startEdit(v)}
            >
              ${icon('edit', 18)}
            </button>
            ${
              canDelete
                ? html`<button
                    class="ibtn danger"
                    aria-label=${t('env.delete')}
                    title=${t('env.delete')}
                    ?disabled=${this.busy}
                    @click=${() => void this.run(() => del(`${this.base}/${encodeURIComponent(v.name)}`))}
                  >
                    ${icon('trash', 18)}
                  </button>`
                : nothing
            }
          </div>
        </td>
      </tr>
      ${
        editing && this.draft
          ? html`<tr>
              <td colspan="3">${this.renderForm(this.draft)}</td>
            </tr>`
          : nothing
      }
    `;
  }

  private renderForm(d: Draft) {
    const creating = !d.editing;
    return html`<div class="form">
      ${
        creating
          ? textField(
              t('env.name'),
              d.name,
              (v) => (this.draft = { ...d, name: v.toUpperCase() }),
              { supporting: t('env.invalid_name_hint') },
            )
          : nothing
      }
      ${textField(
        d.isSecret ? t('env.value_secret') : t('env.value'),
        d.value,
        (v) => (this.draft = { ...d, value: v }),
        {
          type: d.isSecret ? 'password' : 'text',
        },
      )}
      <label class="check"
        ><md-checkbox
          ?checked=${d.isSecret}
          @change=${(e: Event) => (this.draft = { ...d, isSecret: (e.target as HTMLInputElement).checked })}
        ></md-checkbox
        >${t('env.secret')}</label
      >
      <div class="toolbar">
        <md-filled-button
          ?disabled=${this.busy || (creating && d.name.trim() === '')}
          @click=${() => void this.save()}
          >${t('env.save')}</md-filled-button
        >
        <md-text-button @click=${() => (this.draft = null)}>${t('common.cancel')}</md-text-button>
      </div>
    </div>`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'env-panel': EnvPanel;
  }
}
