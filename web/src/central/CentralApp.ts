import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import '@material/web/button/filled-button.js';
import '@material/web/button/text-button.js';
import { ApiError, errorMessage } from '../api/client';
import { textField } from '../components/ui';
import { keyed } from 'lit/directives/keyed.js';
import { currentLocale, detectLocale, setLocale, t } from '../i18n';
import { centralApi, parseCentralRoute, type CentralMe } from './api';
import './CentralAuditPage';
import './CentralBackupPage';
import './CentralHostsPage';
import './CentralLoginPage';
import './CentralOperationsPage';
import './CentralShell';
import './CentralSuperAdminsPage';
import './CentralTenantPage';
import './CentralTenantsPage';

const NAV = ['tenants', 'operations', 'hosts', 'backup', 'super-admins', 'audit', 'login'] as const; // espelha CENTRAL_NAV

/** Central de administração (spec 004): só existe no endereço da central e só para super admins. */
@customElement('averitor-central')
export class CentralApp extends LitElement {
  @state() private me: CentralMe | null = null;
  @state() private loading = true;
  @state() private error = '';
  @state() private setupOpen = false;
  @state() private token = '';
  @state() private busy = false;
  @state() private route = parseCentralRoute(location.hash);

  static override styles = css`
    :host {
      display: block;
      min-height: 100vh;
    }
    .center {
      display: grid;
      place-items: center;
      min-height: 100vh;
      padding: 24px;
    }
    .card {
      background: var(--md-sys-color-surface-container-high);
      border-radius: var(--averitor-radius);
      padding: 32px;
      max-width: 420px;
      display: grid;
      gap: 16px;
    }
    h1 {
      margin: 0;
      font-weight: 400;
      font-size: 1.75rem;
    }
    p {
      margin: 0;
      color: var(--md-sys-color-on-surface-variant);
    }
    .error {
      color: var(--md-sys-color-error);
    }
  `;

  private readonly onHash = () => (this.route = parseCentralRoute(location.hash));
  private readonly onUnauthorized = () => {
    this.me = null;
    void this.loadSetup();
  };

  override connectedCallback(): void {
    super.connectedCallback();
    // o Google volta à raiz da central com ?google_drive=...: leva à página do backup, que mostra o resultado
    if (new URLSearchParams(location.search).has('google_drive') && !location.hash.startsWith('#/backup')) {
      location.hash = '#/backup';
      this.route = parseCentralRoute(location.hash);
    }
    window.addEventListener('hashchange', this.onHash);
    window.addEventListener('averitor:unauthorized', this.onUnauthorized);
    setLocale(detectLocale());
    document.title = t('central.name');
    void this.loadMe();
  }

  override disconnectedCallback(): void {
    window.removeEventListener('hashchange', this.onHash);
    window.removeEventListener('averitor:unauthorized', this.onUnauthorized);
    super.disconnectedCallback();
  }

  private async loadMe(): Promise<void> {
    try {
      this.me = await centralApi.me();
    } catch (e) {
      this.me = null;
      if (!(e instanceof ApiError && e.status === 401)) this.error = errorMessage(e);
      await this.loadSetup();
    } finally {
      this.loading = false;
    }
  }

  private async loadSetup(): Promise<void> {
    try {
      this.setupOpen = (await centralApi.setupOpen()).open;
    } catch {
      this.setupOpen = false;
    }
  }

  private async submitSetup(): Promise<void> {
    this.busy = true;
    try {
      await centralApi.setup(this.token);
      this.token = '';
      this.error = '';
      await this.loadMe();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = false;
    }
  }

  private async logout(): Promise<void> {
    await centralApi.logout();
    this.me = null;
    await this.loadSetup();
  }

  private renderLogin() {
    const code = new URLSearchParams(location.search).get('login_error');
    const key = `central.login_error.${code}`;
    const reason = code !== null ? (t(key) !== key ? t(key) : t('login.error')) : '';
    return html`<div class="center">
      <main class="card">
        <h1>${t('central.name')}</h1>
        ${reason ? html`<p class="error" role="alert">${reason}</p>` : nothing}
        ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
        ${this.setupOpen
          ? html`<p>${t('central.setup_hint')}</p>
              ${textField(t('login.setup_token'), this.token, (v) => (this.token = v), { type: 'password' })}
              <md-filled-button ?disabled=${!this.token || this.busy} @click=${() => void this.submitSetup()}
                >${t('login.setup_action')}</md-filled-button
              >`
          : html`<md-filled-button href="/central/auth/login">${t('login.action')}</md-filled-button>`}
      </main>
    </div>`;
  }

  private renderView() {
    const { view, id } = this.route;
    switch (view) {
      case 'tenants':
        return id
          ? html`<central-tenant-page .tenantId=${id}></central-tenant-page>`
          : html`<central-tenants-page></central-tenants-page>`;
      case 'operations':
        return html`<central-operations-page></central-operations-page>`;
      case 'hosts':
        return html`<central-hosts-page></central-hosts-page>`;
      case 'super-admins':
        return html`<central-super-admins-page .self=${this.me!.email}></central-super-admins-page>`;
      case 'backup':
        return html`<central-backup-page></central-backup-page>`;
      case 'audit':
        return html`<central-audit-page></central-audit-page>`;
      case 'login':
        return html`<central-login-page></central-login-page>`;
      default:
        return html`<central-tenants-page></central-tenants-page>`;
    }
  }

  override render() {
    if (this.loading) return html`<div class="center" role="status"><p>${t('app.loading')}</p></div>`;
    if (!this.me) return this.renderLogin();
    const current = NAV.includes(this.route.view as (typeof NAV)[number]) ? this.route.view : 'tenants';
    return html`<central-shell
      .current=${current}
      .email=${this.me.email}
      .locale=${currentLocale()}
      @logout=${() => void this.logout()}
      @language=${(e: CustomEvent<string>) => {
        setLocale(e.detail);
        document.title = t('central.name');
        this.requestUpdate();
      }}
      >${keyed(currentLocale(), this.renderView())}</central-shell
    >`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'averitor-central': CentralApp;
  }
}
