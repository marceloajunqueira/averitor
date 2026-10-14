import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { del, errorMessage, get, post, put } from '../api/client';
import type { AreaInfo, UserInfo } from '../api/types';
import { icon } from '../components/icons';
import { dialog, iconButton, pageStyles, selectField, tableStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

/** Áreas em tabela; as pessoas de cada área são escolhidas numa janela (adicionar e remover). */
@customElement('areas-page')
export class AreasPage extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    css`
      ul.members {
        list-style: none;
        margin: 0;
        padding: 0;
        max-height: 320px;
        overflow-y: auto;
      }
      ul.members li {
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 2px 0;
        border-bottom: 1px solid var(--md-sys-color-outline-variant);
      }
      ul.members li:last-child {
        border-bottom: 0;
      }
      ul.members .who {
        flex: 1;
        min-width: 0;
        display: grid;
        overflow-wrap: anywhere;
      }
      .add-row {
        display: flex;
        align-items: center;
        gap: 12px;
      }
      .add-row md-outlined-select {
        flex: 1;
      }
      .admin-toggle {
        flex: none;
        font-size: 0.85rem;
      }
    `,
  ];

  @state() private areas: AreaInfo[] = [];
  @state() private users: UserInfo[] = [];
  @state() private newArea = '';
  @state() private managing = '';
  @state() private deleting = '';
  @state() private pick = '';
  @state() private error = '';
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      [this.areas, this.users] = await Promise.all([
        get<AreaInfo[]>('/api/v1/areas'),
        get<UserInfo[]>('/api/v1/users'),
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
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private manage(areaId: string): void {
    this.pick = '';
    this.managing = areaId;
  }

  private renderMembers(area: AreaInfo) {
    const members = this.users.filter((u) => u.areaIds.includes(area.id));
    const others = this.users.filter((u) => !u.areaIds.includes(area.id));
    return dialog(
      t('areas.members_title', { name: area.name }),
      html`
        <div class="add-row">
          ${selectField(
            t('areas.add_person'),
            this.pick,
            [['', t('areas.pick_person')], ...others.map((u) => [u.id, u.name ? `${u.name} (${u.email})` : u.email] as [string, string])],
            (v) => (this.pick = v),
          )}
          <md-filled-button
            ?disabled=${this.pick === ''}
            @click=${() => {
              const id = this.pick;
              this.pick = '';
              void this.run(() => put(`/api/v1/areas/${area.id}/members/${id}`));
            }}
            ><span slot="icon">${icon('add', 18)}</span>${t('areas.add')}</md-filled-button
          >
        </div>
        ${
          members.length === 0
            ? html`<p class="muted">${t('areas.no_members')}</p>`
            : html`<ul class="members">
                ${members.map(
                  (u) => html`<li>
                    <span class="who"
                      ><span>${u.name || u.email}</span>${u.name ? html`<span class="muted">${u.email}</span>` : nothing}</span
                    >
                    <label class="check admin-toggle" title=${t('areas.area_admin_hint')}
                      ><md-switch
                        ?selected=${(u.adminAreaIds ?? []).includes(area.id)}
                        @change=${(e: Event) => {
                          const on = (e.target as HTMLInputElement & { selected: boolean }).selected;
                          void this.run(() =>
                            on ? put(`/api/v1/areas/${area.id}/members/${u.id}/admin`) : del(`/api/v1/areas/${area.id}/members/${u.id}/admin`),
                          );
                        }}
                      ></md-switch
                      >${t('areas.area_admin')}</label
                    >
                    ${iconButton('trash', t('areas.remove_person', { name: u.name || u.email }), () => void this.run(() => del(`/api/v1/areas/${area.id}/members/${u.id}`)), { cls: 'danger' })}
                  </li>`,
                )}
              </ul>`
        }
      `,
      html`<md-text-button @click=${() => (this.managing = '')}>${t('common.close')}</md-text-button>`,
      () => (this.managing = ''),
    );
  }

  private renderDelete(area: AreaInfo) {
    return dialog(
      t('areas.delete_title', { name: area.name }),
      html`<p>${t('areas.delete_confirm')}</p>`,
      html`<md-text-button @click=${() => (this.deleting = '')}>${t('common.cancel')}</md-text-button>
        <md-filled-button
          @click=${() => {
            this.deleting = '';
            void this.run(() => del(`/api/v1/areas/${area.id}`));
          }}
          >${t('areas.delete')}</md-filled-button
        >`,
      () => (this.deleting = ''),
    );
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    const managed = this.areas.find((a) => a.id === this.managing);
    const removing = this.areas.find((a) => a.id === this.deleting);
    return html`
      <h1>${t('areas.title')}</h1>
      <p class="hint">${t('areas.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="toolbar">
        ${textField(t('areas.new_name'), this.newArea, (v) => (this.newArea = v))}
        <md-filled-button
          ?disabled=${this.newArea.trim() === ''}
          @click=${() => {
            const name = this.newArea;
            this.newArea = '';
            void this.run(() => post('/api/v1/areas', { name }));
          }}
          >${t('areas.create')}</md-filled-button
        >
      </div>
      ${
        this.areas.length === 0
          ? html`<p class="muted">${t('areas.empty')}</p>`
          : html`<div class="wrap">
              <table>
                <thead>
                  <tr>
                    <th scope="col">${t('areas.col.name')}</th>
                    <th scope="col">${t('areas.col.people')}</th>
                    <th scope="col" class="actions"><span class="sr">${t('people.actions')}</span></th>
                  </tr>
                </thead>
                <tbody>
                  ${this.areas.map(
                    (a) => html`<tr>
                      <td>${a.name}</td>
                      <td class="muted">${a.members}</td>
                      <td class="actions">
                        ${iconButton('group', t('areas.manage_people', { name: a.name }), () => this.manage(a.id))}
                        ${iconButton('trash', a.apps > 0 ? t('areas.delete_blocked', { n: a.apps }) : t('areas.delete'), () => (this.deleting = a.id), { cls: 'danger', disabled: a.apps > 0 })}
                      </td>
                    </tr>`,
                  )}
                </tbody>
              </table>
            </div>`
      }
      ${managed ? this.renderMembers(managed) : nothing}
      ${removing ? this.renderDelete(removing) : nothing}
    `;
  }
}

registerRoute({ pattern: '/admin/areas', tag: 'areas-page', adminOnly: true });
