import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { api, errorMessage, get, post } from '../api/client';
import type { AreaInfo, UserInfo } from '../api/types';
import { icon } from '../components/icons';
import { dialog, filterSelect, iconButton, pageStyles, tableStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

/** Pessoas em tabela, com busca e filtro por área; o cadastro abre numa janela e as áreas são definidas na tela de Áreas. */
@customElement('people-page')
export class PeoplePage extends LitElement {
  static override styles = [pageStyles, tableStyles];

  @state() private areas: AreaInfo[] = [];
  @state() private users: UserInfo[] = [];
  @state() private q = '';
  @state() private areaFilter = '';
  @state() private adding: { email: string; name: string } | null = null;
  @state() private saving = false;
  @state() private error = '';
  @state() private dialogError = '';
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

  private setRole(u: UserInfo, role: string): void {
    void (async () => {
      try {
        await api('PATCH', `/api/v1/users/${u.id}`, { role });
        await this.load();
      } catch (e) {
        this.error = errorMessage(e);
      }
    })();
  }

  private async submit(): Promise<void> {
    const d = this.adding;
    if (!d || d.name.trim() === '' || d.email.trim() === '') return;
    this.saving = true;
    try {
      await post('/api/v1/users', { email: d.email.trim(), name: d.name.trim() });
      this.adding = null;
      this.dialogError = '';
      await this.load();
    } catch (e) {
      this.dialogError = errorMessage(e);
    } finally {
      this.saving = false;
    }
  }

  private visible(): UserInfo[] {
    const q = this.q.trim().toLowerCase();
    return this.users.filter(
      (u) =>
        (!this.areaFilter || u.areaIds.includes(this.areaFilter)) &&
        (!q || `${u.name} ${u.email}`.toLowerCase().includes(q)),
    );
  }

  private openAdd(): void {
    this.dialogError = '';
    this.adding = { email: '', name: '' };
  }

  private renderDialog(d: { email: string; name: string }) {
    const ready = d.name.trim() !== '' && d.email.trim() !== '';
    return dialog(
      t('people.add'),
      html`
        <p class="hint">${t('people.add_hint')}</p>
        ${textField(t('people.name'), d.name, (v) => (this.adding = { ...d, name: v }), { required: true })}
        ${textField(t('people.email'), d.email, (v) => (this.adding = { ...d, email: v }), { type: 'email', required: true })}
        ${this.dialogError ? html`<p class="error" role="alert">${this.dialogError}</p>` : nothing}
      `,
      html`
        <md-text-button @click=${() => (this.adding = null)}>${t('common.cancel')}</md-text-button>
        <md-filled-button ?disabled=${!ready || this.saving} @click=${() => void this.submit()}
          >${t('users.add')}</md-filled-button
        >
      `,
      () => (this.adding = null),
    );
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    const rows = this.visible();
    const areaName = (id: string) => this.areas.find((a) => a.id === id)?.name ?? id;
    return html`
      <div class="page-head">
        <h1>${t('people.title')}</h1>
        <md-filled-button @click=${() => this.openAdd()}
          ><span slot="icon">${icon('add', 18)}</span>${t('people.add')}</md-filled-button
        >
      </div>
      <p class="hint">${t('users.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="filters">
        <input
          class="filter search"
          type="search"
          aria-label=${t('people.search')}
          placeholder=${t('people.search')}
          .value=${this.q}
          @input=${(e: Event) => (this.q = (e.target as HTMLInputElement).value)}
        />
        ${filterSelect(t('people.filter_area'), this.areaFilter, [['', t('people.all_areas')], ...this.areas.map((a) => [a.id, a.name] as [string, string])], (v) => (this.areaFilter = v))}
        <span class="count muted" role="status"
          >${t('people.count', { n: rows.length, total: this.users.length })}</span
        >
      </div>
      ${
        rows.length === 0
          ? html`<p class="muted">${this.users.length === 0 ? t('people.empty') : t('people.no_match')}</p>`
          : html`<div class="wrap">
              <table>
                <thead>
                  <tr>
                    <th scope="col">${t('people.name')}</th>
                    <th scope="col">${t('people.email')}</th>
                    <th scope="col">${t('people.role')}</th>
                    <th scope="col">${t('people.areas')}</th>
                    <th scope="col" class="actions"><span class="sr">${t('people.actions')}</span></th>
                  </tr>
                </thead>
                <tbody>
                  ${rows.map(
                    (u) => html`<tr>
                      <td>
                        ${u.name || html`<span class="muted">—</span>`}
                        ${u.lastLoginAt ? nothing : html` <span class="chip idle">${t('users.never_logged')}</span>`}
                      </td>
                      <td class="muted">${u.email}</td>
                      <td>
                        <span class="chip ${u.role === 'admin' ? '' : 'idle'}">${t(`role.${u.role}`)}</span>
                      </td>
                      <td>
                        ${
                          u.areaIds.length === 0
                            ? html`<span class="muted">${t('people.no_areas')}</span>`
                            : html`<div class="chips">
                                ${u.areaIds.map((id) => html`<span class="chip">${areaName(id)}</span>`)}
                              </div>`
                        }
                      </td>
                      <td class="actions">
                        ${
                          u.role === 'admin'
                            ? iconButton('person', t('users.make_user'), () => this.setRole(u, 'user'))
                            : iconButton('shield', t('users.make_admin'), () => this.setRole(u, 'admin'))
                        }
                      </td>
                    </tr>`,
                  )}
                </tbody>
              </table>
            </div>`
      }
      ${this.adding ? this.renderDialog(this.adding) : nothing}
    `;
  }
}

registerRoute({ pattern: '/admin/people', tag: 'people-page', adminOnly: true });
