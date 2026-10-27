import { LitElement, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import { hostsApi, type HostView, type TenantHostRules } from '../api/hosts';
import { t } from '../i18n';
import { pageStyles, tableStyles } from './ui';

/** Servidores que um tenant pode usar e os reservados a ele (spec 005, FR-009); vale só para ambientes novos. */
@customElement('tenant-hosts-rules')
export class TenantHostsRules extends LitElement {
  static override styles = [pageStyles, tableStyles];

  @property() tenantId = '';
  @state() private hosts: HostView[] = [];
  @state() private rules: TenantHostRules | null = null;
  @state() private allow = new Set<string>();
  @state() private exclusive = new Set<string>();
  @state() private error = '';
  @state() private saved = false;
  @state() private busy = false;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      const [h, r] = await Promise.all([hostsApi.list(), hostsApi.rules(this.tenantId)]);
      this.hosts = (h.hosts ?? []).filter((x) => x.state !== 'lost');
      this.apply(r);
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private apply(r: TenantHostRules): void {
    this.rules = { ...r, allow: r.allow ?? [], exclusive: r.exclusive ?? [], outside: r.outside ?? [] };
    this.allow = new Set(this.rules.allow);
    this.exclusive = new Set(this.rules.exclusive);
  }

  private toggle(set: Set<string>, id: string, on: boolean): Set<string> {
    const next = new Set(set);
    if (on) next.add(id);
    else next.delete(id);
    this.saved = false;
    return next;
  }

  private async save(): Promise<void> {
    this.busy = true;
    try {
      this.apply(await hostsApi.saveRules(this.tenantId, { allow: [...this.allow], exclusive: [...this.exclusive] }));
      this.error = '';
      this.saved = true;
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private name(id: string): string {
    const h = this.hosts.find((x) => x.id === id);
    return h ? (h.kind === 'local' ? t('hosts.local') : h.name) : id;
  }

  override render() {
    if (this.hosts.length < 2 && !this.rules?.allow.length && !this.rules?.exclusive.length) return nothing;
    const outside = this.rules?.outside ?? [];
    return html`
      <div class="card">
        <h2>${t('hosts.rules.title')}</h2>
        <p class="hint">${t('hosts.rules.hint')}</p>
        ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
        <div class="wrap">
          <table>
            <caption class="sr">
              ${t('hosts.rules.title')}
            </caption>
            <thead>
              <tr>
                <th scope="col">${t('hosts.col.name')}</th>
                <th scope="col">${t('hosts.rules.allow')}</th>
                <th scope="col">${t('hosts.rules.exclusive')}</th>
              </tr>
            </thead>
            <tbody>
              ${this.hosts.map(
                (h) => html`<tr>
                  <td>${h.kind === 'local' ? t('hosts.local') : h.name}</td>
                  <td>
                    <input
                      type="checkbox"
                      aria-label=${`${t('hosts.rules.allow')}: ${this.name(h.id)}`}
                      .checked=${this.allow.has(h.id)}
                      @change=${(e: Event) => (this.allow = this.toggle(this.allow, h.id, (e.target as HTMLInputElement).checked))}
                    />
                  </td>
                  <td>
                    <input
                      type="checkbox"
                      aria-label=${`${t('hosts.rules.exclusive')}: ${this.name(h.id)}`}
                      .checked=${this.exclusive.has(h.id)}
                      @change=${(e: Event) => (this.exclusive = this.toggle(this.exclusive, h.id, (e.target as HTMLInputElement).checked))}
                    />
                  </td>
                </tr>`,
              )}
            </tbody>
          </table>
        </div>
        ${outside.length
          ? html`<p class="warning" role="status">${t('hosts.rules.outside', { n: outside.length })}</p>`
          : nothing}
        <div class="toolbar">
          <md-filled-button ?disabled=${this.busy} @click=${() => void this.save()}>${t('common.save')}</md-filled-button>
          ${this.saved ? html`<span class="ok" role="status">${t('hosts.rules.saved')}</span>` : nothing}
        </div>
      </div>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'tenant-hosts-rules': TenantHostsRules;
  }
}
