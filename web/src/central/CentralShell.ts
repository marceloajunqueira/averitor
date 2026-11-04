import { LitElement, html } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import '@material/web/button/text-button.js';
import { icon, type IconName } from '../components/icons';
import { shellStyles } from '../components/shell-styles';
import { availableLocales, currentLocale, t } from '../i18n';

/** Seções da central, na ordem do menu. */
export const CENTRAL_NAV: { id: string; icon: IconName }[] = [
  { id: 'tenants', icon: 'group' },
  { id: 'operations', icon: 'speed' },
  { id: 'hosts', icon: 'server' },
  { id: 'backup', icon: 'backup' },
  { id: 'super-admins', icon: 'person' },
  { id: 'audit', icon: 'history' },
  { id: 'login', icon: 'key' },
];

/**
 * Moldura da central no mesmo padrão do menu dos tenants (AdminShell): menu à esquerda, fixo em telas largas e deslizante nas
 * estreitas, com a pessoa, o idioma e o sair no rodapé. As rotas são por hash (#/tenants…), então os itens são âncoras comuns.
 */
@customElement('central-shell')
export class CentralShell extends LitElement {
  static override styles = shellStyles;

  /** Seção atual (um dos ids de CENTRAL_NAV). */
  @property() current = 'tenants';
  @property() email = '';
  /** Idioma em uso: mudar a propriedade refaz os textos do menu (t() não é reativo). */
  @property() locale = '';
  @state() private drawerOpen = false;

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

  /** Depois de trocar de seção, leva o foco ao conteúdo. */
  protected override updated(changed: Map<string, unknown>): void {
    if (changed.has('current') && changed.get('current') !== undefined)
      this.renderRoot.querySelector<HTMLElement>('main')?.focus({ preventScroll: true });
  }

  private focusMain(e: Event): void {
    e.preventDefault();
    this.renderRoot.querySelector<HTMLElement>('main')?.focus();
  }

  private languagePicker() {
    const current = currentLocale();
    return html`<select
      class="lang"
      aria-label=${t('shell.language')}
      title=${t('shell.language')}
      @change=${(e: Event) => this.dispatchEvent(new CustomEvent('language', { detail: (e.target as HTMLSelectElement).value }))}
    >
      ${availableLocales().map(
        (l) => html`<option value=${l} title=${t(`settings.language.${l}`)} ?selected=${l === current}>${t(`language.short.${l}`)}</option>`,
      )}
    </select>`;
  }

  override render() {
    return html`
      <a class="skip" href="#main" @click=${this.focusMain}>${t('a11y.skip')}</a>
      <div class="layout">
        <aside class=${this.drawerOpen ? 'open' : ''} id="drawer">
          <div class="brand"><span class="mark" aria-hidden="true">A</span>${t('central.name')}</div>
          <nav aria-label=${t('central.nav')}>
            ${CENTRAL_NAV.map(
              (n) => html`<a
                href=${`#/${n.id}`}
                aria-current=${this.current === n.id ? 'page' : 'false'}
                @click=${() => (this.drawerOpen = false)}
                >${icon(n.icon, 20)}<span>${t(`central.nav.${n.id}`)}</span></a
              >`,
            )}
          </nav>
          <div class="account">
            <div class="person">
              <span class="text">
                <span class="name">${this.email}</span>
                <span class="role">${t('central.role')}</span>
              </span>
              ${this.languagePicker()}
            </div>
            <md-text-button class="signout" @click=${() => this.dispatchEvent(new CustomEvent('logout'))}>${t('central.logout')}</md-text-button>
            <span class="mini">${t('app.name')}</span>
          </div>
        </aside>
        <div class="scrim ${this.drawerOpen ? 'open' : ''}" @click=${() => (this.drawerOpen = false)}></div>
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
            <span class="title">${t('central.name')}</span>
          </header>
          <main id="main" tabindex="-1"><slot></slot></main>
        </div>
      </div>
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-shell': CentralShell;
  }
}
