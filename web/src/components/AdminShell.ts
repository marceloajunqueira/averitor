import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import '@material/web/button/text-button.js';
import { canOperatePlatform, isAreaAdmin, type Me } from '../api/client';
import type { Brand } from '../api/types';
import { withBase } from '../base';
import { availableLocales, currentLocale, t } from '../i18n';
import { icon } from './icons';
import { ALERTS_HREF as ALERTS, SECURITY_HREF as SECURITY, navFor, type NavItem } from './nav';

/**
 * Moldura do admin no padrão Material Design: menu de navegação à esquerda (fixo em telas largas, deslizante em
 * telas estreitas) com o logotipo da empresa no topo e, embaixo, o sino de alertas, a pessoa logada e o botão de sair.
 * Em telas largas não há barra superior; nas estreitas ela só leva o botão do menu.
 */
const IMMERSIVE = /^\/(open|terminal|preview)\//;

@customElement('admin-shell')
export class AdminShell extends LitElement {
  static override styles = css`
    :host {
      display: block;
      min-height: 100vh;
      --drawer-width: 232px;
      /* altura ocupada acima do conteúdo: as páginas de tela cheia (editor, terminal) descontam isto */
      --shell-top: 0px;
      /* o menu fixo à esquerda: as páginas de tela cheia começam depois dele */
      --shell-left: var(--drawer-width);
    }
    *,
    *::before,
    *::after {
      box-sizing: border-box;
    }
    .layout {
      display: grid;
      grid-template-columns: var(--drawer-width) 1fr;
      min-height: 100vh;
    }
    aside {
      position: sticky;
      top: 0;
      align-self: start;
      height: 100vh;
      display: flex;
      flex-direction: column;
      overflow: hidden;
      padding: 12px 8px 8px;
      background: var(--md-sys-color-surface-container-low);
      border-right: 1px solid var(--md-sys-color-outline-variant);
      z-index: 20;
    }
    .brand {
      display: flex;
      align-items: center;
      justify-content: center;
      gap: 10px;
      padding: 8px;
      font-size: 1.1rem;
      font-weight: 500;
    }
    .brand img {
      display: block;
      max-height: 80px;
      max-width: 100%;
      object-fit: contain;
    }
    .mark {
      display: inline-grid;
      place-items: center;
      width: 32px;
      height: 32px;
      border-radius: 8px;
      background: var(--md-sys-color-primary-container);
      color: var(--md-sys-color-on-primary-container);
      font-weight: 700;
    }
    nav {
      display: grid;
      align-content: start;
      gap: 2px;
      flex: 1;
      min-height: 0;
      overflow-y: auto;
    }
    nav hr {
      width: 100%;
      margin: 8px 0;
      border: 0;
      border-top: 1px solid var(--md-sys-color-outline-variant);
    }
    .headline {
      padding: 8px 12px 4px;
      font-size: 0.75rem;
      font-weight: 500;
      letter-spacing: 0.04em;
      color: var(--md-sys-color-on-surface-variant);
    }
    nav a {
      display: flex;
      align-items: center;
      gap: 10px;
      height: 44px;
      padding: 0 12px;
      border-radius: 22px;
      font-size: 0.875rem;
      text-decoration: none;
      color: var(--md-sys-color-on-surface-variant);
    }
    nav a:hover {
      background: color-mix(in srgb, var(--md-sys-color-on-surface) 8%, transparent);
    }
    nav a[aria-current='page'] {
      background: var(--md-sys-color-secondary-container);
      color: var(--md-sys-color-on-secondary-container);
      font-weight: 500;
    }
    nav a .chip-count {
      margin-left: auto;
      min-width: 20px;
      padding: 0 7px;
      border-radius: 10px;
      background: var(--md-sys-color-error);
      color: var(--md-sys-color-on-error);
      font-size: 0.75rem;
      font-weight: 500;
      line-height: 20px;
      text-align: center;
    }
    .content {
      min-width: 0;
      display: flex;
      flex-direction: column;
    }
    header {
      position: sticky;
      top: 0;
      z-index: 10;
      display: none;
      align-items: center;
      gap: 8px;
      height: 56px;
      padding: 0 16px 0 8px;
      background: var(--md-sys-color-surface-container);
      border-bottom: 1px solid var(--md-sys-color-outline-variant);
    }
    header .title {
      font-weight: 500;
    }
    .icon-button {
      position: relative;
      display: inline-grid;
      place-items: center;
      width: 40px;
      height: 40px;
      border: 0;
      border-radius: 50%;
      background: none;
      color: var(--md-sys-color-on-surface-variant);
      cursor: pointer;
      text-decoration: none;
    }
    .icon-button:hover,
    .icon-button[aria-current='page'] {
      background: color-mix(in srgb, var(--md-sys-color-on-surface) 8%, transparent);
    }
    .company img {
      display: block;
      max-height: 32px;
      max-width: 160px;
      object-fit: contain;
    }
    .account {
      display: grid;
      gap: 4px;
      padding: 8px 4px 0;
      border-top: 1px solid var(--md-sys-color-outline-variant);
    }
    .person {
      display: flex;
      align-items: center;
      gap: 8px;
    }
    .person .text {
      min-width: 0;
      flex: 1;
      display: grid;
    }
    .person .name {
      font-size: 0.85rem;
      font-weight: 500;
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
    }
    .person .role {
      font-size: 0.75rem;
      color: var(--md-sys-color-on-surface-variant);
    }
    .lang {
      flex: none;
      padding: 4px 6px;
      border: 1px solid var(--md-sys-color-outline-variant);
      border-radius: 8px;
      background: var(--md-sys-color-surface-container);
      color: var(--md-sys-color-on-surface);
      font: inherit;
      font-size: 0.75rem;
      cursor: pointer;
    }
    .signout {
      justify-self: start;
    }
    .mini {
      padding: 0 8px 4px;
      font-size: 0.65rem;
      letter-spacing: 0.06em;
      color: var(--md-sys-color-on-surface-variant);
    }
    .badge {
      position: absolute;
      top: 2px;
      right: 0;
      min-width: 18px;
      padding: 0 5px;
      border-radius: 9px;
      background: var(--md-sys-color-error);
      color: var(--md-sys-color-on-error);
      font-size: 0.7rem;
      line-height: 18px;
      text-align: center;
    }
    .skip {
      position: absolute;
      left: -999px;
      top: 8px;
      padding: 8px 16px;
      background: var(--md-sys-color-primary);
      color: var(--md-sys-color-on-primary);
      border-radius: 8px;
      z-index: 40;
    }
    .skip:focus {
      left: 8px;
    }
    main {
      width: 100%;
      padding: 24px;
      max-width: 1440px;
      margin: 0 auto;
      outline: none;
    }
    .scrim {
      display: none;
    }
    @media (max-width: 839px) {
      :host {
        --shell-top: 56px;
        --shell-left: 0px;
      }
      header {
        display: flex;
      }
      .layout {
        grid-template-columns: 1fr;
      }
      aside {
        position: fixed;
        inset: 0 auto 0 0;
        width: min(var(--drawer-width), 85vw);
        transform: translateX(-100%);
        transition: transform 200ms ease;
        border-radius: 0 16px 16px 0;
        visibility: hidden;
      }
      aside.open {
        transform: none;
        visibility: visible;
      }
      .scrim.open {
        display: block;
        position: fixed;
        inset: 0;
        z-index: 15;
        background: color-mix(in srgb, var(--md-sys-color-scrim) 40%, transparent);
      }
    }
    :host([immersive]) {
      --shell-top: 0px;
      --shell-left: 0px;
    }
    :host([immersive]) aside,
    :host([immersive]) header,
    :host([immersive]) .scrim {
      display: none;
    }
    :host([immersive]) .layout {
      grid-template-columns: 1fr;
    }
    @media (prefers-reduced-motion: reduce) {
      aside {
        transition: none;
      }
    }
  `;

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
