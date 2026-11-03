import { LitElement, css, html, nothing } from 'lit';
import { customElement, state } from 'lit/decorators.js';
import '@material/web/button/filled-button.js';
import { ApiError, errorMessage, fetchMe, get, isAreaAdmin, isSuspended, post, saveLanguage, type Me } from './api/client';
import type { Brand, ImageUpdateStatus, LoginOption } from './api/types';
import { brandLogo } from './components/BrandLogo';
import { logoStyles } from './components/BrandLogo';
import { dialog, textField } from './components/ui';
import { currentLocale, detectLocale, setLocale, t } from './i18n';
import { stripBase, withBase } from './base';
import { matchRoute, navigate, type Match } from './router';
import { applyBrand } from './theme/brand';
import './components/AdminShell';
import './pages/AIKeysPage';
import './pages/AIUsagePage';
import './pages/AlertsPage';
import './pages/AppBackupsPage';
import './pages/AppDeniedPage';
import './pages/AppLogPage';
import './pages/AppPublicationPage';
import './pages/AppsPage';
import './pages/BackupsPage';
import './pages/AuditPage';
import './pages/AreasPage';
import './pages/PeoplePage';
import './pages/IntegrationsPage';
import './pages/CreateAppPage';
import './pages/EditorFramePage';
import './pages/MyAppsPage';
import './pages/NoAreaPage';
import './pages/HostsPage';
import './pages/OperationsPage';
import './pages/PreviewPage';
import './pages/lazy';
import './pages/RecipesPage';
import './pages/SecurityPage';
import './pages/SettingsPage';
import './pages/SuspendedPage';

const BRAND_REFRESH_MS = 30000; // a mudança de marca chega ao user em menos de 1 minuto (SC-012)
const ALERTS_REFRESH_MS = 30000;
const IMAGES_REFRESH_MS = 300000;
const IMAGE_SEEN_KEY = 'averitor:image-update-seen';

