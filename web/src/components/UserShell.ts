import { LitElement, css, html } from 'lit';
import { customElement, property } from 'lit/decorators.js';
import '@material/web/button/text-button.js';
import type { Me } from '../api/client';
import type { Brand } from '../api/types';
import { withBase } from '../base';
import { t } from '../i18n';

/** Moldura simples do user: só o logotipo da empresa (ou o nome do Craftero, se ainda não há logotipo). */
@customElement('user-shell')
export class UserShell extends LitElement {
  static override styles = css`
    :host {
      display: block;
      min-height: 100vh;
      /* altura da barra do topo: as páginas de tela cheia (editor, terminal) descontam isto */
      --shell-top: 65px;
    }
    header {
      display: flex;
      align-items: center;
      gap: 16px;
      padding: 12px 24px;
      background: var(--md-sys-color-surface-container);
      border-bottom: 1px solid var(--md-sys-color-outline-variant);
    }
    .logo img {
      max-height: 36px;
      max-width: 180px;
      object-fit: contain;
      display: block;
    }
    .logo span {
      font-size: 1.25rem;
      font-weight: 500;
    }
    .grow {
      flex: 1;
    }
    .who {
      color: var(--md-sys-color-on-surface-variant);
    }
    :host([immersive]) {
      --shell-top: 0px;
    }
    :host([immersive]) header {
      display: none;
    }
    .skip {
      position: absolute;
      left: -999px;
      top: 8px;
      padding: 8px 16px;
      background: var(--md-sys-color-primary);
      color: var(--md-sys-color-on-primary);
      border-radius: 8px;
      z-index: 10;
    }
    .skip:focus {
      left: 8px;
    }
    main {
      padding: 24px;
      max-width: 1200px;
      margin: 0 auto;
      outline: none;
    }
  `;

  @property({ attribute: false }) brand: Brand = { primaryColor: '' };
  @property({ attribute: false }) me!: Me;
  @property() path = '/';

  override willUpdate(): void {
    // editor e terminal usam a tela toda: sem a barra do topo, só o cabeçalho discreto da própria página
    this.toggleAttribute('immersive', /^\/(open|terminal)\//.test(this.path));
  }

  override updated(changed: Map<string, unknown>): void {
    // só depois de uma troca de página: no primeiro carregamento o foco continua no início (link de pular, menu)
    if (changed.has('path') && changed.get('path') !== undefined)
      this.renderRoot.querySelector<HTMLElement>('main')?.focus({ preventScroll: true });
  }

  override render() {
    const { user } = this.me;
    return html`
      <a
        class="skip"
        href="#main"
        @click=${(e: Event) => {
          e.preventDefault();
          this.renderRoot.querySelector<HTMLElement>('main')?.focus();
        }}
        >${t('a11y.skip')}</a
      >
      <header>
        <span class="logo">
          ${this.brand.logoUrl ? html`<img src=${withBase(this.brand.logoUrl)} alt=${t('shell.company')} />` : html`<span>${t('app.name')}</span>`}
        </span>
        <span class="grow"></span>
        <span class="who">${user.name || user.email}</span>
        <md-text-button @click=${() => this.dispatchEvent(new CustomEvent('logout'))}
          >${t('nav.logout')}</md-text-button
        >
      </header>
      <main id="main" tabindex="-1"><slot></slot></main>
    `;
  }
}
