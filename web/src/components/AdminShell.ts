import { LitElement, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import '@material/web/button/text-button.js';
import { canOperatePlatform, isAreaAdmin, type Me } from '../api/client';
import type { Brand } from '../api/types';
import { withBase } from '../base';
import { availableLocales, currentLocale, t } from '../i18n';
import { icon } from './icons';
import { shellStyles } from './shell-styles';
import { ALERTS_HREF as ALERTS, SECURITY_HREF as SECURITY, navFor, type NavItem } from './nav';

/**
 * Moldura do admin no padrão Material Design: menu de navegação à esquerda (fixo em telas largas, deslizante em
 * telas estreitas) com o logotipo da empresa no topo e, embaixo, o sino de alertas, a pessoa logada e o botão de sair.
 * Em telas largas não há barra superior; nas estreitas ela só leva o botão do menu.
 */
const IMMERSIVE = /^\/(open|terminal|preview)\//;

@customElement('admin-shell')
export class AdminShell extends LitElement {
  static override styles = shellStyles;

  @property({ attribute: false }) brand: Brand = { primaryColor: '' };
  @property({ attribute: false }) me!: Me;
  @property({ type: Number }) unread = 0;
  /** Vulnerabilidades em aberto, mostradas como chip vermelho no item Segurança. */
  @property({ type: Number }) securityCount = 0;
  @property() path = '/';
  /** Idioma atual; muda a cada troca para o menu se redesenhar com os textos novos. */
  @property() locale = '';
  @state() private drawerOpen = false;

  /** Editor, terminal e pré-visualização usam a tela toda: sem menu, só o conteúdo da própria página. */
  private get immersive(): boolean {
    return IMMERSIVE.test(this.path);
  }

  override willUpdate(): void {
    this.toggleAttribute('immersive', this.immersive);
  }

  private focusMain(e: Event): void {
    e.preventDefault();
    this.renderRoot.querySelector<HTMLElement>('main')?.focus();
  }

  private go(e: MouseEvent, href: string): void {
    e.preventDefault();
    this.drawerOpen = false;
    this.dispatchEvent(new CustomEvent('go', { detail: href }));
  }

  private readonly onKey = (e: KeyboardEvent) => {
    if (e.key === 'Escape' && this.drawerOpen) {
      this.drawerOpen = false;
      this.renderRoot.querySelector<HTMLElement>('.menu-button')?.focus();
    }
  };

  override connectedCallback(): void {
    super.connectedCallback();
    window.addEventListener('keydown', this.onKey);
  }

  override disconnectedCallback(): void {
    window.removeEventListener('keydown', this.onKey);
    super.disconnectedCallback();
  }

  /** Depois de trocar de página, leva o foco ao conteúdo (leitores de tela e teclado). */
  override updated(changed: Map<string, unknown>): void {
    // só depois de uma troca de página: no primeiro carregamento o foco continua no início (link de pular, menu)
    if (changed.has('path') && changed.get('path') !== undefined)
      this.renderRoot.querySelector<HTMLElement>('main')?.focus({ preventScroll: true });
  }

  private active(href: string): boolean {
    // a página inicial do user é a lista dos apps dele; a do admin de área, a lista de apps da área
    const home = isAreaAdmin(this.me) ? '/admin/apps' : '/my';
    const path = this.me.user.role !== 'admin' && this.path === '/' ? home : this.path;
    return path === href || path.startsWith(`${href}/`);
  }

  private link(item: NavItem) {
    const count = item.href === SECURITY ? this.securityCount : 0;
    return html`<a
      href=${withBase(item.href)}
      aria-current=${this.active(item.href) ? 'page' : 'false'}
      @click=${(e: MouseEvent) => this.go(e, item.href)}
      >${icon(item.icon, 20)}<span>${t(item.label)}</span>${
        count > 0
          ? html`<span class="chip-count" role="status" aria-label=${t('nav.security_count', { n: count })}
              >${count > 99 ? '99+' : count}</span
            >`
          : nothing
      }</a
    >`;
  }

  private brandMark() {
    return this.brand.logoUrl
      ? html`<img src=${withBase(this.brand.logoUrl)} alt=${t('shell.company')} />`
      : html`<span class="mark" aria-hidden="true">C</span>${t('app.name')}`;
  }

  /** Seletor do idioma do sistema; a escolha vai para a aplicação, que a grava no perfil da pessoa. */
  private languagePicker() {
    const current = currentLocale();
    return html`<select
      class="lang"
      aria-label=${t('shell.language')}
      title=${t('shell.language')}
      @change=${(e: Event) =>
        this.dispatchEvent(new CustomEvent('language', { detail: (e.target as HTMLSelectElement).value }))}
    >
      ${availableLocales().map(
        (l) =>
          html`<option value=${l} title=${t(`settings.language.${l}`)} ?selected=${l === current}>
            ${t(`language.short.${l}`)}
          </option>`,
      )}
    </select>`;
  }

  override render() {
    const { user } = this.me;
    return html`
      <a class="skip" href="#main" @click=${this.focusMain}>${t('a11y.skip')}</a>
      <div class="layout">
        <aside class=${this.drawerOpen ? 'open' : ''} id="drawer">
          <div class="brand">${this.brandMark()}</div>
          <nav aria-label=${t('a11y.main_nav')}>
            ${navFor(user.role, isAreaAdmin(this.me)).map(
              (section, i) => html`
                ${i > 0 ? html`<hr />` : nothing}
                ${section.title ? html`<div class="headline" role="presentation">${t(section.title)}</div>` : nothing}
                ${section.items.filter((item) => !item.platformOnly || canOperatePlatform(this.me)).map((item) => this.link(item))}
              `,
            )}
          </nav>
          <div class="account">
            <div class="person">
              ${
                user.role === 'admin'
                  ? html`<a
                      class="icon-button"
                      href=${withBase(ALERTS)}
                      aria-current=${this.active(ALERTS) ? 'page' : 'false'}
                      aria-label=${this.unread > 0 ? t('alerts.unread', { n: this.unread }) : t('nav.alerts')}
                      @click=${(e: MouseEvent) => this.go(e, ALERTS)}
                    >
                      ${icon('bell', 22)}
                      ${this.unread > 0 ? html`<span class="badge" aria-hidden="true">${this.unread > 99 ? '99+' : this.unread}</span>` : nothing}
                    </a>`
                  : nothing
              }
              <span class="text">
                <span class="name">${user.name || user.email}</span>
                <span class="role">${t(isAreaAdmin(this.me) ? 'role.area_admin' : `role.${user.role}`)}</span>
              </span>
              ${this.languagePicker()}
            </div>
            <md-text-button
              class="signout"
              @click=${() => this.dispatchEvent(new CustomEvent('logout'))}
              >${t('nav.logout')}</md-text-button
            >
            <span class="mini">${t('app.name')}</span>
          </div>
        </aside>
        <div
          class="scrim ${this.drawerOpen ? 'open' : ''}"
          @click=${() => (this.drawerOpen = false)}
        ></div>
        <div class="content">
          <header>
            <button
              class="icon-button menu-button"
              aria-label=${t('a11y.open_menu')}
              aria-controls="drawer"
              aria-expanded=${this.drawerOpen ? 'true' : 'false'}
              @click=${() => (this.drawerOpen = !this.drawerOpen)}
            >
              ${icon('menu')}
            </button>
            ${
              this.brand.logoUrl
                ? html`<span class="company"
                    ><img src=${withBase(this.brand.logoUrl)} alt=${t('shell.company')}
                  /></span>`
                : html`<span class="title">${t('app.name')}</span>`
            }
          </header>
          <main id="main" tabindex="-1"><slot></slot></main>
        </div>
      </div>
    `;
  }
}
