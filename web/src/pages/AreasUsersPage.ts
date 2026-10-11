import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { api, del, errorMessage, get, post, put } from '../api/client';
import type { AreaInfo, UserInfo } from '../api/types';
import { pageStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

@customElement('areas-users-page')
export class AreasUsersPage extends LitElement {
  static override styles = pageStyles;

  @state() private areas: AreaInfo[] = [];
  @state() private users: UserInfo[] = [];
  @state() private newArea = '';
  @state() private newEmail = '';
  @state() private newName = '';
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

  private toggle(u: UserInfo, areaId: string, on: boolean): void {
    void this.run(() =>
      on
        ? put(`/api/v1/areas/${areaId}/members/${u.id}`)
        : del(`/api/v1/areas/${areaId}/members/${u.id}`),
    );
  }

  private setRole(u: UserInfo, role: string): void {
    void this.run(() => api('PATCH', `/api/v1/users/${u.id}`, { role }));
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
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
      <h2>${t('users.title')}</h2>
      <p class="hint">${t('users.hint')}</p>
      <div class="toolbar">
        ${textField(t('users.add_email'), this.newEmail, (v) => (this.newEmail = v), { type: 'email' })}
        ${textField(t('users.add_name'), this.newName, (v) => (this.newName = v))}
        <md-filled-button
          ?disabled=${this.newEmail.trim() === ''}
          @click=${() => {
            const body = { email: this.newEmail, name: this.newName };
            void this.run(async () => {
              await post('/api/v1/users', body);
              this.newEmail = '';
              this.newName = '';
            });
          }}
          >${t('users.add')}</md-filled-button
        >
      </div>
      ${this.users.map(
        (u) => html`
          <div class="card">
            <header>
              <h2 class="grow">${u.name || u.email}</h2>
              <span class="muted">${u.email}</span>
              <span class="chip ${u.role === 'admin' ? '' : 'muted'}">${t(`role.${u.role}`)}</span>
              ${u.lastLoginAt ? nothing : html`<span class="chip muted">${t('users.never_logged')}</span>`}
              <md-text-button @click=${() => this.setRole(u, u.role === 'admin' ? 'user' : 'admin')}
                >${u.role === 'admin' ? t('users.make_user') : t('users.make_admin')}</md-text-button
              >
            </header>
            ${this.areas.length === 0 ? html`<span class="muted">${t('users.no_areas_yet')}</span>` : nothing}
            <div class="row">
              ${this.areas.map(
                (a) =>
                  html`<label class="check"
                    ><md-checkbox
                      ?checked=${u.areaIds.includes(a.id)}
                      @change=${(e: Event) => this.toggle(u, a.id, (e.target as HTMLInputElement).checked)}
                    ></md-checkbox
                    >${a.name}</label
                  >`,
              )}
            </div>
          </div>
        `,
      )}
    `;
  }
}

registerRoute({ pattern: '/admin/areas', tag: 'areas-users-page', adminOnly: true });
