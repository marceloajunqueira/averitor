import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { api, errorMessage, get } from '../api/client';
import type { AccessMode, AccessView } from '../api/types';
import { chipPicker, pageStyles, textField } from './ui';
import { t } from '../i18n';

const MODES: AccessMode[] = ['areas', 'emails', 'domain', 'public'];

/** Quebra o texto do campo em e-mails (um por linha, ou separados por vírgula, ponto e vírgula ou espaço). */
function parseEmails(text: string): string[] {
  const out: string[] = [];
  for (const raw of text.split(/[\s,;]+/)) {
    const e = raw.trim().toLowerCase();
    if (e && !out.includes(e)) out.push(e);
  }
  return out;
}

/** Quem pode abrir o app publicado: áreas escolhidas, e-mails específicos, o domínio do login ou público (só o administrador). */
@customElement('access-panel')
export class AccessPanel extends LitElement {
  static override styles = [
    pageStyles,
    css`
      .modes {
        display: grid;
        gap: 12px;
        margin: 8px 0;
      }
      .mode {
        display: grid;
        grid-template-columns: auto 1fr;
        gap: 4px 12px;
        align-items: start;
        padding: 12px 16px;
        border-radius: 12px;
        border: 1px solid var(--md-sys-color-outline-variant);
      }
      .mode[data-selected='true'] {
        border-color: var(--md-sys-color-primary);
      }
      .mode[data-disabled='true'] {
        opacity: 0.7;
      }
      .mode input {
        margin-top: 4px;
        accent-color: var(--md-sys-color-primary);
      }
      .mode .body {
        display: grid;
        gap: 8px;
      }
      .mode label.title {
        display: grid;
        gap: 4px;
      }
      .areas {
        display: grid;
        gap: 4px;
      }
    `,
  ];

  @property() appId = '';

  @state() private view: AccessView | null = null;
  @state() private mode: AccessMode = 'areas';
  @state() private areaIds: string[] = [];
  @state() private emailsText = '';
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
      const v = await get<AccessView>(this.base);
      this.view = v;
      this.mode = v.mode;
      this.areaIds = v.areas.filter((a) => a.selected).map((a) => a.id);
      this.emailsText = v.emails.join('\n');
      this.confirmed = false;
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private get dirty(): boolean {
    const v = this.view;
    if (!v) return false;
    const sel = v.areas.filter((a) => a.selected).map((a) => a.id);
    return (
      this.mode !== v.mode ||
      [...this.areaIds].sort().join() !== [...sel].sort().join() ||
      parseEmails(this.emailsText).sort().join() !== [...v.emails].sort().join()
    );
  }

  private get canSave(): boolean {
    const v = this.view;
    if (!v || this.busy || !this.dirty) return false;
    if (this.mode === 'public') return v.canPublic && this.confirmed;
    if (this.mode === 'domain') return v.canDomain;
    return this.areaIds.length > 0;
  }

