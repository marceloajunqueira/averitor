import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import type { MyApp } from '../api/types';
import { icon } from '../components/icons';
import { activityBar, iconButton, pageStyles } from '../components/ui';
import { workspaceStateLabel, workspaceStateTone } from '../components/workspace-state';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';
import { withBase } from '../base';

/** Apps do user: mesmo visual da lista do admin, só com o que ele pode fazer (abrir, terminal e publicação). */
@customElement('my-apps-page')
export class MyAppsPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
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
      .app md-linear-progress {
        margin: 2px 0 4px;
      }
    `,
  ];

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

  private host(url: string): string {
    try {
      return new URL(url).host;
    } catch {
      return url;
    }
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    const areas = [...new Set(this.apps.map((a) => a.areaName))];
    return html`
      <div class="page-head">
        <h1>${t('apps.title')}</h1>
        <span class="count muted" role="status">${t('apps.count', { n: this.apps.length })}</span>
      </div>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.apps.length === 0 ? html`<p class="muted">${t('my_apps.empty')}</p>` : nothing}
      ${areas.map((area) => this.renderArea(area))}
    `;
  }

  private renderArea(area: string) {
    const inArea = this.apps.filter((a) => a.areaName === area);
    return html`
      <div class="group-head">
        ${icon('person', 18)}
        <h2>${area}</h2>
        <span class="count muted">${inArea.length}</span>
      </div>
      ${inArea.map((a) => this.renderApp(a))}
    `;
  }

  private renderApp(a: MyApp) {
    const notReady = a.state === 'preparing';
    const busy = Boolean(a.inUseBy);
    const label = workspaceStateLabel(a.state, a.activity);
    const tone = workspaceStateTone(a.state, a.activity);
    const pub = a.lastPublicationStatus;
    return html`
      <div class="app">
        <div class="line">
          <span class="appico">${icon('code', 18)}</span>
          <div class="main">
            <div class="title">
              <strong>${a.name}</strong>
              <span class="chip ${tone}">${label}</span>
              ${a.visibility === 'public' ? html`<span class="chip warn">${t('apps.badge_public')}</span>` : nothing}
              ${
                a.publicationState && a.publicationState !== 'none'
                  ? html`<span
                      class="chip ${a.publicationState === 'live' ? 'ok' : a.publicationState === 'failed' ? 'bad' : 'busy'}"
                      >${t('my_apps.publication_state', { state: t(`publication.state.${a.publicationState}`) })}</span
                    >`
                  : nothing
              }
            </div>
            <div class="sub">
              ${a.inUseBy ? html`<span class="m user">${icon('person', 14)}${t('my_apps.in_use_by', { name: a.inUseBy })}</span>` : nothing}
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
              ${notReady ? html`<span class="m">${t('my_apps.preparing')}</span>` : nothing}
            </div>
          </div>
          <div class="actions">
            ${iconButton('code', t('apps.open'), () => navigate(`/open/${a.id}`), { caption: t('apps.open'), disabled: busy || notReady })}
            ${
              a.canTerminal
                ? iconButton('terminal', t('apps.terminal'), () => navigate(`/terminal/${a.id}`), {
                    caption: t('apps.terminal'),
                    disabled: notReady,
                  })
                : nothing
            }
            ${
              a.state === 'running' && !busy
                ? iconButton('preview', t('chat.view_app'), () => window.open(withBase(`/preview/${a.id}`), '_blank', 'noopener,noreferrer'), { caption: t('chat.view_app') })
                : nothing
            }
            ${
              a.canManagePublication && a.publicUrl
                ? iconButton('shield', t('apps.publication'), () => navigate(`/apps/${a.id}/publication`), {
                    caption: t('apps.publication'),
                  })
                : nothing
            }
          </div>
        </div>
        ${a.activity ? activityBar(label) : nothing}
      </div>
    `;
  }
}

registerRoute({ pattern: '/my', tag: 'my-apps-page' });
