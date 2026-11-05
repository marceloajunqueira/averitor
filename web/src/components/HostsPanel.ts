import { LitElement, css, html, nothing } from 'lit';
import { customElement, property, state } from 'lit/decorators.js';
import { ApiError, errorMessage } from '../api/client';
import { hostsApi, type HostEnvironment, type HostView, type InstallInfo, type PlatformAlert, type TestResult } from '../api/hosts';
import { t } from '../i18n';
import { icon } from './icons';
import { dialog, pageStyles, tableStyles, textField } from './ui';

const gib = (b: number) => `${(b / 1024 ** 3).toLocaleString(undefined, { maximumFractionDigits: 1 })} GiB`;
const pct = (n: number, d: number) => (d > 0 ? Math.min(100, Math.round((n * 100) / d)) : 0);
const REFRESH_MS = 15_000;
const TEST_POLL_MS = 4_000;
/** "203.0.113.10, 10.0.0.0/24" → ["203.0.113.10", "10.0.0.0/24"] (a central valida o formato). */
const originsOf = (s: string): string[] => s.split(/[\s,;]+/).filter(Boolean);

/** Servidores de ambientes (spec 005): a lista com capacidade e estado, o cadastro, o teste de conexão e os alertas. */
@customElement('hosts-panel')
export class HostsPanel extends LitElement {
  static override styles = [
    pageStyles,
    tableStyles,
    css`
      .bar {
        position: relative;
        height: 8px;
        border-radius: 4px;
        background: color-mix(in srgb, var(--md-sys-color-on-surface) 14%, transparent);
        overflow: hidden;
        min-width: 120px;
      }
      .bar .res {
        position: absolute;
        inset: 0 auto 0 0;
        background: color-mix(in srgb, var(--md-sys-color-primary) 45%, transparent);
      }
      .bar .use {
        position: absolute;
        inset: 0 auto 0 0;
        background: var(--md-sys-color-primary);
      }
      .bar .lim {
        position: absolute;
        top: -2px;
        bottom: -2px;
        width: 2px;
        background: var(--md-sys-color-error);
      }
      .usage small {
        display: block;
        color: var(--md-sys-color-on-surface-variant);
      }
      pre.install {
        margin: 0;
        padding: 12px;
        border-radius: 8px;
        background: var(--md-sys-color-surface-container-highest);
        overflow-x: auto;
        font-size: 0.8rem;
        user-select: all;
      }
      ul.checks {
        margin: 0;
        padding: 0;
        list-style: none;
        display: grid;
        gap: 6px;
      }
      ul.checks li {
        display: flex;
        gap: 8px;
        align-items: baseline;
      }
      ul.checks .warning {
        background: none;
        padding: 0;
        border-radius: 0;
        color: var(--md-sys-color-tertiary);
      }
      .alerts li {
        display: flex;
        gap: 12px;
        align-items: center;
        padding: 6px 0;
      }
      .alerts ul {
        margin: 0;
        padding: 0;
        list-style: none;
      }
    `,
  ];

  /** Título da página (a central e o painel do admin têm o seu). */
  @property() heading = '';
  /** Multi-tenant (central): o servidor é do tenant, então lista os tenants dele em vez dos ambientes e do mover por ambiente. */
  @property({ type: Boolean }) perTenant = false;

  @state() private hosts: HostView[] = [];
  @state() private alerts: PlatformAlert[] = [];
  @state() private error = '';
  @state() private loading = true;
  @state() private busy = '';
  private testTimer?: number;
  @state() private adding = false;
  @state() private form = { name: '', address: '', mem: '90', disk: '90', origins: '' };
  @state() private install: { host: string; info: InstallInfo } | null = null;
  @state() private testing: { host: HostView; result: TestResult } | null = null;
  @state() private editing: { host: HostView; mem: string; disk: string; origins: string } | null = null;
  @state() private removing: HostView | null = null;
  @state() private envs: { host: HostView; items: HostEnvironment[]; target: Record<string, string> } | null = null;
  private envTimer: number | undefined;
  @state() private tenantsOf: HostView | null = null;
  @state() private losing: { host: HostView; confirm: string; reason: string } | null = null;
  private timer: number | undefined;

  override connectedCallback(): void {
    super.connectedCallback();
    void this.load();
    this.timer = window.setInterval(() => void this.load(), REFRESH_MS);
  }