@customElement('averitor-app')
export class AveritorApp extends LitElement {
  @state() private me: Me | null = null;
  @state() private loading = true;
  @state() private error = '';
  @state() private match: Match | undefined;
  @state() private path = stripBase(location.pathname);
  @state() private unread = 0;
  @state() private securityCount = 0;
  @state() private brand: Brand = { primaryColor: '' };
  @state() private logins: LoginOption[] | null = null;
  @state() private setupToken = '';
  @state() private setupBusy = false;
  @state() private setupAvailable = false;
  @state() private showSetup = false;
  /** Muda a cada troca de idioma, para os componentes se redesenharem com os textos novos. */
  @state() private locale = currentLocale();
  @state() private imageUpdate: ImageUpdateStatus | null = null;
  private imagesTimer: number | undefined;
  private brandTimer: number | undefined;
  private alertsTimer: number | undefined;
  private pageEl: HTMLElement | undefined;
  private pageKey = '';
  private readonly loaded = new Set<string>();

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
    .logo {
      max-height: 48px;
      max-width: 200px;
      object-fit: contain;
    }
    .logins {
      display: grid;
      gap: 12px;
    }
    .logins md-filled-button {
      --md-filled-button-container-shape: 12px;
    }
    ${logoStyles}
  `;

  private readonly onNavigate = () => {
    this.match = matchRoute(stripBase(location.pathname));
    this.path = stripBase(location.pathname);
  };
  private readonly onUnauthorized = () => {
    this.me = null;
  };
  private readonly onAlerts = (e: Event) => {
    this.unread = (e as CustomEvent<number>).detail;
  };
  private readonly onSecurity = (e: Event) => {
    this.securityCount = (e as CustomEvent<number>).detail;
  };
  private readonly onBrand = (e: Event) => this.setBrand((e as CustomEvent<Brand>).detail);
  private readonly onImages = (e: Event) => {
    this.imageUpdate = (e as CustomEvent<ImageUpdateStatus>).detail;
  };

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener('popstate', this.onNavigate);
    window.addEventListener('averitor:unauthorized', this.onUnauthorized);
    window.addEventListener('averitor:alerts', this.onAlerts);
    window.addEventListener('averitor:security', this.onSecurity);
    window.addEventListener('averitor:brand', this.onBrand);
    window.addEventListener('averitor:images', this.onImages);
    this.onNavigate();
    void this.loadMe();
  }

  override disconnectedCallback(): void {
    window.removeEventListener('popstate', this.onNavigate);
    window.removeEventListener('averitor:unauthorized', this.onUnauthorized);
    window.removeEventListener('averitor:alerts', this.onAlerts);
    window.removeEventListener('averitor:security', this.onSecurity);
    window.removeEventListener('averitor:brand', this.onBrand);
    window.removeEventListener('averitor:images', this.onImages);
    window.clearInterval(this.imagesTimer);
    window.clearInterval(this.alertsTimer);
    window.clearInterval(this.brandTimer);
    super.disconnectedCallback();
  }

  private setBrand(b: Brand): void {
    this.brand = b;
    applyBrand(b.primaryColor);
    document.title = t('app.name');
  }

  /** Quem já escolheu um idioma usa o do perfil; no primeiro acesso vale o do navegador (ou inglês), que já fica gravado no perfil. */
  private applyLanguage(me: Me): void {
    if (me.languageSet && me.language) {
      this.locale = setLocale(me.language);
      return;
    }
    this.locale = setLocale(detectLocale());
    void saveLanguage(this.locale).catch(() => undefined);
  }

  /** Troca o idioma pelo seletor do menu e grava a preferência no perfil. */
  private async changeLanguage(lang: string): Promise<void> {
    this.locale = setLocale(lang);
    document.title = t('app.name');
    this.pageEl = undefined; // a página é recriada para passar a usar os textos do novo idioma
    if (this.me) this.me = { ...this.me, language: this.locale, languageSet: true };
    try {
      await saveLanguage(this.locale);
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  private async refreshBrand(): Promise<void> {
    try {
      this.setBrand(await get<Brand>('/api/v1/branding'));
    } catch {
      /* mantém a marca atual */
    }
  }

  private async loadMe(): Promise<void> {
    try {
      this.me = await fetchMe();
      this.applyLanguage(this.me);
      await this.refreshBrand();
      window.clearInterval(this.brandTimer);
      this.brandTimer = window.setInterval(() => void this.refreshBrand(), BRAND_REFRESH_MS);
      if (this.me.user.role === 'admin') this.watchAlerts();
    } catch (e) {
      this.me = null;
      if (!(e instanceof ApiError && e.status === 401)) this.error = errorMessage(e);
      void this.loadLogins();
    } finally {
      this.loading = false;
    }
  }

  /** Formas de entrar oferecidas na tela de login; com só uma, segue direto para ela (exceto após erro ou saída). */
  private async loadLogins(autoRedirect = true): Promise<void> {
    try {
      this.logins = await get<LoginOption[]>('/auth/providers');
    } catch {
      this.logins = [];
    }
    const params = new URLSearchParams(location.search);
    try {
      this.setupAvailable = (await get<{ available: boolean }>('/auth/setup')).available;
    } catch {
      this.setupAvailable = false;
    }
    if (params.has('setup')) this.showSetup = true;
    const manual = params.has('login_error') || params.has('setup');
    if (autoRedirect && !manual && this.logins.length === 1) {
      location.assign(withBase('/auth/login'));
    }
  }

  /** Contadores da barra do admin: alertas não lidos e vulnerabilidades em aberto. */
  private watchAlerts(): void {
    const poll = () => {
      get<{ unread: number }>('/api/v1/alerts?unread=1')
        .then((r) => (this.unread = r.unread))
        .catch(() => undefined);
      get<{ findings: number }>('/api/v1/security/count')
        .then((r) => (this.securityCount = r.findings))
        .catch(() => undefined);
    };
    poll();
    window.clearInterval(this.alertsTimer);
    this.alertsTimer = window.setInterval(poll, ALERTS_REFRESH_MS);
    const images = () =>
      get<ImageUpdateStatus>('/api/v1/system/images')
        .then((r) => (this.imageUpdate = r))
        .catch(() => undefined);
    void images();
    window.clearInterval(this.imagesTimer);
    this.imagesTimer = window.setInterval(() => void images(), IMAGES_REFRESH_MS);
  }

  /** Aviso ao admin quando uma imagem de ambiente foi atualizada e ele ainda não viu; vale uma vez por versão. */
  private renderImagePopup() {
    const st = this.imageUpdate;
    if (!st?.updatedAt || this.me?.user.role !== 'admin') return nothing;
    if (localStorage.getItem(IMAGE_SEEN_KEY) === st.updatedAt) return nothing;
    const close = () => {
      localStorage.setItem(IMAGE_SEEN_KEY, st.updatedAt);
      this.requestUpdate();
    };
    return dialog(
      t('images.popup_title'),
      html`<p>${t('images.popup_body')}</p>
        ${st.images.filter((i) => i.updated).map((i) => html`<code>${i.image}</code>`)}`,
      html`<md-text-button @click=${close}>${t('images.popup_ok')}</md-text-button>`,
      close,
    );
  }

  private async logout(): Promise<void> {
    await post('/auth/logout');
    this.me = null;
    void this.loadLogins(false);
  }

  override render() {
    // a tela de acesso negado dos apps abre sem sessão do Averitor
    if (this.match?.route.tag === 'app-denied-page')
      return html`<app-denied-page></app-denied-page>`;
    if (this.loading) {
      return html`<div class="center" role="status"><p>${t('app.loading')}</p></div>`;
    }
    if (!this.me) return this.renderLogin();
    if (isSuspended(this.me)) return html`<suspended-page @logout=${() => void this.logout()}></suspended-page>`;
    const page = this.renderPage();
    return html`<admin-shell
      .brand=${this.brand}
      .me=${this.me}
      .unread=${this.unread}
      .securityCount=${this.securityCount}
      .path=${this.path}
      .locale=${this.locale}
      @go=${(e: CustomEvent<string>) => navigate(e.detail)}
      @language=${(e: CustomEvent<string>) => void this.changeLanguage(e.detail)}
      @logout=${() => void this.logout()}
      >${page}</admin-shell
    >${this.renderImagePopup()}`;
  }

  private renderPage() {
    const me = this.me!;
    if (this.match?.route.adminOnly && me.user.role !== 'admin') {
      if (!(this.match.route.areaAdmin && isAreaAdmin(me)))
        return html`<p class="error" role="alert">${t('error.forbidden')}</p>`;
    }
    if (this.match?.route.load && !this.loaded.has(this.match.route.tag)) {
      const tag = this.match.route.tag;
      void this.match.route.load().then(() => {
        this.loaded.add(tag);
        this.requestUpdate();
      });
      return html`<p class="muted" role="status">${t('app.loading')}</p>`;
    }
    if (this.match) {
      // o elemento da página é reaproveitado entre renderizações; senão ela perderia o estado a cada mudança da barra
      const key = `${this.match.route.tag}|${JSON.stringify(this.match.params)}`;
      if (key !== this.pageKey || !this.pageEl) {
        this.pageEl = document.createElement(this.match.route.tag);
        this.pageKey = key;
      }
      Object.assign(this.pageEl, { params: this.match.params, me });
      return this.pageEl;
    }
    this.pageKey = '';
    if (me.user.role === 'admin' || isAreaAdmin(me)) return html`<apps-page .me=${me}></apps-page>`;
    if (me.areas.length === 0) return html`<no-area-page></no-area-page>`;
    return html`<my-apps-page></my-apps-page>`;
  }

  /** Primeiro acesso: sem provedor de login ativo, o token da instalação abre a sessão do admin. */
  private async submitSetup(): Promise<void> {
    this.setupBusy = true;
    try {
      await post('/auth/setup', { token: this.setupToken });
      this.setupToken = '';
      this.error = '';
      await this.loadMe();
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.setupBusy = false;
    }
  }

  private renderSetup() {
    const recovery = (this.logins?.length ?? 0) > 0;
    return html`
      <div class="center">
        <main class="card">
          <h1>${t('login.setup_title')}</h1>
          <p>${t(recovery ? 'login.setup_hint_recovery' : 'login.setup_hint')}</p>
          ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
          ${textField(t('login.setup_token'), this.setupToken, (v) => (this.setupToken = v), { type: 'password' })}
          <md-filled-button
            ?disabled=${this.setupToken === '' || this.setupBusy}
            @click=${() => void this.submitSetup()}
            >${t('login.setup_action')}</md-filled-button
          >
          ${
            recovery
              ? html`<md-text-button @click=${() => (this.showSetup = false)}
                  >${t('login.setup_back')}</md-text-button
                >`
              : nothing
          }
        </main>
      </div>
    `;
  }

  private renderLogin() {
    if (this.logins !== null && (this.logins.length === 0 || (this.setupAvailable && this.showSetup)))
      return this.renderSetup();
    const code = new URLSearchParams(location.search).get('login_error');
    const failed = code !== null;
    const key = `login.error.${code}`;
    const reason = failed && t(key) !== key ? t(key) : t('login.error');
    return html`
      <div class="center">
        <main class="card">
          ${this.brand.logoUrl ? html`<img class="logo" src=${withBase(this.brand.logoUrl)} alt=${t('shell.company')} />` : nothing}
          <h1>${t('login.title')}</h1>
          <p>${t('app.tagline')}</p>
          ${failed ? html`<p class="error" role="alert">${reason}</p>` : nothing}
          ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
          <div class="logins">
            ${
              (this.logins?.length ?? 0) > 1
                ? this.logins!.map(
                    (o) =>
                      html`<md-filled-button
                        href=${withBase(`/auth/login?provider=${encodeURIComponent(o.id)}`)}
                        >${brandLogo(o.preset || 'openid', 24)}${t('login.with', { name: o.name })}</md-filled-button
                      >`,
                  )
                : html`<md-filled-button href=${withBase('/auth/login')}
                    >${t('login.action')}</md-filled-button
                  >`
            }
          </div>
          ${
            this.setupAvailable
              ? html`<md-text-button @click=${() => (this.showSetup = true)}
                  >${t('login.setup_link')}</md-text-button
                >`
              : nothing
          }
        </main>
      </div>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'averitor-app': AveritorApp;
  }
}
