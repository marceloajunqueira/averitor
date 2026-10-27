import { LitElement, html } from 'lit';
import { customElement } from 'lit/decorators.js';
import '../components/HostsPanel';
import { registerRoute } from '../router';

/** Servidores de ambientes na operação do admin da instalação (standalone). */
@customElement('hosts-page')
export class HostsPage extends LitElement {
  override render() {
    return html`<hosts-panel></hosts-panel>`;
  }
}

registerRoute({ pattern: '/admin/hosts', tag: 'hosts-page', adminOnly: true });

declare global {
  interface HTMLElementTagNameMap {
    'hosts-page': HostsPage;
  }
}