  override disconnectedCallback(): void {
    window.clearInterval(this.timer);
    window.clearTimeout(this.testTimer);
    window.clearInterval(this.envTimer);
    super.disconnectedCallback();
  }

  private async load(): Promise<void> {
    try {
      const [h, a] = await Promise.all([hostsApi.list(), hostsApi.alerts(true)]);
      this.hosts = h.hosts;
      this.alerts = a.alerts;
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.loading = false;
    }
  }

  private async run(key: string, fn: () => Promise<void>): Promise<void> {
    this.busy = key;
    try {
      await fn();
      this.error = '';
    } catch (e) {
      this.error = errorMessage(e);
    } finally {
      this.busy = '';
    }
    await this.load();
  }

  private async create(): Promise<void> {
    await this.run('create', async () => {
      const res = await hostsApi.create({
        name: this.form.name.trim(),
        address: this.form.address.trim(),
        memLimitPct: Number(this.form.mem),
        diskLimitPct: Number(this.form.disk),
        ...(originsOf(this.form.origins).length ? { allowedOrigins: originsOf(this.form.origins) } : {}),
      });
      this.adding = false;
      this.form = { name: '', address: '', mem: '90', disk: '90', origins: '' };
      this.install = { host: res.host.name, info: res.install };
    });
  }

  private async test(h: HostView): Promise<void> {
    await this.run(`test:${h.id}`, async () => {
      this.testing = { host: h, result: await hostsApi.test(h.id) };
      this.pollTest();
    });
  }

  /** O download da imagem corre no servidor em segundo plano: enquanto o teste diz "pendente", repete-o sozinho e atualiza a tela. */
  private pollTest(): void {
    window.clearTimeout(this.testTimer);
    const cur = this.testing;
    if (!cur?.result.pending) return;
    this.testTimer = window.setTimeout(async () => {
      if (this.testing?.host.id !== cur.host.id) return;
      try {
        const result = await hostsApi.test(cur.host.id);
        if (this.testing?.host.id !== cur.host.id) return;
        this.testing = { host: cur.host, result };
        if (!result.pending) void this.load();
      } catch (e) {
        this.error = errorMessage(e);
        return;
      }
      this.pollTest();
    }, TEST_POLL_MS);
  }

  private closeTest(): void {
    window.clearTimeout(this.testTimer);
    this.testing = null;
  }

  private async setState(h: HostView, state: 'available' | 'disabled' | 'draining'): Promise<void> {
    await this.run(`state:${h.id}`, async () => {
      try {
        await hostsApi.setState(h.id, state);
      } catch (e) {
        if (e instanceof ApiError && e.code === 'host.not_ready') {
          this.testing = { host: h, result: await hostsApi.test(h.id) }; // mostra por que o teste reprovou
          this.pollTest();
        }
        throw e;
      }
    });
  }

  private async rotate(h: HostView): Promise<void> {
    await this.run(`cred:${h.id}`, async () => {
      this.install = { host: h.name, info: (await hostsApi.credentials(h.id)).install };
    });
  }

  private async saveLimits(): Promise<void> {
    const e = this.editing;
    if (!e) return;
    await this.run('edit', async () => {
      await hostsApi.update(e.host.id, { memLimitPct: Number(e.mem), diskLimitPct: Number(e.disk), allowedOrigins: originsOf(e.origins) });
      this.editing = null;
    });
  }

  private async confirmRemove(): Promise<void> {
    const h = this.removing;
    if (!h) return;
    await this.run('remove', async () => {
      await hostsApi.remove(h.id);
      this.removing = null;
    });
  }

  private async confirmLost(): Promise<void> {
    const l = this.losing;
    if (!l) return;
    await this.run('lost', async () => {
      await hostsApi.lost(l.host.id, l.confirm, l.reason);
      this.losing = null;
    });
  }

  private async openEnvs(h: HostView): Promise<void> {
    await this.run(`envs:${h.id}`, async () => {
      this.envs = { host: h, items: (await hostsApi.environments(h.id)).environments, target: {} };
    });
    window.clearInterval(this.envTimer);
    this.envTimer = window.setInterval(() => void this.refreshEnvs(), 2000);
  }

  private async refreshEnvs(): Promise<void> {
    const cur = this.envs;
    if (!cur) return;
    try {
      this.envs = { ...cur, items: (await hostsApi.environments(cur.host.id)).environments };
    } catch {
      /* a próxima volta tenta de novo */
    }
  }

