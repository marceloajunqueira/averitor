import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get, post } from '../api/client';
import type { AlertItem } from '../api/types';
import { pageStyles } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

/** Painel de alertas do admin: único canal de aviso da v1. */
@customElement('alerts-page')
export class AlertsPage extends LitElement {
  static override styles = pageStyles;

  @state() private items: AlertItem[] = [];
  @state() private error = '';
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const res = await get<{ alerts: AlertItem[]; unread: number }>('/api/v1/alerts');
      this.items = res.alerts;
      this.error = '';
      window.dispatchEvent(new CustomEvent('averitor:alerts', { detail: res.unread }));
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private async read(a: AlertItem): Promise<void> {
    try {
      await post(`/api/v1/alerts/${a.id}/read`);
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  /** Texto do alerta; a etapa da publicação e o motivo do login dos apps vêm traduzidos do catálogo. */
  private alertText(a: AlertItem): string {
    const params = { ...(a.params ?? {}) };
    if (a.messageKey === 'alert.publication_failed' && params.stage) {
      params.stage = t(`publication.stage.${params.stage}`);
      return t('alert.publication_failed_stage', params);
    }
    if (a.messageKey === 'alert.app_login_unavailable' && params.reason)
      return `${t(a.messageKey)} ${t(`alert.app_login_reason.${params.reason}`)}`;
    if (a.messageKey === 'alert.agent_incompatible' && params.reason)
      return `${t(a.messageKey, params)} ${t(`alert.agent_incompatible_reason.${params.reason}`)}`;
    if (a.messageKey.startsWith('alert.tenant_limit_') && params.limit) params.limit = t(`quota.limit.${params.limit}`);
    return t(a.messageKey, params);
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    return html`
      <h1>${t('alerts.title')}</h1>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.items.length === 0 ? html`<p class="muted">${t('alerts.empty')}</p>` : nothing}
      ${this.items.map(
        (a) => html`
          <div class="card">
            <header>
              <h2 class="grow">${this.alertText(a)}</h2>
              <span class="chip ${a.severity === 'high' ? 'warn' : ''}"
                >${t(`alerts.severity.${a.severity}`)}</span
              >
            </header>
            <span class="muted">${new Date(a.createdAt).toLocaleString()}</span>
            ${a.readAt ? html`<span class="muted">${t('alerts.read')}</span>` : html`<div class="toolbar"><md-outlined-button @click=${() => void this.read(a)}>${t('alerts.mark_read')}</md-outlined-button></div>`}
          </div>
        `,
      )}
    `;
  }
}

registerRoute({ pattern: '/admin/alerts', tag: 'alerts-page', adminOnly: true });
