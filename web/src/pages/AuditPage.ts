import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage, get } from '../api/client';
import { withBase } from '../base';
import { icon } from '../components/icons';
import { iconButton, filterSelect, pageStyles } from '../components/ui';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';

interface AuditEvent {
  id: string;
  ts: string;
  actorEmail?: string;
  action: string;
  targetType?: string;
  targetId?: string;
  targetName?: string;
  details?: Record<string, unknown>;
}

type SortKey = 'ts' | 'action' | 'actor' | 'target';

/** Trilha de auditoria em tabela: quem fez o quê e quando (sem segredos), com filtros e ordenação por coluna. */
@customElement('audit-page')
export class AuditPage extends LitElement {
  static override styles = [
    pageStyles,
    css`
      .wrap {
        overflow-x: auto;
        border-radius: 12px;
        background: var(--md-sys-color-surface-container-high);
      }
      table {
        width: 100%;
        border-collapse: collapse;
        font-size: 0.85rem;
      }
      th,
      td {
        padding: 8px 12px;
        text-align: left;
        vertical-align: top;
        border-bottom: 1px solid var(--md-sys-color-outline-variant);
      }
      tbody tr:last-child td {
        border-bottom: 0;
      }
      tbody tr:hover {
        background: color-mix(in srgb, var(--md-sys-color-on-surface) 5%, transparent);
      }
      th {
        position: sticky;
        top: 0;
        background: var(--md-sys-color-surface-container-highest);
        font-weight: 500;
        white-space: nowrap;
      }
      th button {
        display: inline-flex;
        align-items: center;
        gap: 4px;
        padding: 0;
        border: 0;
        background: none;
        color: inherit;
        font: inherit;
        cursor: pointer;
      }
      th button:focus-visible {
        outline: 2px solid var(--md-sys-color-primary);
        outline-offset: 2px;
      }
      td.when {
        white-space: nowrap;
      }
      td.details {
        color: var(--md-sys-color-on-surface-variant);
        max-width: 420px;
        overflow-wrap: anywhere;
      }
      input.filter {
        min-width: 200px;
      }
    `,
  ];

  @state() private events: AuditEvent[] = [];
  @state() private action = '';
  @state() private actor = '';
  @state() private q = '';
  @state() private sortKey: SortKey = 'ts';
  @state() private sortDir: 'asc' | 'desc' = 'desc';
  @state() private error = '';
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const app = new URLSearchParams(location.search).get('app');
      this.events = await get<AuditEvent[]>(
        `/api/v1/audit?limit=500${app ? `&app=${encodeURIComponent(app)}` : ''}`,
      );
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

  /** Detalhes legíveis dos envios ao repositório e do resultado das publicações; os demais eventos mostram chave e valor. */
  private details(e: AuditEvent) {
    const d = e.details ?? {};
    if (e.action === 'repo.push') {
      const pusher = String(d.pusherUser ?? d.pusher ?? '');
      return html`<span class="chip">${t('audit.branch', { branch: String(d.branch ?? '') })}</span>
        <span class="mono">${String(d.sha ?? '')}</span> ${String(d.message ?? '')}
        <span class="muted">${pusher}</span>
        ${d.outsideCraftero ? html`<span class="chip warn">${t('audit.out_of_craftero')}</span>` : nothing}
        ${d.origin === 'external' ? html`<span class="chip warn">${t('audit.out_of_editor')}</span>` : nothing}`;
    }
    if (e.action === 'publication.finished') {
      const result = String(d.result ?? '');
      return html`<span class="chip ${result === 'success' ? 'ok' : 'bad'}"
          >${t(`audit.result.${result}`)}</span
        >
        ${d.failedStage ? html`<span class="muted">${t(`publication.stage.${String(d.failedStage)}`)}</span>` : nothing}
        ${
          e.targetId
            ? html`<a
                href=${withBase(`/apps/${e.targetId}/publication`)}
                @click=${(ev: Event) => {
                  ev.preventDefault();
                  navigate(`/apps/${e.targetId}/publication`);
                }}
                >${t('audit.view_publication')}</a
              >`
            : nothing
        }`;
    }
    return this.summary(e.details);
  }

  private target(e: AuditEvent): string {
    if (!e.targetType) return '';
    const key = `audit.target.${e.targetType}`;
    const label = t(key) === key ? e.targetType : t(key);
    const name = e.targetName ?? (e.targetId ? e.targetId.slice(0, 8) : '');
    return name ? `${label}: ${name}` : label;
  }