  private closeEnvs(): void {
    window.clearInterval(this.envTimer);
    this.envs = null;
  }

  private async moveEnv(e: HostEnvironment, to: string): Promise<void> {
    await this.run(`move:${e.appId}`, async () => {
      await hostsApi.startMove(e.appId, to);
    });
    await this.refreshEnvs();
  }

  private async envAction(e: HostEnvironment, what: 'confirm' | 'cancel'): Promise<void> {
    await this.run(`move:${e.appId}`, async () => {
      if (what === 'confirm') await hostsApi.confirmMove(e.appId);
      else await hostsApi.cancelMove(e.appId);
    });
    await this.refreshEnvs();
  }

  private async readAlert(a: PlatformAlert): Promise<void> {
    await this.run(`alert:${a.id}`, () => hostsApi.readAlert(a.id));
  }

  private usage(label: string, u: HostView['memory']) {
    if (!u.total) return html`<span class="muted">${t('hosts.unknown')}</span>`;
    const used = pct(u.used, u.total);
    const res = pct(Math.max(u.used, u.reserved), u.total);
    return html`<div class="usage">
      <div class="bar" role="img" aria-label=${`${label}: ${t('hosts.usage_text', { used: gib(u.used), total: gib(u.total), reserved: gib(u.reserved), limit: u.limitPct })}`}>
        <div class="res" style=${`width:${res}%`}></div>
        <div class="use" style=${`width:${used}%`}></div>
        <div class="lim" style=${`left:${u.limitPct}%`}></div>
      </div>
      <small>${gib(u.used)} / ${gib(u.total)} · ${t('hosts.reserved', { n: gib(u.reserved) })} · ${u.limitPct}%</small>
    </div>`;
  }

  private stateChip(h: HostView) {
    const tone = h.state === 'available' ? 'ok' : h.state === 'unreachable' || h.state === 'lost' ? 'bad' : h.state === 'draining' ? 'busy' : 'idle';
    return html`<span class="chip ${tone}">${t(`hosts.state.${h.state}`)}</span>${h.reason
      ? html`<small class="muted" title=${h.since ?? ''}> ${h.reason}</small>`
      : nothing}${!h.compatible ? html`<small class="error"> ${t('hosts.incompatible')}</small>` : nothing}`;
  }

  private actions(h: HostView) {
    const b = (key: string) => this.busy === key || this.busy.startsWith('create');
    const btn = (label: string, fn: () => void, key: string) =>
      html`<md-text-button ?disabled=${b(key)} @click=${fn}>${label}</md-text-button>`;
    if (h.state === 'lost') return nothing;
    return html`
      ${h.kind === 'remote' ? btn(t('hosts.test'), () => void this.test(h), `test:${h.id}`) : nothing}
      ${h.rawState === 'disabled' ? btn(t('hosts.activate'), () => void this.setState(h, 'available'), `state:${h.id}`) : nothing}
      ${h.rawState === 'available' ? btn(t('hosts.deactivate'), () => void this.setState(h, 'disabled'), `state:${h.id}`) : nothing}
      ${h.rawState === 'draining' ? btn(t('hosts.activate'), () => void this.setState(h, 'available'), `state:${h.id}`) : nothing}
      ${h.kind === 'remote' && h.rawState === 'available' ? btn(t('hosts.drain'), () => void this.setState(h, 'draining'), `state:${h.id}`) : nothing}
      ${btn(t('hosts.limits'), () => (this.editing = { host: h, mem: String(h.memory.limitPct), disk: String(h.disk.limitPct), origins: (h.allowedOrigins ?? []).join(', ') }), 'edit')}
      ${this.perTenant
        ? btn(t('hosts.tenants_open'), () => (this.tenantsOf = h), `tenants:${h.id}`)
        : h.environments > 0
          ? btn(t('hosts.envs_open'), () => void this.openEnvs(h), `envs:${h.id}`)
          : nothing}
      ${h.kind === 'remote' ? btn(t('hosts.credentials'), () => void this.rotate(h), `cred:${h.id}`) : nothing}
      ${h.kind === 'remote' ? btn(t('hosts.remove'), () => (this.removing = h), 'remove') : nothing}
      ${h.kind === 'remote' ? btn(t('hosts.lost'), () => (this.losing = { host: h, confirm: '', reason: '' }), 'lost') : nothing}
    `;
  }

