import type { Page, Route } from "@playwright/test";

export interface FakeTenant {
  id: string;
  slug: string;
  name: string;
  state: string;
  host: string;
  company: Record<string, string>;
  suspendReason?: string;
  removalDueAt?: string;
  appsStopped: boolean;
  createdAt: string;
  hostId?: string;
  hostName?: string;
  move?: Record<string, any>;
  limits?: Record<string, number | null>;
  /** Reservado e medido do tenant, em bytes e milésimos, para a tela de cota. */
  used?: { memory: number; cpu: number; disk: number; running: number; created: number };
}

const GB = 1024 ** 3;

/** Monta a visão de cota como a central a devolve: faixas calculadas sobre os limites do tenant. */
export function quotaView(t: FakeTenant) {
  const l = t.limits ?? {};
  const u = t.used ?? { memory: 0, cpu: 0, disk: 0, running: 0, created: 0 };
  const item = (used: number, limit: number | null | undefined) => {
    const lim = limit ?? null;
    const pct = lim ? (used * 100) / lim : 0;
    return { used, limit: lim, available: lim == null ? null : Math.max(0, lim - used), band: pct >= 100 ? 100 : pct >= 80 ? 80 : 0 };
  };
  const view = {
    hasLimits: Object.values(l).some((v) => v != null), limits: l,
    memory: item(u.memory, l.memoryMb == null ? null : l.memoryMb * 1024 ** 2), cpu: item(u.cpu, l.cpuMillis), disk: item(u.disk, l.diskMb == null ? null : l.diskMb * 1024 ** 2),
    running: item(u.running, l.maxRunning), created: item(u.created, l.maxCreated), real: { memBytes: GB, cpuMillis: 500 }, overLimit: false, measuredAt: t.used ? "2026-10-27T14:00:00Z" : "",
  };
  view.overLimit = [view.memory, view.cpu, view.disk, view.running, view.created].some((i) => i.band === 100);
  return view;
}

/** Servidores que a central oferece nos testes: só o local por padrão (o formulário então não pergunta o servidor). */
export const localHost = {
  id: "local", kind: "local", name: "Servidor local", state: "available", rawState: "available", acceptsNew: true, compatible: true,
  environments: 0, running: 0, tenants: 0, tenantList: [],
  memory: { total: 16 * 1024 ** 3, used: 4 * 1024 ** 3, reserved: 2 * 1024 ** 3, limitPct: 90, limit: 14 * 1024 ** 3 },
  disk: { total: 200 * 1024 ** 3, used: 40 * 1024 ** 3, reserved: 10 * 1024 ** 3, limitPct: 90, limit: 180 * 1024 ** 3 },
};

/**
 * Simula o servidor da central (a API e o login) para exercitar as telas no navegador. O que é imitado: as respostas da
 * API; o que é real: o pacote construído, o roteamento por hash, os diálogos e as regras de cada tela.
 * `authed` diz se há sessão; o servidor real é coberto pelos testes de Go (internal/api/central_test.go).
 */
export class FakeCentral {
  authed = false;
  setupOpen = false;
  tenants: FakeTenant[] = [];
  superAdmins = [
    { email: "ana@acme.com", displayName: "Ana", source: "env", createdAt: "2026-01-01T00:00:00Z" },
  ];
  audit: { id: string; at: string; actor: string; action: string; reason?: string }[] = [];
  calls: string[] = [];
  loginConfig = { issuer: "", clientId: "", hasSecret: false, enabled: false };
  hosts: Record<string, any>[] = [localHost];
  /** Aviso de sobrealocação que o PUT dos limites devolve (nulo = cabe). */
  overcommit: Record<string, any> | null = null;
  /** Último corpo recebido na criação de tenant. */
  lastCreate: Record<string, any> = {};
  inviteSeq = 0;
  /** Motivo da recusa da prévia de movimentação ("" = aceita). */
  previewReason = "";
  misplaced: Record<string, { appId: string; appName: string; hostId: string }[]> = {};

  private seq = 0;

  record(action: string, reason = ""): void {
    this.audit.unshift({ id: String(++this.seq), at: new Date().toISOString(), actor: "ana@acme.com", action, reason });
  }

  async install(page: Page): Promise<void> {
    // o pacote do vite preview traz o aplicativo do tenant; o endereço da central troca o elemento da página inicial
    await page.route("**/", async (route) => {
      if (route.request().resourceType() !== "document") return route.fallback();
      const res = await route.fetch();
      const body = (await res.text()).replace("<averitor-app></averitor-app>", "<averitor-central></averitor-central>");
      await route.fulfill({ response: res, body });
    });
    await page.route("**/central/auth/**", (route) => this.handle(route));
    await page.route("**/api/v1/central/**", (route) => this.handle(route));
    await page.route("**/api/v1/platform/hosts", (route) => {
      this.calls.push(`${route.request().method()} /api/v1/platform/hosts`);
      return route.fulfill({ json: { hosts: this.hosts, apiVersion: 1 } });
    });
    await page.route("**/api/v1/platform/alerts**", (route) => route.fulfill({ json: { alerts: [] } }));
  }

