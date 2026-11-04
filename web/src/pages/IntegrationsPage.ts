import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, api, del, errorMessage, get, post } from '../api/client';
import type { Connection, ConnectionKind } from '../api/types';
import { withBase } from '../base';
import { brandLogo, brandName } from '../components/BrandLogo';
import { pageStyles, selectField, tabStyles, textField } from '../components/ui';
import { t } from '../i18n';
import { registerRoute } from '../router';
import {
  CATALOG,
  CATEGORIES,
  buildPayload,
  githubRegisterPath,
  initialValues,
  integrationOf,
  isVisible,
  missingField,
  usesManifest,
  type Field,
  type Integration,
  type Values,
} from './integrations-catalog';

interface Draft {
  integration: Integration;
  /** Id da conexão que está sendo editada; vazio ao criar. */
  id: string;
  name: string;
  values: Values;
  /** Configuração atual da conexão (preservada ao salvar). */
  current: Record<string, unknown>;
}

/** Campos que o servidor aponta como inválidos, com o rótulo de cada um. */
const FIELD_LABELS: Record<string, string> = {
  domainSuffix: 'integrations.field.domain_suffix',
  gatewayUpstream: 'integrations.field.gateway_upstream',
  issuer: 'integrations.field.issuer',
  clientId: 'integrations.field.client_id',
  allowedEmailDomains: 'integrations.field.allowed_domains',
  appId: 'integrations.field.app_id',
  installationId: 'integrations.field.installation_id',
  ownerType: 'integrations.field.github_org',
  org: 'integrations.field.github_org',
  baseUrl: 'integrations.field.github_url',
  accountId: 'integrations.field.account_id',
  sessionDuration: 'integrations.field.session_duration',
  folderId: 'integrations.field.folder_id',
  endpoint: 'integrations.field.s3_endpoint',
  region: 'integrations.field.s3_region',
  bucket: 'integrations.field.s3_bucket',
  prefix: 'integrations.field.s3_prefix',
  accessKeyId: 'integrations.field.s3_access_key',
};

/** Integrações: catálogo de serviços por categoria (origem do código, destino de publicação e provedores de login). */
@customElement('integrations-page')
export class IntegrationsPage extends LitElement {
  static override styles = [
    pageStyles,
    tabStyles,
    css`
      h2.section {
        margin: 24px 0 12px;
      }
      .grid {
        display: grid;
        grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
        gap: 16px;
      }
      .tile {
        display: grid;
        justify-items: start;
        gap: 8px;
        padding: 20px;
        text-align: left;
        font: inherit;
        color: inherit;
        cursor: pointer;
        border: 1px solid var(--md-sys-color-outline-variant);
        border-radius: var(--averitor-radius);
        background: var(--md-sys-color-surface-container);
        transition:
          background 120ms ease,
          border-color 120ms ease;
      }
      .tile:hover {
        background: var(--md-sys-color-surface-container-high);
        border-color: var(--md-sys-color-primary);
      }
      .tile-name {
        font-size: 1.1rem;
        font-weight: 500;
      }
      .tile-desc {
        color: var(--md-sys-color-on-surface-variant);
        font-size: 0.9rem;
      }
      .card header h2 {
        font-size: 1.1rem;
      }
      .formhead {
        display: flex;
        align-items: center;
        gap: 16px;
        margin-bottom: 16px;
      }
      .formhead h2 {
        font-size: 1.4rem;
      }
      .info {
        padding: 12px 16px;
        border-radius: 12px;
        background: var(--md-sys-color-surface-container-high);
        color: var(--md-sys-color-on-surface-variant);
        font-size: 0.9rem;
        overflow-wrap: anywhere;
      }
      .info code {
        color: var(--md-sys-color-on-surface);
        user-select: all;
      }
      @media (prefers-reduced-motion: reduce) {
        .tile {
          transition: none;
        }
      }
    `,
  ];

  /** Rotas das conexões: o portal usa /api/v1/connections; a central, as do backup dela. */
  @property({ attribute: 'api-base' }) apiBase = '/api/v1/connections';
  /** Retorno do Google (URI de redirecionamento a cadastrar no Google Cloud). */
  @property({ attribute: 'callback-path' }) callbackPath = '/api/v1/google-drive/callback';
  /** Limita o catálogo a um tipo (na central, só backup) e dispensa título e abas. */
  @property({ attribute: 'only-kind' }) onlyKind: ConnectionKind | '' = '';

  @state() private list: Connection[] = [];
  @state() private tab = 0;
  @state() private draft: Draft | null = null;
  @state() private error = '';
  @state() private notice = '';
  @state() private testing = '';
  @state() private busy = false;
  @state() private loading = true;

  override connectedCallback(): void {
    super.connectedCallback();
    this.readReturnFromGitHub();
    void this.load();
  }

