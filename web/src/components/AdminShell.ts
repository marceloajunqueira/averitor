import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import '@material/web/button/text-button.js';
import type { Me } from '../api/client';
import type { Brand } from '../api/types';
import { withBase } from '../base';
import { t } from '../i18n';
import { icon } from './icons';
import { ALERTS_HREF as ALERTS, NAV, type NavItem } from './nav';

/**
 * Moldura do admin no padrão Material Design: menu de navegação à esquerda (fixo em telas largas, deslizante em
 * telas estreitas), barra superior com o logotipo da empresa, o sino de alertas e a pessoa logada.
 */
@customElement('admin-shell')
export class AdminShell extends LitElement {
  static override styles = css`
    :host {
      display: block;
      min-height: 100vh;
      --drawer-width: 280px;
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
      overflow-y: auto;
      padding: 12px;
      background: var(--md-sys-color-surface-container-low);
      border-right: 1px solid var(--md-sys-color-outline-variant);
      z-index: 20;
    }
    .brand {
      display: flex;
      align-items: center;
      gap: 12px;
      padding: 12px 16px 20px;
      font-size: 1.25rem;
      font-weight: 500;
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
      gap: 2px;
    }
    nav hr {
      width: 100%;
      margin: 8px 0;
      border: 0;
      border-top: 1px solid var(--md-sys-color-outline-variant);
    }
    .headline {
      padding: 8px 16px 4px;
      font-size: 0.8rem;
      font-weight: 500;
      letter-spacing: 0.04em;
      color: var(--md-sys-color-on-surface-variant);
    }
    nav a {
      display: flex;
      align-items: center;
      gap: 12px;
      height: 56px;
      padding: 0 16px;
      border-radius: 28px;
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
    .content {
      min-width: 0;
      display: flex;
      flex-direction: column;
    }
    header {
      position: sticky;
      top: 0;
      z-index: 10;
      display: flex;
      align-items: center;
      gap: 8px;
      height: 64px;
      padding: 0 16px 0 8px;
      background: var(--md-sys-color-surface-container);
      border-bottom: 1px solid var(--md-sys-color-outline-variant);
    }
    .icon-button {
      position: relative;
      display: inline-grid;
      place-items: center;
      width: 48px;
      height: 48px;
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
    .menu-button {
      display: none;
    }
    .company img {
      display: block;
      max-height: 36px;
      max-width: 160px;
      object-fit: contain;
    }
    .grow {
      flex: 1;
    }
    .who {
      color: var(--md-sys-color-on-surface-variant);
      white-space: nowrap;
      overflow: hidden;
      text-overflow: ellipsis;
      max-width: 280px;
    }
    .badge {
      position: absolute;
      top: 4px;
      right: 2px;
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
      .menu-button {
        display: inline-grid;
      }
      .scrim.open {
        display: block;
        position: fixed;
        inset: 0;
        z-index: 15;
        background: color-mix(in srgb, var(--md-sys-color-scrim) 40%, transparent);
      }
      .who {
        display: none;
      }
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
  @property() path = '/';
  @state() private drawerOpen = false;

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
    return this.path === href || this.path.startsWith(`${href}/`);
  }

  private link(item: NavItem) {
    return html`<a
      href=${withBase(item.href)}
      aria-current=${this.active(item.href) ? 'page' : 'false'}
      @click=${(e: MouseEvent) => this.go(e, item.href)}
      >${icon(item.icon)}<span>${t(item.label)}</span></a
    >`;
  }

  override render() {
    const { user } = this.me;
    return html`
      <a class="skip" href="#main" @click=${this.focusMain}>${t('a11y.skip')}</a>
      <div class="layout">
        <aside class=${this.drawerOpen ? 'open' : ''} id="drawer">
          <div class="brand"><span class="mark" aria-hidden="true">C</span>${t('app.name')}</div>
          <nav aria-label=${t('a11y.main_nav')}>
            ${NAV.map(
              (section, i) => html`
                ${i > 0 ? html`<hr />` : nothing}
                ${section.title ? html`<div class="headline" role="presentation">${t(section.title)}</div>` : nothing}
                ${section.items.map((item) => this.link(item))}
              `,
            )}
          </nav>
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
                ? html`<span class="company" title=${t('shell.company')}
                    ><img src=${withBase(this.brand.logoUrl)} alt=${t('shell.company')}
                  /></span>`
                : nothing
            }
            <span class="grow"></span>
            <a
              class="icon-button"
              href=${withBase(ALERTS)}
              aria-current=${this.active(ALERTS) ? 'page' : 'false'}
              aria-label=${this.unread > 0 ? t('alerts.unread', { n: this.unread }) : t('nav.alerts')}
              @click=${(e: MouseEvent) => this.go(e, ALERTS)}
            >
              ${icon('bell')}
              ${this.unread > 0 ? html`<span class="badge" aria-hidden="true">${this.unread > 99 ? '99+' : this.unread}</span>` : nothing}
            </a>
            <span class="who">${user.name || user.email} · ${t(`role.${user.role}`)}</span>
            <md-text-button @click=${() => this.dispatchEvent(new CustomEvent('logout'))}
              >${t('nav.logout')}</md-text-button
            >
          </header>
          <main id="main" tabindex="-1"><slot></slot></main>
        </div>
      </div>
    `;
  }
}