  private async save(): Promise<void> {
    this.busy = true;
    try {
      await api('PUT', this.base, {
        mode: this.mode,
        areaIds: this.areaIds,
        emails: parseEmails(this.emailsText),
        confirm: this.confirmed,
      });
      this.error = '';
      await this.load();
      this.dispatchEvent(new CustomEvent('changed', { bubbles: true, composed: true }));
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private async retry(): Promise<void> {
    this.busy = true;
    try {
      await api('POST', `${this.base}/sync`);
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
    try {
      this.view = await get<AccessView>(this.base);
    } catch {
      /* o estado anterior continua na tela */
    }
  }

  override render() {
    const v = this.view;
    if (!v)
      return html`${
        this.error
          ? html`<p class="error" role="alert">${this.error}</p>`
          : html`<p class="muted">${t('publication.loading')}</p>`
      }`;
    return html`
      <h2>${t('access.title')}</h2>
      ${v.external ? html`<p class="muted">${t('access.external')}</p>` : nothing}
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${v.external ? nothing : this.renderBody(v)}
    `;
  }

  private renderBody(v: AccessView) {
    return html`
      ${
        v.provider === 'gateway' && !v.loginConfigured
          ? html`<p class="warning" role="alert">${t('access.login_not_configured')}</p>`
          : nothing
      }
      <p class="muted">${t('access.hint')}</p>
      <div class="modes" role="radiogroup" aria-label=${t('access.title')}>
        ${MODES.filter((m) => m !== 'domain' || v.domains.length > 0 || v.mode === 'domain').map((m) => this.renderMode(v, m))}
      </div>
      ${
        this.mode === 'public' && v.canPublic
          ? html`<div class="warning" role="alertdialog" aria-label=${t('access.mode.public')}>
              <p>${t('access.public_warning')}</p>
              <label class="check"
                ><md-checkbox
                  ?checked=${this.confirmed}
                  @change=${(e: Event) => (this.confirmed = (e.target as HTMLInputElement).checked)}
                ></md-checkbox
                >${t('access.public_confirm')}</label
              >
            </div>`
          : nothing
      }
      <div class="toolbar">
        <md-filled-button ?disabled=${!this.canSave} @click=${() => void this.save()}
          >${t('common.save')}</md-filled-button
        >
      </div>
      ${this.renderSync(v)}
    `;
  }

  private renderMode(v: AccessView, m: AccessMode) {
    const locked = (m === 'public' && !v.canPublic) || (m === 'domain' && !v.canDomain);
    const selected = this.mode === m;
    return html`<div class="mode" data-selected=${selected} data-disabled=${locked}>
      <input
        type="radio"
        id="mode-${m}"
        name="mode"
        .checked=${selected}
        ?disabled=${locked || this.busy}
        @change=${() => (this.mode = m)}
      />
      <span class="body">
        <label for="mode-${m}" class="title"
          ><strong>${t(`access.mode.${m}`)}</strong>
          <span class="muted">${t(`access.mode.${m}.hint`)}</span></label
        >
        ${locked ? html`<span class="muted">${t(this.lockedKey(v, m))}</span>` : nothing}
        ${selected && m === 'areas' ? this.renderAreas(v) : nothing}
        ${selected && m === 'emails' ? this.renderEmails(v) : nothing}
        ${selected && m === 'domain' && v.domains.length > 0 ? html`<span class="muted">${t('access.domain_list', { domains: v.domains.join(', ') })}</span>` : nothing}
      </span>
    </div>`;
  }

  private lockedKey(v: AccessView, m: AccessMode): string {
    if (m === 'domain' && v.domains.length === 0) return 'access.domain_unavailable';
    return m === 'domain' ? 'access.domain_admin_only' : 'access.public_admin_only';
  }

  private renderAreas(v: AccessView) {
    return html`<span class="areas">
      ${chipPicker(v.areas, this.areaIds, t('recipes.all_areas'), (ids) => (this.areaIds = ids), {
        disabled: this.busy,
        lockedHint: t('access.area_locked'),
      })}
      <span class="muted">${t('access.members', { n: v.members })}</span>
    </span>`;
  }

  private renderEmails(v: AccessView) {
    void v;
    return html`<span class="areas">
      ${textField(t('access.emails'), this.emailsText, (val) => (this.emailsText = val), {
        rows: 6,
        supporting: t('access.emails_hint'),
      })}
    </span>`;
  }

  private renderSync(v: AccessView) {
    const s = v.sync;
    if (!s) return nothing;
    const cls = s.state === 'synced' ? 'ok' : s.state === 'error' ? 'bad' : 'busy';
    return html`<h2>${t('access.sync.title')}</h2>
      <div class="toolbar">
        <span class="chip ${cls}">${t(`access.sync.${s.state}`)}</span>
        ${
          s.state !== 'synced'
            ? html`<md-outlined-button ?disabled=${this.busy} @click=${() => void this.retry()}
                >${t('access.sync.retry')}</md-outlined-button
              >`
            : nothing
        }
      </div>
      ${s.error ? html`<p class="error" role="alert">${s.error}</p>` : nothing}`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'access-panel': AccessPanel;
  }
}
