import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage, get, post } from '../api/client';
import type { AppLog, RunEvent, StepView } from '../api/types';
import { pageStyles } from '../components/ui';
import { stepError, stepIcon } from '../components/steps';
import { workspaceStateLabel } from '../components/workspace-state';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';

const POLL_MS = 2000;

/** Página de depuração de um app: as etapas da criação e o registro detalhado do que o Averitor fez e recebeu. */
@customElement('app-log-page')
export class AppLogPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
      ul.steps {
        list-style: none;
        padding: 0;
        margin: 8px 0 12px;
        display: grid;
        gap: 4px;
      }
      h2 {
        margin-top: 24px;
      }
      .log {
        margin: 0;
        padding: 12px 16px;
        max-height: 60vh;
        overflow: auto;
        border-radius: 12px;
        background: var(--md-sys-color-surface-container-highest);
        font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
        font-size: 0.85rem;
        line-height: 1.5;
      }
      .line {
        display: grid;
        grid-template-columns: max-content 1fr;
        gap: 12px;
      }
      .line .at {
        color: var(--md-sys-color-on-surface-variant);
      }
      .line .msg {
        white-space: pre-wrap;
        overflow-wrap: anywhere;
      }
      .line.debug {
        color: var(--md-sys-color-on-surface-variant);
      }
      .line.warn {
        color: var(--md-sys-color-tertiary);
      }
      .line.error {
        color: var(--md-sys-color-error);
        font-weight: 500;
      }
    `,
  ];

  @property({ attribute: false }) params: Record<string, string> = {};

  @state() private data: AppLog | null = null;
  @state() private error = '';
  @state() private retrying = false;
  @state() private copied = false;
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => {
      const run = this.data?.app.run;
      if (this.data?.app.activity || (run && (run.state === 'pending' || run.state === 'running')))
        void this.load();
    }, POLL_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      this.data = await get<AppLog>(`/api/v1/apps/${this.params.id}/log`);
      this.error = '';
    } catch (e) {
      this.error = e instanceof ApiError && e.status === 404 ? t('log.not_found') : errorMessage(e);
    }
  }

  private async retry(): Promise<void> {
    this.retrying = true;
    try {
      await post(`/api/v1/apps/${this.params.id}/retry`);
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.retrying = false;
    }
  }

  private plainText(): string {
    const d = this.data;
    if (!d) return '';
    return d.events
      .map(
        (ev) => `${ev.at} ${ev.level.toUpperCase()} ${ev.step ? `[${ev.step}] ` : ''}${ev.message}`,
      )
      .join('\n');
  }

  private async copy(): Promise<void> {
    try {
      await navigator.clipboard.writeText(this.plainText());
      this.copied = true;
      window.setTimeout(() => (this.copied = false), 2000);
    } catch {
      this.copied = false;
    }
  }

  override render() {
    const d = this.data;
    if (!d) {
      return html`${
        this.error
          ? html`<p class="error" role="alert">${this.error}</p>
              <md-text-button @click=${() => navigate('/admin/apps')}
                >${t('log.back')}</md-text-button
              >`
          : html`<p class="muted">${t('app.loading')}</p>`
      }`;
    }
    const run = d.app.run;
    return html`
      <div class="toolbar">
        <md-text-button @click=${() => navigate('/admin/apps')}>${t('log.back')}</md-text-button>
      </div>
      <header class="toolbar">
        <h1 class="grow">${t('log.title', { name: d.app.name })}</h1>
        <span class="chip"
          >${workspaceStateLabel(d.app.workspaceState || 'preparing', d.app.activity)}</span
        >
      </header>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${run ? this.renderSteps(run.state, run.steps) : html`<p class="muted">${t('log.no_run')}</p>`}
      <h2>${t('log.events')}</h2>
      <div class="toolbar">
        <md-outlined-button @click=${() => void this.copy()}
          >${this.copied ? t('log.copied') : t('log.copy')}</md-outlined-button
        >
        <md-text-button @click=${() => void this.load()}>${t('log.refresh')}</md-text-button>
      </div>
      ${
        d.events.length === 0
          ? html`<p class="muted">${t('log.no_events')}</p>`
          : html`<div class="log" role="log" tabindex="0" aria-label=${t('log.events')}>
              ${d.events.map((ev) => this.renderEvent(ev))}
            </div>`
      }
    `;
  }

  private renderEvent(ev: RunEvent) {
    const text = `${ev.step ? `[${ev.step}] ` : ''}${ev.message}`;
    return html`<div class="line ${ev.level}">
      <span class="at">${new Date(ev.at).toLocaleTimeString()}</span
      ><span class="msg">${text}</span>
    </div>`;
  }

  private renderSteps(state: string, steps: StepView[]) {
    return html`<div>
      <strong
        >${state === 'failed' ? t('apps.provisioning_failed') : state === 'done' ? t('log.run_done') : t('apps.provisioning')}</strong
      >
      <ul class="steps">
        ${steps.map(
          (s) =>
            html`<li class=${s.state === 'failed' ? 'error' : s.state === 'done' ? 'ok' : 'muted'}>
              ${stepIcon(s)} ${t(`step.${s.name}`)}
              ${
                s.state === 'failed'
                  ? html`<div class="error">${stepError(s)}</div>
                      <div class="muted">
                        ${t('apps.attempts', { n: s.attempts })}${s.detail ? html` · ${s.detail}` : nothing}
                      </div>`
                  : nothing
              }
            </li>`,
        )}
      </ul>
      ${
        state === 'failed'
          ? html`<md-filled-button ?disabled=${this.retrying} @click=${() => void this.retry()}
              >${t('apps.retry')}</md-filled-button
            >`
          : nothing
      }
    </div>`;
  }
}

registerRoute({ pattern: '/admin/apps/:id/log', tag: 'app-log-page', adminOnly: true, areaAdmin: true });