  private renderAdd() {
    return dialog(
      t('hosts.add'),
      html`<p class="hint">${t('hosts.add_hint')}</p>
        ${textField(t('hosts.name'), this.form.name, (v) => (this.form = { ...this.form, name: v }))}
        ${textField(t('hosts.address'), this.form.address, (v) => (this.form = { ...this.form, address: v }), {
          type: 'url',
          placeholder: 'https://host1.exemplo.com.br',
          supporting: t('hosts.address_hint'),
        })}
        <div class="row">
          ${textField(t('hosts.mem_limit'), this.form.mem, (v) => (this.form = { ...this.form, mem: v }), { type: 'number' })}
          ${textField(t('hosts.disk_limit'), this.form.disk, (v) => (this.form = { ...this.form, disk: v }), { type: 'number' })}
        </div>
        <p class="hint">${t('hosts.origins_hint')}</p>
        ${textField(t('hosts.origins'), this.form.origins, (v) => (this.form = { ...this.form, origins: v }), { placeholder: '203.0.113.10, 10.0.0.0/24' })}`,
      html`<md-text-button @click=${() => (this.adding = false)}>${t('common.cancel')}</md-text-button>
        <md-filled-button ?disabled=${!this.form.name.trim() || !this.form.address.trim() || this.busy !== ''} @click=${() => void this.create()}
          >${t('hosts.add_action')}</md-filled-button
        >`,
      () => (this.adding = false),
    );
  }

  private renderInstall() {
    const i = this.install!;
    const env = Object.entries(i.info.env)
      .map(([k, v]) => `${k}=${v}`)
      .join('\n');
    return dialog(
      t('hosts.install_title', { name: i.host }),
      html`<p class="warning">${t('hosts.install_once')}</p>
        <p>${t('hosts.install_steps')}</p>
        <pre class="install">${env}</pre>`,
      html`<md-filled-button @click=${() => (this.install = null)}>${t('hosts.install_done')}</md-filled-button>`,
      () => (this.install = null),
    );
  }

  private renderTest() {
    const { host, result } = this.testing!;
    return dialog(
      t('hosts.test_title', { name: host.name }),
      html`<p class=${result.ok ? 'ok' : result.pending ? 'muted' : 'error'} role="status">
          ${result.ok ? t('hosts.test_ok') : result.pending ? t('hosts.test_pending') : t('hosts.test_failed')}
        </p>
        <ul class="checks">
          ${result.checks.map(
            (c) => html`<li>
              <span class=${c.pending ? 'muted' : c.ok ? (c.warning ? 'warning' : 'ok') : 'error'} aria-hidden="true"
                >${icon(c.pending ? 'sync' : c.ok ? 'check' : 'error', 18)}</span
              >
              <span><strong>${t(`hosts.check.${c.name}`)}</strong>${c.detail ? html` <span class="muted">${c.detail}</span>` : nothing}</span>
            </li>`,
          )}
        </ul>`,
      html`<md-filled-button @click=${() => this.closeTest()}>${t('common.close')}</md-filled-button>`,
      () => this.closeTest(),
    );
  }

  private renderEdit() {
    const e = this.editing!;
    return dialog(
      t('hosts.limits_title', { name: e.host.name }),
      html`<p class="hint">${t('hosts.limits_hint')}</p>
        <div class="row">
          ${textField(t('hosts.mem_limit'), e.mem, (v) => (this.editing = { ...e, mem: v }), { type: 'number' })}
          ${textField(t('hosts.disk_limit'), e.disk, (v) => (this.editing = { ...e, disk: v }), { type: 'number' })}
        </div>
        ${e.host.kind === 'remote'
          ? html`<p class="hint">${t('hosts.origins_hint')}</p>
              ${textField(t('hosts.origins'), e.origins, (v) => (this.editing = { ...e, origins: v }), { placeholder: '203.0.113.10, 10.0.0.0/24' })}`
          : nothing}`,
      html`<md-text-button @click=${() => (this.editing = null)}>${t('common.cancel')}</md-text-button>
        <md-filled-button ?disabled=${this.busy !== ''} @click=${() => void this.saveLimits()}>${t('common.save')}</md-filled-button>`,
      () => (this.editing = null),
    );
  }

