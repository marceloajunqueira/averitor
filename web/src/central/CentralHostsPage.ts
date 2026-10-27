import { LitElement, html } from 'lit';
import { customElement } from 'lit/decorators.js';
import '../components/HostsPanel';

/** Servidores de ambientes na central (spec 005): cadastro, teste, estado e alertas. */
@customElement('central-hosts-page')
export class CentralHostsPage extends LitElement {
  override render() {
    return html`<hosts-panel perTenant></hosts-panel>`;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'central-hosts-page': CentralHostsPage;
  }
}