  /** O GitHub volta para esta tela depois de instalar o App, e o servidor volta com erro se o registro falhar. */
  private readReturnFromGitHub(): void {
    const q = new URLSearchParams(location.search);
    if (q.get('github_installed')) this.notice = t('integrations.github_installed');
    if (q.get('github_app') === 'error') this.error = t('integrations.github_app_error');
    if (q.get('google_drive') === 'connected') this.notice = t('integrations.google_connected');
    if (q.get('google_drive') === 'error') this.error = t('integrations.google_error');
    if (q.has('google_drive')) this.tab = this.categories().indexOf('backup');
    if (q.has('github_installed') || q.has('github_app') || q.has('google_drive'))
      history.replaceState(null, '', location.pathname + location.hash);
  }

  private async load(): Promise<void> {
    try {
      this.list = await get<Connection[]>(this.apiBase);
      this.dispatchEvent(new CustomEvent('connections-changed', { detail: this.list }));
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private categories(): readonly ConnectionKind[] {
    return this.onlyKind ? [this.onlyKind] : CATEGORIES;
  }

  private category(): ConnectionKind {
    return this.categories()[this.tab] ?? this.categories()[0]!;
  }

  private startNew(i: Integration): void {
    this.error = '';
    this.notice = '';
    this.draft = {
      integration: i,
      id: '',
      name: brandName(i.logo),
      values: initialValues(i),
      current: {},
    };
  }

  private startEdit(c: Connection): void {
    const i = integrationOf(c);
    this.error = '';
    this.notice = '';
    this.draft = {
      integration: i,
      id: c.id,
      name: c.name,
      values: initialValues(i, c),
      current: { ...c.config },
    };
  }

  private setValue(key: string, value: string): void {
    const d = this.draft;
    if (!d) return;
    const values = { ...d.values, [key]: value };
    if (key === 'authMode' || key === 'mode') values.credentials = ''; // o segredo de um modo não serve ao outro
    this.draft = { ...d, values };
  }

  private fieldError(e: unknown): string {
    if (
      e instanceof ApiError &&
      e.code === 'connection.invalid' &&
      typeof e.params.field === 'string'
    ) {
      const label = FIELD_LABELS[e.params.field];
      if (label) return t('error.connection.invalid_field', { field: t(label) });
    }
    return errorMessage(e);
  }

  /** Salva a conexão; com login, segue para a autorização do Google (a navegação sai da SPA e volta a esta tela). */
  private async save(login = false): Promise<void> {
    const d = this.draft;
    if (!d) return;
    const { config, credentials } = buildPayload(d.integration, d.values, d.current);
    this.busy = true;
    try {
      let saved: Connection;
      if (d.id) {
        saved = await api<Connection>('PATCH', `${this.apiBase}/${d.id}`, {
          name: d.name,
          config,
          credentials,
        });
      } else {
        saved = await post<Connection>(this.apiBase, {
          kind: d.integration.category,
          provider: d.integration.provider,
          name: d.name,
          config,
          credentials,
        });
      }
      this.draft = null;
      this.error = '';
      if (login) {
        this.googleLogin(saved.id);
        return;
      }
      await this.load();
    } catch (e) {
      this.error = this.fieldError(e);
    } finally {
      this.busy = false;
    }
  }

  private googleLogin(id: string): void {
    location.assign(withBase(`${this.apiBase}/${id}/google/authorize`));
  }

  private async test(c: Connection): Promise<void> {
    this.testing = c.id;
    try {
      await post(`${this.apiBase}/${c.id}/test`);
      this.error = '';
    } catch (e) {
      this.error = this.fieldError(e);
    } finally {
      this.testing = '';
      await this.load();
    }
  }

  private async destroy(c: Connection): Promise<void> {
    if (!confirm(t('integrations.delete_confirm', { name: c.name }))) return;
    try {
      await del(`${this.apiBase}/${c.id}`);
      await this.load();
    } catch (e) {
      this.error = errorMessage(e);
    }
  }

  override render() {
    if (this.loading) return html`<p class="muted">${t('app.loading')}</p>`;
    return html`
      ${
        this.onlyKind
          ? nothing
          : html`<h1>${t('integrations.title')}</h1>
              <p class="hint">${t('integrations.hint')}</p>`
      }
      ${this.notice ? html`<p class="ok" role="status">${this.notice}</p>` : nothing}
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.draft ? this.renderForm(this.draft) : this.renderCatalog()}
    `;
  }

  /** Setas, Home e End trocam de aba (padrão WAI-ARIA de abas). */
  private readonly tabKey = (e: KeyboardEvent): void => {
    const cats = this.categories();
    const last = cats.length - 1;
    const next = { ArrowRight: this.tab + 1, ArrowLeft: this.tab - 1, Home: 0, End: last }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    this.tab = (next + cats.length) % cats.length;
    void this.updateComplete.then(() =>
      this.renderRoot.querySelector<HTMLElement>(`#tab-${this.category()}`)?.focus(),
    );
  };

  private renderCatalog() {
    const kind = this.category();
    const connected = this.list.filter((c) => c.kind === kind);
    return html`
      ${
        this.onlyKind
          ? nothing
          : html`<div
              class="tabs"
              role="tablist"
              aria-label=${t('integrations.title')}
              @keydown=${this.tabKey}
            >
              ${CATEGORIES.map(
                (k, i) =>
                  html`<button
                    role="tab"
                    id=${`tab-${k}`}
                    aria-selected=${this.tab === i ? 'true' : 'false'}
                    aria-controls="panel"
                    tabindex=${this.tab === i ? '0' : '-1'}
                    @click=${() => (this.tab = i)}
                  >
                    ${t(`integrations.category.${k}`)}
                  </button>`,
              )}
            </div>`
      }
      <div role="tabpanel" id="panel" aria-labelledby=${`tab-${kind}`}>
        <p class="hint">${t(`integrations.category_hint.${kind}`)}</p>
        ${
          connected.length > 0
            ? html`<h2 class="section">${t('integrations.connected')}</h2>
                ${connected.map((c) => this.renderConnection(c))}`
            : nothing
        }
        <h2 class="section">${t('integrations.available')}</h2>
        <div class="grid">
          ${CATALOG.filter((i) => i.category === kind).map(
            (i) =>
              html`<button class="tile" @click=${() => this.startNew(i)}>
                ${brandLogo(i.logo, 48)}
                <span class="tile-name">${brandName(i.logo)}</span>
                <span class="tile-desc">${t(i.desc)}</span>
              </button>`,
          )}
        </div>
      </div>
    `;
  }

  private renderConnection(c: Connection) {
    const i = integrationOf(c);
    const cfg = c.config as {
      baseUrl?: string;
      issuer?: string;
      org?: string;
      domainSuffix?: string;
      allowedEmailDomains?: string[];
      authMode?: string;
      enabled?: boolean;
      mode?: string;
      endpoint?: string;
      bucket?: string;
      prefix?: string;
      connected?: boolean;
      account?: string;
    };
    const googleLogin = c.kind === 'backup' && cfg.mode === 'google';
    const where =
      c.kind === 'backup' && c.provider === 's3'
        ? `${cfg.endpoint || 'AWS S3'} · ${cfg.bucket}${cfg.prefix ? `/${cfg.prefix}` : ''}`
        : (cfg.issuer ?? cfg.baseUrl ?? '');
    const domains = cfg.allowedEmailDomains ?? [];
    return html`
      <div class="card">
        <header>
          ${brandLogo(i.logo, 40)}
          <h2 class="grow">${c.name}</h2>
          ${
            c.kind === 'repo' && c.provider === 'github'
              ? html`<span class="chip"
                  >${t(cfg.authMode === 'app' ? 'integrations.auth.app_short' : 'integrations.auth.token_short')}</span
                >`
              : nothing
          }
          ${
            c.kind === 'identity' && cfg.enabled === false
              ? html`<span class="chip warn">${t('integrations.enabled.off')}</span>`
              : nothing
          }
          ${
            googleLogin
              ? cfg.connected
                ? html`<span class="chip ok"
                    >${t('integrations.google_connected_as', { account: cfg.account || '—' })}</span
                  >`
                : html`<span class="chip warn">${t('integrations.google_login_missing')}</span>`
              : html`<span class="chip ${c.credentialsSet ? '' : 'warn'}"
                  >${c.credentialsSet ? t('integrations.credentials_set') : t('integrations.credentials_missing')}</span
                >`
          }
        </header>
        ${where ? html`<span class="muted">${where}</span>` : nothing}
        ${cfg.org ? html`<span class="muted">${t('integrations.field.github_org')}: ${cfg.org}</span>` : nothing}
        ${cfg.domainSuffix ? html`<span class="muted">${t('integrations.apps_at', { example: `nome${cfg.domainSuffix.startsWith('-') ? '' : '.'}${cfg.domainSuffix}` })}</span>` : nothing}
        ${
          c.kind === 'identity'
            ? html`<span class="muted"
                >${domains.length > 0 ? t('integrations.only_domains', { domains: domains.join(', ') }) : t('integrations.any_domain')}</span
              >`
            : nothing
        }
        ${
          c.lastTestedAt
            ? html`<span class=${c.lastTestOk ? 'ok' : 'error'}
                >${c.lastTestOk ? t('integrations.test_ok') : t('integrations.test_failed')}</span
              >`
            : nothing
        }
        <div class="toolbar">
          ${
            googleLogin
              ? html`<md-filled-button @click=${() => this.googleLogin(c.id)}
                  >${cfg.connected ? t('integrations.google_relogin') : t('integrations.google_login')}</md-filled-button
                >`
              : nothing
          }
          <md-outlined-button ?disabled=${this.testing === c.id} @click=${() => void this.test(c)}
            >${t('integrations.test')}</md-outlined-button
          >
          <md-outlined-button @click=${() => this.startEdit(c)}
            >${t('common.edit')}</md-outlined-button
          >
          <md-text-button @click=${() => void this.destroy(c)}
            >${t('common.delete')}</md-text-button
          >
        </div>
      </div>
    `;
  }

  private renderField(d: Draft, f: Field) {
    const v = d.values[f.key] ?? '';
    const editing = d.id !== '';
    const label = t(f.label);
    if (f.type === 'select') {
      return selectField(
        label,
        v,
        (f.options ?? [])
          .filter(([val]) => !editing || !f.createOnly?.includes(val))
          .map(([val, key]) => [val, t(key)] as [string, string]),
        (nv) => this.setValue(f.key, nv),
      );
    }
    const secret = f.key === 'credentials';
    const hint = [f.hint ? t(f.hint) : '', secret && editing ? t('integrations.secret_keep') : '']
      .filter(Boolean)
      .join(' ');
    return textField(label, v, (nv) => this.setValue(f.key, nv), {
      type: f.type ?? 'text',
      rows: f.type === 'textarea' ? 6 : 1,
      placeholder: f.placeholder ?? '',
      supporting: hint,
    });
  }

  private renderGuide(d: Draft) {
    const { integration: i, values: v } = d;
    if (usesManifest(i, v)) {
      return html`<div class="info">
        <p>${t('integrations.github_manifest_intro')}</p>
        <ol>
          <li>${t('integrations.github_manifest_step1')}</li>
          <li>${t('integrations.github_manifest_step2')}</li>
          <li>${t('integrations.github_manifest_step3')}</li>
        </ol>
      </div>`;
    }
    if (i.id === 'github' && v.authMode === 'app') {
      return html`<div class="info">${t('integrations.github_app_intro')}</div>`;
    }
    if (i.id === 'gdrive' && v.mode !== 'json') {
      return html`<div class="info">
        <p>${t('integrations.google_intro')}</p>
        ${t('integrations.redirect_uri')}:
        <code>${location.origin}${withBase(this.callbackPath)}</code>
      </div>`;
    }
    if (i.category === 'identity') {
      return html`<div class="info">
        ${t('integrations.redirect_uri')}:
        <code>${location.origin}${withBase('/auth/callback')}</code>
      </div>`;
    }
    return nothing;
  }

  private renderForm(d: Draft) {
    const i = d.integration;
    const missing = missingField(i, d.values, d.id !== '');
    const manifest = usesManifest(i, d.values);
    const googleLogin = i.id === 'gdrive' && d.values.mode !== 'json';
    const ready = (manifest || d.name.trim() !== '') && missing === '' && !this.busy;
    return html`
      <div class="form">
        <div class="formhead">
          ${brandLogo(i.logo, 56)}
          <h2>
            ${d.id ? t('integrations.edit_title', { name: brandName(i.logo) }) : t('integrations.connect_title', { name: brandName(i.logo) })}
          </h2>
        </div>
        ${this.renderGuide(d)}
        ${manifest ? nothing : textField(t('integrations.field.name'), d.name, (v) => (this.draft = { ...d, name: v }), { supporting: t('integrations.hint.name') })}
        ${i.fields.filter((f) => isVisible(f, d.values)).map((f) => this.renderField(d, f))}
        <div class="toolbar">
          ${
            manifest
              ? html`<md-filled-button
                  ?disabled=${!ready}
                  @click=${() => location.assign(withBase(githubRegisterPath(d.values.org ?? '', d.values.baseUrl ?? '')))}
                  >${t('integrations.github_register')}</md-filled-button
                >`
              : html`${
                  googleLogin
                    ? html`<md-filled-button
                          ?disabled=${!ready}
                          @click=${() => void this.save(true)}
                          >${t('integrations.google_save_login')}</md-filled-button
                        >
                        <md-outlined-button ?disabled=${!ready} @click=${() => void this.save()}
                          >${t('common.save')}</md-outlined-button
                        >`
                    : html`<md-filled-button ?disabled=${!ready} @click=${() => void this.save()}
                        >${t('common.save')}</md-filled-button
                      >`
                }`
          }
          <md-text-button @click=${() => ((this.draft = null), (this.error = ''))}
            >${t('common.cancel')}</md-text-button
          >
          ${missing ? html`<span class="muted">${t('integrations.missing', { field: t(missing) })}</span>` : nothing}
        </div>
      </div>
    `;
  }
}

registerRoute({ pattern: '/admin/integrations', tag: 'integrations-page', adminOnly: true });
