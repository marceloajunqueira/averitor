import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { errorMessage } from '../api/client';
import '../components/QuotaCard';
import '../components/TenantServerPanel';
import { size } from '../components/format';
import { parseQuota, quotaFields, quotaFormOf, type QuotaForm } from '../components/quota-fields';
import { dialog, pageStyles, tableStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { centralApi, type RemovalSummary, type TenantDetail } from './api';

type Action = 'suspend' | 'rename' | 'remove' | 'invite' | 'admins' | 'support' | 'edit' | null;

/** Um tenant: dados, admins, convites, endereços e as ações (suspender, reativar, renomear e remover). */
@customElement('central-tenant-page')
export class CentralTenantPage extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    css`
      dl {
        display: grid;
        grid-template-columns: max-content 1fr;
        gap: 4px 16px;
        margin: 0;
      }
      dt {
        color: var(--md-sys-color-on-surface-variant);
      }
      dd {
        margin: 0;
        overflow-wrap: anywhere;
      }
      ul {
        margin: 0;
        padding-left: 20px;
      }
      code {
        overflow-wrap: anywhere;
        font-size: 0.8rem;
      }
      .link-box {
        display: grid;
        gap: 8px;
        padding: 12px 16px;
        margin-bottom: 12px;
        border-radius: 12px;
        background: var(--md-sys-color-secondary-container);
        color: var(--md-sys-color-on-secondary-container);
      }
      .link-box code {
        user-select: all;
      }
      .link-box md-outlined-button {
        justify-self: start;
      }
    `,
  ];

  @property() tenantId = '';
  @state() private d: TenantDetail | null = null;
  @state() private error = '';
  @state() private notice = '';
  @state() private action: Action = null;
  @state() private text = '';
  @state() private reason = '';
  @state() private summary: RemovalSummary | null = null;
  @state() private busy = false;
  @state() private edit = { name: '', legalName: '', document: '', contact: '', notes: '' };
  @state() private quota: QuotaForm = quotaFormOf(undefined);
  @state() private quotaMsg = '';
  @state() private quotaErr = '';
  @state() private link = '';
  @state() private copied = false;
  @state() private linkKey = 'central.tenant.invite_link';

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
  }

  private async load(): Promise<void> {
    try {
      this.d = await centralApi.tenant(this.tenantId);
      this.quota = quotaFormOf(this.d.limits);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async copyLink(): Promise<void> {
    try {
      await navigator.clipboard.writeText(this.link);
      this.copied = true;
    } catch {
      this.copied = false; // sem permissão para a área de transferência: o link continua selecionável na tela
    }
  }

  /** O link nasce junto do botão que o gerou (o cartão fica perto, não no topo da página): leva-o à vista. */
  protected override updated(changed: Map<string, unknown>): void {
    if (changed.has('tenantId') && changed.get('tenantId') !== undefined) void this.load();
    if (changed.has('link') && this.link) this.renderRoot.querySelector('#invite-link')?.scrollIntoView({ block: 'center' });
  }

  private close = (): void => {
    this.action = null;
    this.text = '';
    this.reason = '';
    this.summary = null;
  };

  private async run(fn: () => Promise<unknown>): Promise<void> {
    this.busy = true;
    this.notice = '';
    this.link = '';
    this.copied = false;
    this.linkKey = 'central.tenant.invite_link';
    try {
      await fn();
      this.error = '';
      this.close();
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private async saveQuota(): Promise<void> {
    const parsed = parseQuota(this.quota);
    this.quotaMsg = '';
    if ('error' in parsed) {
      this.quotaErr = parsed.error;
      return;
    }
    this.busy = true;
    try {
      const r = await centralApi.saveLimits(this.tenantId, parsed.limits);
      this.quotaErr = '';
      this.quotaMsg = t('quota.saved');
      if (r.overcommit)
        this.quotaMsg += ` ${t('quota.overcommit', { host: r.overcommit.hostName, committed: size(r.overcommit.committedBytes), capacity: size(r.overcommit.capacityBytes) })}`;
      await this.load();
    } catch (e) {
      this.quotaErr = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private async openRemove(): Promise<void> {
    try {
      this.summary = await centralApi.removalSummary(this.tenantId);
      this.action = 'remove';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private renderDialog() {
    const tn = this.d!.tenant;
    const cancel = html`<md-text-button @click=${this.close}>${t('central.cancel')}</md-text-button>`;
    const reasonField = textField(t('central.reason'), this.reason, (v) => (this.reason = v), { required: true });
    switch (this.action) {
      case 'suspend':
        return dialog(
          t('central.tenant.suspend'),
          html`<p class="hint">${t('central.tenant.suspend_hint')}</p>${reasonField}`,
          html`${cancel}<md-filled-button
              ?disabled=${this.busy || !this.reason.trim()}
              @click=${() => void this.run(() => centralApi.suspend(tn.id, this.reason))}
              >${t('central.tenant.suspend')}</md-filled-button
            >`,
          this.close,
        );
      case 'edit': {
        const e = this.edit;
        const set = (k: keyof typeof e) => (v: string) => (this.edit = { ...this.edit, [k]: v });
        return dialog(
          t('central.tenant.edit'),
          html`${textField(t('central.tenants.name'), e.name, set('name'), { required: true })}
            ${textField(t('central.tenants.legal_name'), e.legalName, set('legalName'))}
            ${textField(t('central.tenants.document'), e.document, set('document'))}
            ${textField(t('central.tenants.contact'), e.contact, set('contact'))}
            ${textField(t('central.tenants.notes'), e.notes, set('notes'), { rows: 2 })}`,
          html`${cancel}<md-filled-button
              ?disabled=${this.busy || !e.name.trim()}
              @click=${() =>
                void this.run(async () => {
                  await centralApi.updateTenant(tn.id, {
                    name: e.name,
                    company: { legalName: e.legalName, document: e.document, contact: e.contact, notes: e.notes },
                  });
                  this.notice = t('central.tenant.edited');
                })}
              >${t('central.save')}</md-filled-button
            >`,
          this.close,
        );
      }
      case 'support':
        return dialog(
          t('central.tenant.support'),
          html`<p class="hint">${t('central.tenant.support_hint')}</p>${reasonField}`,
          html`${cancel}<md-filled-button
              ?disabled=${this.busy || !this.reason.trim()}
              @click=${() =>
                void this.run(async () => {
                  const s = await centralApi.startSupport(tn.id, this.reason);
                  this.link = s.url;
                  this.linkKey = 'central.tenant.support_link';
                  window.open(s.url, '_blank', 'noopener');
                })}
              >${t('central.tenant.support_start')}</md-filled-button
            >`,
          this.close,
        );
      case 'rename':
        return dialog(
          t('central.tenant.rename'),
          html`<p class="hint">${t('central.tenant.rename_hint')}</p>
            ${textField(t('central.tenants.slug'), this.text, (v) => (this.text = v), { required: true })}`,
          html`${cancel}<md-filled-button
              ?disabled=${this.busy || !this.text}
              @click=${() =>
                void this.run(async () => {
                  const r = await centralApi.rename(tn.id, this.text);
                  this.notice = t('central.tenant.renamed', { host: r.tenant.host, old: r.oldHost, days: r.aliasDays });
                })}
              >${t('central.tenant.rename')}</md-filled-button
            >`,
          this.close,
        );
      case 'remove': {
        const s = this.summary!;
        const list = (title: string, items: string[]) =>
          html`<div>
            <strong>${title}</strong>
            ${items.length === 0 ? html`<p class="muted">${t('central.tenant.none')}</p>` : html`<ul>${items.map((i) => html`<li>${i}</li>`)}</ul>`}
          </div>`;
        return dialog(
          t('central.tenant.remove'),
          html`<p class="hint">${t('central.tenant.remove_hint')}</p>
            ${list(t('central.tenant.remove_repos'), s.repos)}${list(t('central.tenant.remove_apps'), s.publishedApps)}${list(
              t('central.tenant.remove_connections'),
              s.connections,
            )}
            ${reasonField}
            ${textField(t('central.tenant.confirm_slug', { slug: tn.slug }), this.text, (v) => (this.text = v), { required: true })}`,
          html`${cancel}<md-filled-button
              ?disabled=${this.busy || !this.reason.trim() || this.text !== tn.slug}
              @click=${() => void this.run(() => centralApi.remove(tn.id, this.text, this.reason))}
              >${t('central.tenant.remove')}</md-filled-button
            >`,
          this.close,
        );
      }
      case 'invite':
      case 'admins': {
        const isInvite = this.action === 'invite';
        return dialog(
          t(isInvite ? 'central.tenant.invite' : 'central.tenant.set_admins'),
          html`${textField(t(isInvite ? 'central.tenant.invite_email' : 'central.tenants.admins'), this.text, (v) => (this.text = v), {
            rows: isInvite ? 1 : 2,
            required: true,
            supporting: isInvite ? '' : t('central.tenants.admins_hint'),
          })}`,
          html`${cancel}<md-filled-button
              ?disabled=${this.busy || !this.text.trim()}
              @click=${() =>
                void this.run(async () => {
                  if (isInvite) this.link = (await centralApi.invite(tn.id, this.text.trim())).link ?? '';
                  else await centralApi.setAdmins(tn.id, this.text.split(/[\s,;]+/).filter(Boolean));
                })}
              >${t('central.save')}</md-filled-button
            >`,
          this.close,
        );
      }
      default:
        return nothing;
    }
  }

  override render() {
    const d = this.d;
    if (!d) return this.error ? html`<p class="error" role="alert">${this.error}</p>` : html`<p class="muted">${t('app.loading')}</p>`;
    const tn = d.tenant;
    const date = (s?: string) => (s ? new Date(s).toLocaleString() : '');
    return html`
      <p><a href="#/tenants">${t('central.tenant.back')}</a></p>
      <h1>${tn.name}</h1>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.notice ? html`<p role="status">${this.notice}</p>` : nothing}
      <div class="card">
        <header>
          <h2 class="grow">${t('central.tenant.data')}</h2>
          <span class="chip ${tn.state === 'active' ? '' : 'warn'}">${t(`central.state.${tn.state}`)}</span>
        </header>
        <dl>
          <dt>${t('central.tenants.slug')}</dt><dd>${tn.slug}</dd>
          <dt>${t('central.tenants.host')}</dt><dd>${tn.host}</dd>
          <dt>${t('central.tenants.legal_name')}</dt><dd>${tn.company.legalName ?? ''}</dd>
          <dt>${t('central.tenants.document')}</dt><dd>${tn.company.document ?? ''}</dd>
          <dt>${t('central.tenants.contact')}</dt><dd>${tn.company.contact ?? ''}</dd>
          ${tn.suspendReason ? html`<dt>${t('central.reason')}</dt><dd>${tn.suspendReason}</dd>` : nothing}
          ${tn.removalDueAt ? html`<dt>${t('central.tenant.removal_due')}</dt><dd>${date(tn.removalDueAt)}</dd>` : nothing}
        </dl>
        <div class="toolbar">
          ${tn.state === 'provisioning'
            ? html`<md-filled-button @click=${() => void this.run(() => centralApi.resume(tn.id))}>${t('central.tenant.resume')}</md-filled-button>`
            : nothing}
          ${tn.state === 'active'
            ? html`<md-outlined-button @click=${() => (this.action = 'suspend')}>${t('central.tenant.suspend')}</md-outlined-button>`
            : nothing}
          ${tn.state === 'active'
            ? html`<md-outlined-button @click=${() => (this.action = 'support')}>${t('central.tenant.support')}</md-outlined-button>`
            : nothing}
          ${tn.state === 'suspended'
            ? html`<md-filled-button @click=${() => void this.run(() => centralApi.reactivate(tn.id))}>${t('central.tenant.reactivate')}</md-filled-button>`
            : nothing}
          ${['active', 'suspended', 'migration_failed', 'provisioning'].includes(tn.state)
            ? html`<md-outlined-button
                @click=${() => {
                  this.edit = {
                    name: tn.name,
                    legalName: tn.company.legalName ?? '',
                    document: tn.company.document ?? '',
                    contact: tn.company.contact ?? '',
                    notes: tn.company.notes ?? '',
                  };
                  this.action = 'edit';
                }}
                >${t('central.tenant.edit')}</md-outlined-button
              >`
            : nothing}
          ${tn.state === 'active' || tn.state === 'suspended'
            ? html`<md-outlined-button @click=${() => (this.action = 'rename')}>${t('central.tenant.rename')}</md-outlined-button>`
            : nothing}
          ${tn.state === 'removing'
            ? html`<md-filled-button @click=${() => void this.run(() => centralApi.cancelRemoval(tn.id))}>${t('central.tenant.cancel_removal')}</md-filled-button>`
            : nothing}
          ${['active', 'suspended', 'migration_failed'].includes(tn.state)
            ? html`<md-outlined-button @click=${() => void this.openRemove()}>${t('central.tenant.remove')}</md-outlined-button>`
            : nothing}
        </div>
      </div>
      <div class="card">
        <header>
          <h2 class="grow">${t('central.tenant.admins')}</h2>
          ${['active', 'suspended'].includes(tn.state)
            ? html`<md-outlined-button @click=${() => ((this.action = 'admins'), (this.text = d.admins.join('\n')))}>${t('central.tenant.set_admins')}</md-outlined-button>`
            : nothing}
        </header>
        <ul>${d.admins.map((a) => html`<li>${a}</li>`)}</ul>
      </div>
      <div class="card">
        <header>
          <h2 class="grow">${t('central.tenant.invites')}</h2>
          ${['active', 'suspended', 'provisioning'].includes(tn.state)
            ? html`<md-outlined-button @click=${() => (this.action = 'invite')}>${t('central.tenant.invite')}</md-outlined-button>`
            : nothing}
        </header>
        ${this.link
          ? html`<div class="link-box" id="invite-link" role="status">
              <strong>${t(this.linkKey)}</strong>
              <code>${this.link}</code>
              <md-outlined-button @click=${() => void this.copyLink()}>${t(this.copied ? 'central.tenant.link_copied' : 'central.tenant.link_copy')}</md-outlined-button>
            </div>`
          : nothing}
        ${d.invites.length === 0
          ? html`<p class="muted">${t('central.tenant.none')}</p>`
          : html`<div class="wrap"><table>
              <tbody>
                ${d.invites.map(
                  (i) => html`<tr>
                    <td>${i.email}</td>
                    <td>${i.usedAt ? t('central.invite.used') : i.revokedAt ? t('central.invite.revoked') : t('central.invite.until', { date: date(i.expiresAt) })}</td>
                    <td class="actions">
                      ${!i.usedAt && !i.revokedAt
                        ? html`<md-text-button @click=${() => void this.run(() => centralApi.revokeInvite(tn.id, i.id))}>${t('central.invite.revoke')}</md-text-button>`
                        : nothing}
                    </td>
                  </tr>`,
                )}
              </tbody>
            </table></div>`}
      </div>
      <div class="card">
        <h2>${t('central.tenant.hosts')}</h2>
        <ul>
          ${d.hosts.map(
            (h) => html`<li>${h.host} <span class="chip">${t(`central.host.${h.kind}`)}</span>${h.expiresAt ? html` <span class="muted">${t('central.invite.until', { date: date(h.expiresAt) })}</span>` : nothing}</li>`,
          )}
        </ul>
      </div>
      ${tn.state === 'provisioning' || tn.state === 'removed'
        ? nothing
        : html`<tenant-server-panel
            .tenantId=${tn.id}
            .slug=${tn.slug}
            .tenantState=${tn.state}
            .hostId=${tn.hostId ?? 'local'}
            .hostName=${tn.hostName ?? ''}
            .move=${d.move}
            .misplaced=${d.misplaced ?? []}
            @changed=${() => void this.load()}
          ></tenant-server-panel>`}
      ${this.renderDialog()}
      ${tn.state === 'provisioning' || tn.state === 'removed'
        ? nothing
        : html`<quota-card .usage=${d.usage}></quota-card>
            <div class="card">
              <h2>${t('quota.edit')}</h2>
              <p class="hint">${t('quota.edit_hint')}</p>
              ${this.quotaErr ? html`<p class="error" role="alert">${this.quotaErr}</p>` : nothing}
              ${this.quotaMsg ? html`<p role="status">${this.quotaMsg}</p>` : nothing}
              ${quotaFields(this.quota, (k) => (v) => (this.quota = { ...this.quota, [k]: v }))}
              <div class="toolbar">
                <md-filled-button ?disabled=${this.busy} @click=${() => void this.saveQuota()}>${t('quota.save')}</md-filled-button>
              </div>
            </div>`}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-tenant-page': CentralTenantPage;
  }
}
