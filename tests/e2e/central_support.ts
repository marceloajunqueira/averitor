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
}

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
    if (path === "/api/v1/central/audit") return json({ items: this.audit });
    if (path === "/api/v1/central/tenants") {
      if (method === "POST") {
        const b = body();
        if (!b.adminEmails?.length) return err(400, "tenant.admin_required");
        if (this.tenants.some((t) => t.slug === b.slug)) return err(409, "tenant.slug_taken");
        const t: FakeTenant = { id: `t${this.tenants.length + 1}`, slug: b.slug, name: b.name, state: "active", host: `${b.slug}.exemplo.com`, company: b.company ?? {}, appsStopped: false, createdAt: new Date().toISOString() };
        this.tenants.push(t);
        this.record("tenant.create");
        return json({ tenant: t, invites: b.adminEmails.map((e: string, i: number) => ({ id: `i${i}`, email: e, link: `https://${t.host}/auth/invite?token=tok${i}`, expiresAt: "2026-12-31T00:00:00Z" })) }, 201);
      }
      const q = (url.searchParams.get("q") ?? "").toLowerCase();
      const st = url.searchParams.get("state") ?? "";
      const items = this.tenants.filter((t) => (!st || t.state === st) && (!q || t.name.toLowerCase().includes(q) || t.slug.includes(q)));
      return json({ items, total: items.length });
    }
    const m = path.match(/^\/api\/v1\/central\/tenants\/([^/]+)(?:\/(.+))?$/);
    if (m) {
      const t = this.tenants.find((x) => x.id === m[1]);
      if (!t) return err(404, "not_found");
      switch (m[2] ?? "") {
        case "":
          return json({ tenant: t, admins: ["dono@acme.com"], invites: [], hosts: [{ host: t.host, kind: "primary", expiresAt: "" }] });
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
