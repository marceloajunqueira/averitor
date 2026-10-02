import { LitElement, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import { pageStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';

interface AuditEvent {
  id: string;
  ts: string;
  actorEmail?: string;
  action: string;
  targetType?: string;
  targetId?: string;
  details?: Record<string, unknown>;
}

/** Trilha de auditoria: quem fez o quê e quando (sem segredos). */
@customElement('audit-page')
export class AuditPage extends LitElement {
  static override styles = pageStyles;

  @state() private events: AuditEvent[] = [];
  @state() private action = '';
  @state() private actor = '';
  @state() private error = '';
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    const q = new URLSearchParams();
    if (this.action.trim()) q.set('action', this.action.trim());
    if (this.actor.trim()) q.set('actor', this.actor.trim());
    try {
      this.events = await get<AuditEvent[]>(`/api/v1/audit?${q.toString()}`);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private label(action: string): string {
    const key = `audit.action.${action}`;
    const text = t(key);
    return text === key ? action : text;
  }

  private summary(d?: Record<string, unknown>): string {
    if (!d) return '';
    return Object.entries(d)
      .map(([k, v]) => `${k}: ${typeof v === 'object' ? JSON.stringify(v) : String(v)}`)
      .join(' · ');
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    return html`
      <h1>${t('audit.title')}</h1>
      <p class="hint">${t('audit.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="toolbar">
        ${textField(t('audit.filter_action'), this.action, (v) => (this.action = v), { supporting: t('audit.filter_action_hint') })}
        ${textField(t('audit.filter_actor'), this.actor, (v) => (this.actor = v))}
        <md-filled-button @click=${() => void this.load()}>${t('audit.search')}</md-filled-button>
      </div>
      ${this.events.length === 0 ? html`<p class="muted">${t('audit.empty')}</p>` : nothing}
      ${this.events.map(
        (e) => html`
          <div class="card">
            <header>
              <h2 class="grow">${this.label(e.action)}</h2>
              <span class="muted">${new Date(e.ts).toLocaleString()}</span>
            </header>
            <span class="muted"
              >${e.actorEmail ? t('audit.by', { who: e.actorEmail }) : t('audit.by_system')}</span
            >
            ${e.details ? html`<span class="muted">${this.summary(e.details)}</span>` : nothing}
          </div>
        `,
      )}
    `;
  }
}

registerRoute({ pattern: '/admin/audit', tag: 'audit-page', adminOnly: true });
