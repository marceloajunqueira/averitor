import { css } from 'lit';

/** Estilos da moldura com menu lateral: o admin do tenant (AdminShell) e a central (CentralShell) usam o mesmo padrão visual. */
export const shellStyles = css`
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
