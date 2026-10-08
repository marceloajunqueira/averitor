import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { api, del, errorMessage, get, put } from '../api/client';
import type { AccessView, Settings } from '../api/types';
import { icon } from './icons';
import { pageStyles, textField } from './ui';
import { t } from '../i18n';

/** Acesso ao app publicado (só admin): visibilidade e pessoas liberadas por e-mail. */
@customElement('access-panel')
export class AccessPanel extends LitElement {
  static override styles = [
    pageStyles,
    css`
      ul.grants {
        list-style: none;
        padding: 0;
        margin: 8px 0;
        display: grid;
        gap: 4px;
      }
      ul.grants li {
        display: flex;
        align-items: center;
        gap: 8px;
      }
    `,
  ];

  @property() appId = '';

  @state() private view: AccessView | null = null;
  @state() private revocationMinutes = 5;
  @state() private email = '';
  @state() private askPublic = false;
  @state() private confirmed = false;
  @state() private error = '';
  @state() private busy = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private get base(): string {
    return `/api/v1/apps/${this.appId}/publication/access`;
  }

  private async load(): Promise<void> {
    try {
      this.view = await get<AccessView>(this.base);
      const s = await get<Settings>('/api/v1/settings');
      this.revocationMinutes = s.revocationMinutes || 5;
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async run(fn: () => Promise<unknown>): Promise<boolean> {
    this.busy = true;
    try {
      await fn();
      this.error = '';
      await this.load();
      this.dispatchEvent(new CustomEvent('changed', { bubbles: true, composed: true }));
      return true;
    } catch (e) {
      this.error = errorMessage(e);
      return false;
    } finally {
      this.busy = false;
    }
  }

  private async setVisibility(visibility: 'protected' | 'public'): Promise<void> {
    const ok = await this.run(() =>
      api(
        'PUT',
        this.base,
        visibility === 'public' ? { visibility, confirm: true } : { visibility },
      ),
    );
    if (ok) {
      this.askPublic = false;
      this.confirmed = false;
    }
  }

  private async grant(): Promise<void> {
    const email = this.email.trim();
    if (!email) return;
    if (await this.run(() => put(`${this.base}/grants`, { email }))) this.email = '';
  }

  override render() {
    const v = this.view;
    if (!v)
      return html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('publication.loading')}</p>`}`;
    return html`
      <h2>${t('access.title')}</h2>
      ${v.external ? html`<p class="muted">${t('access.external')}</p>` : nothing}
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${v.external ? nothing : this.renderBody(v)}
    `;
  }

  private renderBody(v: AccessView) {
    return html`
      ${v.loginConfigured ? nothing : html`<p class="warning" role="alert">${t('access.login_not_configured')}</p>`}
      ${this.renderVisibility(v)} ${v.visibility === 'protected' ? this.renderGrants(v) : nothing}
    `;
  }

  private renderVisibility(v: AccessView) {
    if (v.visibility === 'unmanaged')
      return html`<div class="form">
        <p class="muted">${t('access.unmanaged')}</p>
        <div class="toolbar">
          <md-filled-button
            ?disabled=${this.busy}
            @click=${() => void this.setVisibility('protected')}
            >${t('access.make_managed')}</md-filled-button
          >
        </div>
      </div>`;
    if (v.visibility === 'public')
      return html`<div class="form">
        <div><span class="chip warn">${t('access.badge_public')}</span></div>
        <p class="warning" role="alert">${t('access.public_warning')}</p>
        <div class="toolbar">
          <md-filled-button
            ?disabled=${this.busy}
            @click=${() => void this.setVisibility('protected')}
            >${t('access.make_protected')}</md-filled-button
          >
        </div>
      </div>`;
    return html`<div class="form">
      <div><span class="chip ok">${t('publication.visibility.protected')}</span></div>
      <p class="muted">${t('access.protected_hint')}</p>
      ${
        this.askPublic
          ? html`<div class="warning" role="alertdialog" aria-label=${t('access.public')}>
              <p>${t('access.public_warning')}</p>
              <label class="check"
                ><md-checkbox
                  ?checked=${this.confirmed}
                  @change=${(e: Event) => (this.confirmed = (e.target as HTMLInputElement).checked)}
                ></md-checkbox
                >${t('access.public_confirm')}</label
              >
              <div class="toolbar">
                <md-filled-button
                  ?disabled=${this.busy || !this.confirmed}
                  @click=${() => void this.setVisibility('public')}
                  >${t('access.public')}</md-filled-button
                >
                <md-text-button
                  @click=${() => {
                    this.askPublic = false;
                    this.confirmed = false;
                  }}
                  >${t('common.cancel')}</md-text-button
                >
              </div>
            </div>`
          : html`<div class="toolbar">
              <md-outlined-button @click=${() => (this.askPublic = true)}
                >${t('access.public')}</md-outlined-button
              >
            </div>`
      }
    </div>`;
  }

  private renderGrants(v: AccessView) {
    return html`
      <h2>${t('access.grants')}</h2>
      <p class="muted">${t('access.members', { n: v.members })}</p>
      ${
        v.grants.length === 0
          ? html`<p class="muted">${t('access.grants_empty')}</p>`
          : html`<ul class="grants">
              ${v.grants.map(
                (g) =>
                  html`<li>
                    <span>${g.email}</span>
                    ${g.grantedBy ? html`<span class="muted">${t('access.granted_by', { name: g.grantedBy })}</span>` : nothing}
                    <button
                      class="ibtn danger"
                      aria-label=${t('access.grant_remove', { email: g.email })}
                      title=${t('access.grant_remove', { email: g.email })}
                      ?disabled=${this.busy}
                      @click=${() => void this.run(() => del(`${this.base}/grants/${encodeURIComponent(g.email)}`))}
                    >
                      ${icon('trash', 18)}
                    </button>
                  </li>`,
              )}
            </ul>`
      }
      <div class="toolbar">
        ${textField(t('access.grant_email'), this.email, (val) => (this.email = val), { type: 'email' })}
        <md-filled-button
          ?disabled=${this.busy || this.email.trim() === ''}
          @click=${() => void this.grant()}
          >${t('access.grant_add')}</md-filled-button
        >
      </div>
      <p class="muted">${t('access.revocation_note', { minutes: this.revocationMinutes })}</p>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'access-panel': AccessPanel;
  }
}