  private sortValue(e: AuditEvent, key: SortKey): string {
    switch (key) {
      case 'ts':
        return e.ts;
      case 'action':
        return this.label(e.action);
      case 'actor':
        return e.actorEmail ?? '';
      default:
        return this.target(e);
    }
  }

  private visible(): AuditEvent[] {
    const q = this.q.trim().toLowerCase();
    const list = this.events.filter(
      (e) =>
        (!this.action || e.action === this.action) &&
        (!this.actor || (e.actorEmail ?? '') === this.actor) &&
        (!q ||
          [this.label(e.action), e.actorEmail ?? '', this.target(e), this.summary(e.details)]
            .join(' ')
            .toLowerCase()
            .includes(q)),
    );
    const dir = this.sortDir === 'asc' ? 1 : -1;
    return list.sort(
      (a, b) =>
        dir *
        this.sortValue(a, this.sortKey).localeCompare(this.sortValue(b, this.sortKey), undefined, {
          numeric: true,
        }),
    );
  }

  private sortBy(key: SortKey): void {
    if (this.sortKey === key) this.sortDir = this.sortDir === 'asc' ? 'desc' : 'asc';
    else {
      this.sortKey = key;
      this.sortDir = key === 'ts' ? 'desc' : 'asc';
    }
  }

  private head(key: SortKey, label: string) {
    const on = this.sortKey === key;
    const aria = on ? (this.sortDir === 'asc' ? 'ascending' : 'descending') : 'none';
    return html`<th scope="col" aria-sort=${aria}>
      <button @click=${() => this.sortBy(key)} aria-label=${t('audit.sort_by', { col: label })}>
        ${label}${on ? icon(this.sortDir === 'asc' ? 'up' : 'down', 14) : nothing}
      </button>
    </th>`;
  }

  private clear(): void {
    this.action = '';
    this.actor = '';
    this.q = '';
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    const actions = [...new Set(this.events.map((e) => e.action))]
      .map((a) => [a, this.label(a)] as [string, string])
      .sort((a, b) => a[1].localeCompare(b[1]));
    const actors = [...new Set(this.events.map((e) => e.actorEmail ?? '').filter(Boolean))].sort();
    const rows = this.visible();
    const filtered = this.action !== '' || this.actor !== '' || this.q.trim() !== '';
    return html`
      <div class="page-head">
        <h1>${t('audit.title')}</h1>
        ${iconButton('sync', t('audit.refresh'), () => void this.load())}
      </div>
      <p class="hint">${t('audit.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <div class="filters">
        <input
          class="filter"
          type="search"
          aria-label=${t('audit.filter_search')}
          placeholder=${t('audit.filter_search')}
          .value=${this.q}
          @input=${(e: Event) => (this.q = (e.target as HTMLInputElement).value)}
        />
        ${filterSelect(t('audit.filter_action'), this.action, [['', t('audit.all_actions')], ...actions], (v) => (this.action = v))}
        ${filterSelect(t('audit.filter_actor'), this.actor, [['', t('audit.all_actors')], ...actors.map((a) => [a, a] as [string, string])], (v) => (this.actor = v))}
        ${filtered ? html`<md-text-button @click=${() => this.clear()}>${t('audit.clear')}</md-text-button>` : nothing}
        <span class="count muted" role="status"
          >${t('audit.count', { n: rows.length, total: this.events.length })}</span
        >
      </div>
      ${
        rows.length === 0
          ? html`<p class="muted">${t('audit.empty')}</p>`
          : html`<div class="wrap">
              <table>
                <thead>
                  <tr>
                    ${this.head('ts', t('audit.col.time'))}${this.head('action', t('audit.col.action'))}${this.head('actor', t('audit.col.actor'))}${this.head('target', t('audit.col.target'))}
                    <th scope="col">${t('audit.col.details')}</th>
                  </tr>
                </thead>
                <tbody>
                  ${rows.map(
                    (e) =>
                      html`<tr>
                        <td class="when">${new Date(e.ts).toLocaleString()}</td>
                        <td>${this.label(e.action)}</td>
                        <td>${e.actorEmail ?? t('audit.by_system')}</td>
                        <td>${this.target(e)}</td>
                        <td class="details">${this.details(e)}</td>
                      </tr>`,
                  )}
                </tbody>
              </table>
            </div>`
      }
    `;
  }
}

registerRoute({ pattern: '/admin/audit', tag: 'audit-page', adminOnly: true });
