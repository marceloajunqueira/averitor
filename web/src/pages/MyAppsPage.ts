import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import type { MyApp } from '../api/types';
import { activityBar, pageStyles } from '../components/ui';
import { workspaceStateLabel } from '../components/workspace-state';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';

/** Tela do user: só lista os ambientes com o estado e permite abri-los. */
@customElement('my-apps-page')
export class MyAppsPage extends LitElement {
  static override styles = pageStyles;

  @state() private apps: MyApp[] = [];
  @state() private error = '';
  @state() private loading = true;
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => void this.load(), 5000);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      this.apps = await get<MyApp[]>('/api/v1/my/apps');
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    return html`
      <h1>${t('my_apps.title')}</h1>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.apps.length === 0 ? html`<p class="muted">${t('my_apps.empty')}</p>` : nothing}
      ${this.apps.map((a) => this.renderApp(a))}
    `;
  }

  private renderApp(a: MyApp) {
    const busy = Boolean(a.inUseBy);
    const notReady = a.state === 'preparing';
    return html`
      <div class="card">
        <header>
          <h2 class="grow">${a.name}</h2>
          <span class="chip">${a.areaName}</span>
          <span class="chip">${workspaceStateLabel(a.state, a.activity)}</span>
        </header>
        ${a.activity ? activityBar(workspaceStateLabel(a.state, a.activity)) : nothing}
        ${a.inUseBy ? html`<span class="chip warn">${t('my_apps.in_use_by', { name: a.inUseBy })}</span>` : nothing}
        ${a.publicUrl ? html`<a href=${a.publicUrl} target="_blank" rel="noopener noreferrer">${a.publicUrl}</a>` : nothing}
        ${
          a.lastPublicationStatus
            ? html`<span class="muted"
                >${t('apps.last_publication')}: ${t(`publication.${a.lastPublicationStatus}`)}</span
              >`
            : nothing
        }
        ${
          a.publicationState && a.publicationState !== 'none'
            ? html`<span
                class="chip ${a.publicationState === 'live' ? 'ok' : a.publicationState === 'failed' ? 'bad' : 'busy'}"
                >${t('my_apps.publication_state', { state: t(`publication.state.${a.publicationState}`) })}</span
              >`
            : nothing
        }
        <div class="toolbar">
          <md-filled-button ?disabled=${busy || notReady} @click=${() => navigate(`/open/${a.id}`)}
            >${t('my_apps.open')}</md-filled-button
          >
          ${
            a.canTerminal
              ? html`<md-outlined-button
                  ?disabled=${notReady}
                  @click=${() => navigate(`/terminal/${a.id}`)}
                  >${t('apps.terminal')}</md-outlined-button
                >`
              : nothing
          }
          ${
            a.canManagePublication && a.publicUrl
              ? html`<md-outlined-button @click=${() => navigate(`/apps/${a.id}/publication`)}
                  >${t('my_apps.publication')}</md-outlined-button
                >`
              : nothing
          }
          ${notReady ? html`<span class="muted">${t('my_apps.preparing')}</span>` : nothing}
        </div>
      </div>
    `;
  }
}

registerRoute({ pattern: '/my', tag: 'my-apps-page' });
