import { LitElement, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { errorMessage, get, type Me } from '../api/client';
import type { MyApp } from '../api/types';
import '../components/PublicationPanel';
import { icon } from '../components/icons';
import { pageStyles } from '../components/ui';
import { t } from '../i18n';
import { navigate, registerRoute } from '../router';

/** Gestão da publicação de um app: o admin vê tudo; o membro liberado também define o acesso, menos tornar o app público (o servidor confere). */
@customElement('app-publication-page')
export class AppPublicationPage extends LitElement {
  static override styles = pageStyles;

  @property({ attribute: false }) params: Record<string, string> = {};
  @property({ attribute: false }) me?: Me;
  @state() private name = '';
  @state() private error = '';

  override connectedCallback(): void {
    super.connectedCallback();
    void this.loadName();
  }

  private async loadName(): Promise<void> {
    try {
      const apps = await get<MyApp[]>('/api/v1/my/apps');
      this.name = apps.find((a) => a.id === this.params.id)?.name ?? '';
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  override render() {
    const admin = this.me?.user.role === 'admin';
    return html`
      <div class="toolbar">
        <md-text-button @click=${() => navigate(admin ? '/admin/apps' : '/my')}
          ><span slot="icon">${icon('back', 18)}</span>${t('publication.back')}</md-text-button
        >
      </div>
      <h1>${t('publication.title')}${this.name ? html`: ${this.name}` : nothing}</h1>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      <publication-panel .appId=${this.params.id ?? ''}></publication-panel>
    `;
  }
}

registerRoute({ pattern: '/apps/:id/publication', tag: 'app-publication-page' });