  /** Dá ao tenant uma movimentação em andamento, como se a central já a tivesse enfileirado. */
  startMove(t: FakeTenant, to: string, state = "copying"): void {
    t.move = {
      id: `m-${t.id}`, tenantId: t.id, from: t.hostId ?? "local", to, state, position: state === "queued" ? 2 : undefined,
      appsTotal: 2, appsDone: 0, bytesTotal: 1000, bytesCopied: 400,
      apps: [{ appId: "a1", appName: "Orçamento", from: t.hostId ?? "local", state: "copying", bytes: 400 }, { appId: "a2", appName: "Estoque", from: t.hostId ?? "local", state: "pending", bytes: 0 }],
      queuedAt: "2026-10-27T10:00:00Z",
    };
  }

  private handle(route: Route): Promise<void> {
    const req = route.request();
    const url = new URL(req.url());
    const method = req.method();
    const path = url.pathname;
    this.calls.push(`${method} ${path}`);
    const json = (body: unknown, status = 200) => route.fulfill({ status, json: body });
    const err = (status: number, code: string) => json({ error: { code } }, status);
    const body = (): Record<string, any> => (req.postData() ? JSON.parse(req.postData()!) : {});

    if (path === "/central/auth/setup") {
      if (method === "GET") return json({ open: this.setupOpen });
      if (body().token !== "token-de-teste") return err(401, "auth.setup_invalid");
      this.authed = true;
      return route.fulfill({ status: 204 });
    }
    if (path === "/central/auth/logout") {
      this.authed = false;
      return route.fulfill({ status: 204 });
    }
    if (!this.authed) return err(401, "unauthorized");

    if (path === "/api/v1/central/me") return json({ email: "ana@acme.com", displayName: "Ana", source: "env" });
    if (path === "/api/v1/central/login/config") {
      if (method === "PUT") {
        const b = body();
        this.loginConfig = { issuer: b.issuer, clientId: b.clientId, hasSecret: !!b.clientSecret || this.loginConfig.hasSecret, enabled: b.enabled };
        this.record("central.login_config");
      }
      return json(this.loginConfig);
    }
    if (path === "/api/v1/central/login/test") return route.fulfill({ status: 204 });
    if (path === "/api/v1/central/super-admins") {
      if (method === "POST") {
        const b = body();
        if (this.superAdmins.some((a) => a.email === b.email)) return err(409, "superadmin.exists");
        this.superAdmins.push({ email: b.email, displayName: b.displayName, source: "registered", createdAt: new Date().toISOString() });
        this.record("superadmin.add");
        return json({}, 201);
      }
      return json(this.superAdmins);
    }
    const sa = path.match(/^\/api\/v1\/central\/super-admins\/(.+)$/);
    if (sa && method === "DELETE") {
      const email = decodeURIComponent(sa[1]!);
      const target = this.superAdmins.find((a) => a.email === email);
      if (target?.source === "env") return err(409, "superadmin.fixed");
      this.superAdmins = this.superAdmins.filter((a) => a.email !== email);
      this.record("superadmin.remove");
      return route.fulfill({ status: 204 });
    }
    if (path === "/api/v1/central/moves")
      return json({ items: this.tenants.flatMap((t) => (t.move && ["queued", "stopping", "copying"].includes(t.move.state) ? [t.move] : [])) });
    if (path === "/api/v1/central/audit") return json({ items: this.audit });
    if (path === "/api/v1/central/tenants") {
      if (method === "POST") {
        const b = body();
        if (!b.adminEmails?.length) return err(400, "tenant.admin_required");
        if (this.tenants.some((t) => t.slug === b.slug)) return err(409, "tenant.slug_taken");
        const hostId = b.hostId ?? "local";
        this.lastCreate = b;
        const t: FakeTenant = { limits: b.limits, id: `t${this.tenants.length + 1}`, slug: b.slug, name: b.name, state: "active", host: `${b.slug}.exemplo.com`, company: b.company ?? {}, appsStopped: false, createdAt: new Date().toISOString(), hostId, hostName: this.hosts.find((h) => h.id === hostId)?.name ?? hostId };
        this.tenants.push(t);
        this.record("tenant.create");
        return json({ tenant: t, invites: b.adminEmails.map((e: string, i: number) => ({ id: `i${i}`, email: e, link: `https://${t.host}/auth/invite?token=tok${i}`, expiresAt: "2026-12-31T00:00:00Z" })) }, 201);
      }
      const q = (url.searchParams.get("q") ?? "").toLowerCase();
      const st = url.searchParams.get("state") ?? "";
      const items = this.tenants.filter((t) => (!st || t.state === st) && (!q || t.name.toLowerCase().includes(q) || t.slug.includes(q)));
      return json({ items: items.map((t) => ({ ...t, usage: quotaView(t), move: t.move && ["queued", "stopping", "copying"].includes(t.move.state) ? t.move : undefined })), total: items.length });
    }
    const m = path.match(/^\/api\/v1\/central\/tenants\/([^/]+)(?:\/(.+))?$/);
    if (m) {
      const t = this.tenants.find((x) => x.id === m[1]);
      if (!t) return err(404, "not_found");
      switch (m[2] ?? "") {
        case "":
          return json({ tenant: t, admins: ["dono@acme.com"], invites: [], hosts: [{ host: t.host, kind: "primary", expiresAt: "" }], move: t.move, moveHistory: t.move ? [t.move] : [], misplaced: this.misplaced[t.id] ?? [], limits: t.limits ?? {}, usage: quotaView(t) });
        case "invites":
          if (method === "POST") {
            this.inviteSeq += 1;
            this.record("tenant.invite");
            return json({ id: `inv${this.inviteSeq}`, email: body().email, link: `https://${t.host}/auth/invite?token=novo${this.inviteSeq}`, expiresAt: "2026-12-31T00:00:00Z" }, 201);
          }
          return err(404, "not_found");
        case "limits":
          if (method === "PUT") {
            const limits = body().limits ?? {};
            if (Object.values(limits).some((v) => v != null && (v as number) < 1)) return err(400, "tenant.limit_invalid");
            t.limits = limits;
            this.record("tenant.limits");
          }
          return json({ limits: t.limits ?? {}, usage: quotaView(t), overLimit: quotaView(t).overLimit, overcommit: method === "PUT" ? this.overcommit : null });
        case "move/preview": {
          const to = url.searchParams.get("to") ?? "";
          const target = this.hosts.find((h) => h.id === to);
          if (!target) return err(404, "not_found");
          const base = { from: { id: t.hostId ?? "local", name: t.hostName ?? "Servidor local" }, to: { id: target.id, name: target.name }, apps: 2, running: 1, dataBytes: 3 * 1024 ** 3, backupBytes: 1024 ** 3, needBytes: 4 * 1024 ** 3, destFreeBytes: 50 * 1024 ** 3, destAfterBytes: 46 * 1024 ** 3, misplaced: this.misplaced[t.id] ?? [], position: 1 };
          return json({ ...base, ok: !this.previewReason, reason: this.previewReason });
        }
        case "move":
          if (method === "POST") {
            if (t.move && ["queued", "stopping", "copying", "awaiting_cleanup"].includes(t.move.state)) return err(409, "tenant.moving");
            this.startMove(t, body().to, "queued");
            t.move!.position = 1;
            this.record("tenant.move.start");
            return json(t.move, 202);
          }
          return t.move ? json(t.move) : err(404, "not_found");
        case "move/cancel":
          if (!t.move) return err(409, "tenant.move_refused");
          t.move.state = "canceled";
          this.record("tenant.move.cancel");
          return json(t.move);
        case "move/confirm-cleanup":
          if (t.move?.state !== "awaiting_cleanup") return err(409, "tenant.move_refused");
          t.move.state = "done";
          this.record("tenant.move.cleanup");
          return json(t.move);
        case "server": {
          if (body().confirm !== t.slug) return err(400, "tenant.confirm_mismatch");
          t.hostId = body().to;
          t.hostName = this.hosts.find((h) => h.id === t.hostId)?.name;
          this.record("tenant.server.reassign");
          return json(t);
        }
        case "suspend":
          if (t.state !== "active") return err(409, "tenant.state_invalid");
          t.state = "suspended";
          t.suspendReason = body().reason;
          this.record("tenant.suspend", body().reason);
          return route.fulfill({ status: 202 });
        case "reactivate":
          t.state = "active";
          this.record("tenant.reactivate");
          return route.fulfill({ status: 202 });
        case "rename": {
          const slug = body().slug;
          if (this.tenants.some((x) => x.slug === slug)) return err(409, "tenant.slug_taken");
          const old = t.host;
          t.slug = slug;
          t.host = `${slug}.exemplo.com`;
          this.record("tenant.rename");
          return json({ tenant: t, oldHost: old, aliasDays: 30, warning: "atualize" });
        }
        case "removal-summary":
          return json({ repos: ["orcamento"], publishedApps: ["orcamento (https://orcamento.apps.acme.com)"], connections: ["Gitea da empresa (gitea)"] });
        case "remove":
          if (body().confirm !== t.slug) return err(400, "tenant.confirm_mismatch");
          t.state = "removing";
          t.removalDueAt = "2026-12-01T00:00:00Z";
          this.record("tenant.remove", body().reason);
          return route.fulfill({ status: 202 });
        case "cancel-removal":
          t.state = "suspended";
          t.removalDueAt = undefined;
          this.record("tenant.cancel_removal");
          return json(t);
      }
    }
    return err(404, "not_found");
  }
}