  private renderRemove() {
    const h = this.removing!;
    return dialog(
      t('hosts.remove_title', { name: h.name }),
      html`<p>${t('hosts.remove_hint')}</p>`,
      html`<md-text-button @click=${() => (this.removing = null)}>${t('common.cancel')}</md-text-button>
        <md-filled-button ?disabled=${this.busy !== ''} @click=${() => void this.confirmRemove()}>${t('hosts.remove')}</md-filled-button>`,
      () => (this.removing = null),
    );
  }

  private moveText(e: HostEnvironment): string {
    const m = e.move;
    if (!m) return '';
    const pct = m.bytes > 0 ? Math.min(100, Math.round((m.copiedBytes * 100) / m.bytes)) : 0;
    switch (m.state) {
      case 'copying':
      case 'verifying':
        return t('hosts.move.copying', { pct });
      case 'awaiting_cleanup':
        return t('hosts.move.awaiting');
      case 'failed':
        return t('hosts.move.failed', { reason: m.error ?? '' });
      default:
        return t(`hosts.move.${m.state}`);
    }
  }

  /** O limite ou recurso do alerta (memória, CPU, disco…) vem traduzido do catálogo. */
  private alertText(a: PlatformAlert): string {
    const params: Record<string, string | number> = { ...(a.params ?? {}) };
    for (const k of ['limit', 'resource']) {
      const v = params[k];
      if (typeof v === 'string') params[k] = t(`quota.limit.${v}`);
    }
    return t(a.messageKey, params);
  }

  private renderTenants() {
    const h = this.tenantsOf!;
    const list = h.tenantList ?? [];
    const close = () => (this.tenantsOf = null);
    return dialog(
      t('hosts.tenants_title'),
      list.length === 0
        ? html`<p class="muted">${t('hosts.tenants_none')}</p>`
        : html`<div class="wrap">
            <table>
              <caption class="sr">
                ${t('hosts.tenants_title')}
              </caption>
              <tbody>
                ${list.map(
                  (x) => html`<tr>
                    <td><a href=${`#/tenants/${encodeURIComponent(x.id)}`} @click=${close}>${x.name}</a></td>
                    <td>${t('hosts.tenant_envs', { running: x.running, apps: x.apps })}</td>
                  </tr>`,
                )}
              </tbody>
            </table>
          </div>`,
      html`<md-filled-button @click=${close}>${t('common.close')}</md-filled-button>`,
      close,
    );
  }

  private renderEnvs() {
    const cur = this.envs!;
    const dests = this.hosts.filter((x) => x.id !== cur.host.id && x.acceptsNew);
    return dialog(
      t('hosts.envs_title', { name: cur.host.kind === 'local' ? t('hosts.local') : cur.host.name }),
      html`<p class="hint">${t('hosts.envs_hint')}</p>
        <ul class="checks">
          ${cur.items.map((e) => {
            const active = e.move && (e.move.state === 'copying' || e.move.state === 'verifying');
            const target = cur.target[e.appId] ?? '';
            return html`<li>
              <strong>${e.appName || e.appId}</strong>
              <span class="muted">${e.tenantName ?? ''}</span>
              <span class="chip ${e.running ? 'ok' : 'idle'}">${e.running ? t('workspace.state.running') : t('workspace.state.stopped')}</span>
              ${this.moveText(e) ? html`<span class="muted" role="status">${this.moveText(e)}</span>` : nothing}
              ${active
                ? html`<md-text-button @click=${() => void this.envAction(e, 'cancel')}>${t('common.cancel')}</md-text-button>`
                : e.move?.state === 'awaiting_cleanup'
                  ? html`<md-text-button @click=${() => void this.envAction(e, 'confirm')}>${t('hosts.move.confirm')}</md-text-button>`
                  : html`<select
                        class="filter"
                        aria-label=${t('hosts.move.to', { name: e.appName || e.appId })}
                        .value=${target}
                        @change=${(ev: Event) => (cur.target = { ...cur.target, [e.appId]: (ev.target as HTMLSelectElement).value })}
                      >
                        <option value="">${t('hosts.move.choose')}</option>
                        ${dests.map((d) => html`<option value=${d.id}>${d.kind === 'local' ? t('hosts.local') : d.name}</option>`)}
                      </select>
                      <md-text-button ?disabled=${!target || e.running} @click=${() => void this.moveEnv(e, target)}>${t('hosts.move.action')}</md-text-button>`}
            </li>`;
          })}
        </ul>`,
      html`<md-filled-button @click=${() => this.closeEnvs()}>${t('common.close')}</md-filled-button>`,
      () => this.closeEnvs(),
    );
  }

