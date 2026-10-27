import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import { hostsApi, type HostView } from '../api/hosts';
import { cores, size } from '../components/format';
import { quotaCell } from '../components/quota-cell';
import { emptyQuota, parseQuota, quotaFields, type QuotaForm } from '../components/quota-fields';
import { meterStyles } from '../components/meter';
import { pageStyles, tableStyles, textField, dialog, filterSelect, selectField } from '../components/ui';
import { t } from '../i18n';
import { centralApi, tenantStates, type InviteRow, type TenantRow } from './api';

type Sort = 'name' | 'memory' | 'cpu' | 'disk';

/** Lista de tenants da central, com filtros e o cadastro de um tenant novo (nome, endereço, empresa e admins). */
@customElement('central-tenants-page')
export class CentralTenantsPage extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    meterStyles,
    css`
      .invite {
        display: grid;
        gap: 4px;
      }
      code {
        overflow-wrap: anywhere;
        font-size: 0.8rem;
      }
    `,
  ];

  @state() private items: TenantRow[] = [];
  @state() private state = '';
  @state() private q = '';
  @state() private sort: Sort = 'name';
  @state() private loading = true;
  @state() private error = '';
  @state() private creating = false;
  @state() private busy = false;
  @state() private created: InviteRow[] | null = null;
  @state() private servers: HostView[] = [];
  @state() private hostId = '';
  @state() private quota: QuotaForm = emptyQuota();
  @state() private form = { name: '', slug: '', legalName: '', document: '', contact: '', notes: '', admins: '' };

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.items = (await centralApi.tenants(this.state, this.q, this.sort)).items;
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  /** Servidores que aceitam tenants novos; com mais de um o formulário pergunta, com o de mais folga já escolhido. */
  private async loadServers(): Promise<void> {
    try {
      const free = (h: HostView) => h.memory.limit - Math.max(h.memory.used, h.memory.reserved);
      this.servers = ((await hostsApi.list()).hosts ?? []).filter((h) => h.state === 'available').sort((a, b) => free(b) - free(a));
      this.hostId = this.servers.length > 1 ? this.servers[0]!.id : '';
    } catch {
      this.servers = [];
      this.hostId = '';
    }
  }

  private startCreate(): void {
    this.creating = true;
    this.quota = emptyQuota();
    void this.loadServers();
  }

  private open(id: string): void {
    location.hash = `#/tenants/${encodeURIComponent(id)}`;
  }

  private async create(): Promise<void> {
    const f = this.form;
    const parsed = parseQuota(this.quota);
    if ('error' in parsed) {
      this.error = parsed.error;
      return;
    }
    this.busy = true;
    try {
      const admins = f.admins.split(/[\s,;]+/).filter(Boolean);
      const res = await centralApi.createTenant({
        name: f.name,
        slug: f.slug,
        company: { legalName: f.legalName, document: f.document, contact: f.contact, notes: f.notes },
        adminEmails: admins,
        hostId: this.hostId || undefined,
        limits: Object.values(parsed.limits).some((v) => v != null) ? parsed.limits : undefined,
      });
      this.created = res.invites;
      this.creating = false;
      this.error = '';
      void this.load();
    } catch (e) {
      // sem recarregar a lista: nada mudou, e o load() limparia a mensagem que acabou de aparecer
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private renderCreate() {
    const f = this.form;
    const set = (k: keyof typeof f) => (v: string) => (this.form = { ...this.form, [k]: v });
    return dialog(
      t('central.tenants.new'),
      html`${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
        ${textField(t('central.tenants.name'), f.name, set('name'), { required: true })}
        ${textField(t('central.tenants.slug'), f.slug, set('slug'), {
          required: true,
          supporting: t('central.tenants.slug_hint'),
        })}
        ${textField(t('central.tenants.legal_name'), f.legalName, set('legalName'))}
        ${textField(t('central.tenants.document'), f.document, set('document'))}
        ${textField(t('central.tenants.contact'), f.contact, set('contact'))}
        ${textField(t('central.tenants.notes'), f.notes, set('notes'), { rows: 2 })}
        ${textField(t('central.tenants.admins'), f.admins, set('admins'), {
          rows: 2,
          required: true,
          supporting: t('central.tenants.admins_hint'),
        })}
        ${this.servers.length > 1
          ? html`<p class="hint">${t('central.tenants.server_hint')}</p>
              ${selectField(
                t('central.tenants.server'),
                this.hostId,
                this.servers.map((h, i): [string, string] => {
                  const name = h.kind === 'local' ? t('hosts.local') : h.name;
                  return [h.id, i === 0 ? t('central.tenants.server_suggested', { name }) : name];
                }),
                (v) => (this.hostId = v),
              )}`
          : nothing}
        <p class="hint">${t('quota.create_hint')}</p>
        ${quotaFields(this.quota, (k) => (v) => (this.quota = { ...this.quota, [k]: v }))}`,
      html`<md-text-button @click=${() => (this.creating = false)}>${t('central.cancel')}</md-text-button>
        <md-filled-button ?disabled=${this.busy || !f.name || !f.slug || !f.admins} @click=${() => void this.create()}
          >${t('central.tenants.create')}</md-filled-button
        >`,
      () => (this.creating = false),
    );
  }

  private renderCreated() {
    const close = () => (this.created = null);
    return dialog(
      t('central.tenants.created_title'),
      html`<p class="hint">${t('central.tenants.created_hint')}</p>
        ${this.created!.map(
          (i) =>
            html`<div class="invite"><strong>${i.email}</strong><code>${i.link}</code></div>`,
        )}`,
      html`<md-filled-button @click=${close}>${t('central.close')}</md-filled-button>`,
      close,
    );
  }

  override render() {
    return html`
      <h1>${t('central.tenants.title')}</h1>
      <div class="toolbar">
        <input
          class="filter search"
          type="search"
          aria-label=${t('central.tenants.search')}
          placeholder=${t('central.tenants.search')}
          .value=${this.q}
          @input=${(e: Event) => {
            this.q = (e.target as HTMLInputElement).value;
            void this.load();
          }}
        />
        ${filterSelect(
          t('central.tenants.state'),
          this.state,
          [['', t('central.tenants.all_states')], ...tenantStates.map((s): [string, string] => [s, t(`central.state.${s}`)])],
          (v) => {
            this.state = v;
            void this.load();
          },
        )}
        ${filterSelect(
          t('central.ops.sort'),
          this.sort,
          (['name', 'memory', 'cpu', 'disk'] as Sort[]).map((k): [string, string] => [k, t(`central.tenants.sort.${k}`)]),
          (v) => {
            this.sort = v as Sort;
            void this.load();
          },
        )}
        <span class="grow"></span>
        <md-filled-button @click=${() => this.startCreate()}>${t('central.tenants.new')}</md-filled-button>
      </div>
      ${!this.creating && this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.loading
        ? html`<p class="muted">${t('app.loading')}</p>`
        : this.items.length === 0
          ? html`<p class="muted">${t('central.tenants.empty')}</p>`
          : html`<div class="wrap">
              <table>
                <thead>
                  <tr>
                    <th>${t('central.tenants.name')}</th>
                    <th>${t('central.tenants.host')}</th>
                    <th>${t('central.tenants.state')}</th>
                    <th>${t('central.ops.server')}</th>
                    <th>${t('central.ops.mem')}</th>
                    <th>${t('central.ops.cpu')}</th>
                    <th>${t('central.ops.disk')}</th>
                    <th>${t('quota.limit.running')}</th>
                    <th>${t('quota.limit.created')}</th>
                  </tr>
                </thead>
                <tbody>
                  ${this.items.map(
                    (x) => html`<tr>
                      <td><a href=${`#/tenants/${encodeURIComponent(x.id)}`} @click=${() => this.open(x.id)}>${x.name}</a></td>
                      <td>${x.host}</td>
                      <td><span class="chip ${x.state === 'active' ? '' : 'warn'}">${t(`central.state.${x.state}`)}</span></td>
                      <td>${x.hostId === 'local' ? t('hosts.local') : (x.hostName ?? '')}${x.move ? html` <span class="chip busy">${t(`central.server.state.${x.move.state}`, { n: 0 })}</span>` : nothing}</td>
                      ${x.usage
                        ? html`<td>${quotaCell(t('central.ops.mem'), x.usage.memory, size)}</td>
                            <td>${quotaCell(t('central.ops.cpu'), x.usage.cpu, cores)}</td>
                            <td>${x.usage.measuredAt ? quotaCell(t('central.ops.disk'), x.usage.disk, size) : html`<span class="muted">${t('quota.measuring_short')}</span>`}</td>
                            <td>${quotaCell(t('quota.limit.running'), x.usage.running, String)}</td>
                            <td>${quotaCell(t('quota.limit.created'), x.usage.created, String)}</td>`
                        : html`<td colspan="5"></td>`}
                    </tr>`,
                  )}
                </tbody>
              </table>
            </div>`}
      ${this.creating ? this.renderCreate() : nothing}${this.created ? this.renderCreated() : nothing}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-tenants-page': CentralTenantsPage;
  }
}