  private renderLost() {
    const l = this.losing!;
    return dialog(
      t('hosts.lost_title', { name: l.host.name }),
      html`<p class="warning">${t('hosts.lost_hint')}</p>
        ${textField(t('hosts.lost_confirm'), l.confirm, (v) => (this.losing = { ...l, confirm: v }))}
        ${textField(t('hosts.lost_reason'), l.reason, (v) => (this.losing = { ...l, reason: v }))}`,
      html`<md-text-button @click=${() => (this.losing = null)}>${t('common.cancel')}</md-text-button>
        <md-filled-button
          ?disabled=${l.confirm.trim() !== l.host.name || !l.reason.trim() || this.busy !== ''}
          @click=${() => void this.confirmLost()}
          >${t('hosts.lost')}</md-filled-button
        >`,
      () => (this.losing = null),
    );
  }

  override render() {
    return html`
      <div class="page-head">
        <h1>${this.heading || t('hosts.title')}</h1>
        <md-filled-button @click=${() => (this.adding = true)}>${t('hosts.add')}</md-filled-button>
      </div>
      <p class="hint">${t('hosts.hint')}</p>
      ${this.error ? html`<p class="error" role="alert">${this.error}</p>` : nothing}
      ${this.alerts.length
        ? html`<section class="card alerts" aria-label=${t('hosts.alerts')}>
            <h2>${t('hosts.alerts')}</h2>
            <ul>
              ${this.alerts.map(
                (a) => html`<li>
                  <span class="chip ${a.severity === 'high' ? 'bad' : 'busy'}">${t(`hosts.alert.${a.kind}`)}</span>
                  <span class="grow">${this.alertText(a)}</span>
                  <md-text-button @click=${() => void this.readAlert(a)}>${t('hosts.alert_read')}</md-text-button>
                </li>`,
              )}
            </ul>
          </section>`
        : nothing}
      ${this.loading
        ? html`<p role="status">${t('app.loading')}</p>`
        : html`<div class="wrap">
            <table>
              <caption class="sr">
                ${t('hosts.title')}
              </caption>
              <thead>
                <tr>
                  <th scope="col">${t('hosts.col.name')}</th>
                  <th scope="col">${t('hosts.col.state')}</th>
                  <th scope="col">${t('hosts.col.memory')}</th>
                  <th scope="col">${t('hosts.col.disk')}</th>
                  <th scope="col">${t('hosts.col.envs')}</th>
                  <th scope="col">${t('hosts.col.version')}</th>
                  <th scope="col" class="actions"></th>
                </tr>
              </thead>
              <tbody>
                ${this.hosts.map(
                  (h) => html`<tr>
                    <td>
                      <strong>${h.kind === 'local' ? t('hosts.local') : h.name}</strong>
                      ${h.address ? html`<small class="muted"><br />${h.address}</small>` : nothing}
                    </td>
                    <td>${this.stateChip(h)}</td>
                    <td>${this.usage(t('hosts.col.memory'), h.memory)}</td>
                    <td>${this.usage(t('hosts.col.disk'), h.disk)}</td>
                    <td>${t('hosts.envs_text', { running: h.running, total: h.environments })}</td>
                    <td>
                      ${h.agentVersion ?? '—'}${h.dockerVersion ? html`<small class="muted"><br />Docker ${h.dockerVersion} · ${h.arch ?? ''}</small>` : nothing}
                    </td>
                    <td class="actions">${this.actions(h)}</td>
                  </tr>`,
                )}
              </tbody>
            </table>
          </div>`}
      ${this.adding ? this.renderAdd() : nothing} ${this.install ? this.renderInstall() : nothing}
      ${this.testing ? this.renderTest() : nothing} ${this.editing ? this.renderEdit() : nothing}
      ${this.removing ? this.renderRemove() : nothing} ${this.losing ? this.renderLost() : nothing} ${this.envs ? this.renderEnvs() : nothing} ${this.tenantsOf ? this.renderTenants() : nothing}
    `;
  }
}

declare global {
  interface HTMLElementTagNameMap {
    'hosts-panel': HostsPanel;
  }
}
