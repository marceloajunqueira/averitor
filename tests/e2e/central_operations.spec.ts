import { expect, test, type Page } from "@playwright/test";
import { FakeCentral, localHost } from "./central_support";

const GB = 1024 ** 3;
const item = (used: number, limit: number | null) => ({
  used, limit, available: limit == null ? null : Math.max(0, limit - used),
  band: limit == null ? 0 : used / limit >= 1 ? 100 : used / limit >= 0.8 ? 80 : 0,
});
const usage = (over: Record<string, unknown> = {}) => ({
  hasLimits: true, limits: {}, memory: item(2 * GB, 4 * GB), cpu: item(1000, 2000), disk: item(5 * GB, null), running: item(1, 3), created: item(2, 10),
  real: { memBytes: GB, cpuMillis: 400 }, overLimit: false, measuredAt: "2026-10-27T14:00:00Z", ...over,
});

const server = (id: string, name: string, over: Record<string, unknown> = {}) => ({
  id, name, kind: id === "local" ? "local" : "remote", state: "available",
  memory: { total: 16 * GB, used: 6 * GB, reserved: 4 * GB, limitPct: 90 }, cpu: { cores: 4, percent: 30 }, disk: { total: 200 * GB, used: 60 * GB, reserved: 20 * GB, limitPct: 90 },
  running: 2, tenants: 1, protecting: false, ...over,
});

function samples() {
  const now = Date.now();
  return Array.from({ length: 6 }, (_, i) => ({ ts: new Date(now - (5 - i) * 3600_000).toISOString(), memUsed: (4 + i) * GB, memTotal: 16 * GB, diskUsed: 60 * GB, diskTotal: 200 * GB, cpuPercent: 10 + i * 5 }));
}

interface Ops { servers: unknown[]; tenants: unknown[]; calls: string[]; stops: { appId: string; reason: string }[]; fail: boolean }

async function setup(page: Page, ops: Partial<Ops> = {}): Promise<Ops> {
  const c = new FakeCentral();
  c.authed = true;
  await c.install(page);
  const state: Ops = {
    calls: [], stops: [], fail: false,
    servers: [server("local", "Servidor local"), server("h1", "vps-2", { cpu: { cores: 0, percent: 0 } })],
    tenants: [
      { id: "t1", slug: "acme", name: "Acme", state: "active", hostId: "local", hostName: "Servidor local", usage: usage() },
      { id: "t2", slug: "beta", name: "Beta", state: "active", hostId: "h1", hostName: "vps-2", usage: usage({ memory: item(8 * GB, 8 * GB), running: item(3, 3), overLimit: true }) },
    ],
    ...ops,
  };
  await page.route("**/api/v1/central/operations?**", (route) => {
    const url = new URL(route.request().url());
    state.calls.push(url.search);
    if (state.fail) return route.fulfill({ status: 500, json: { error: { code: "internal" } } });
    const host = url.searchParams.get("host") ?? "";
    const q = (url.searchParams.get("tenant") ?? "").toLowerCase();
    let tenants = (state.tenants as any[]).filter((t) => (!host || t.hostId === host) && (!q || t.name.toLowerCase().includes(q)));
    if (url.searchParams.get("sort") === "mem") tenants = [...tenants].sort((a, b) => b.usage.memory.used - a.usage.memory.used);
    return route.fulfill({ json: { servers: state.servers, tenants, refreshSeconds: 30 } });
  });
  await page.route("**/api/v1/central/operations/servers/*/history**", (route) => route.fulfill({ json: { samples: samples() } }));
  await page.route("**/api/v1/platform/environments?**", (route) =>
    route.fulfill({ json: { total: 1, items: [{ tenantId: "t2", tenantSlug: "beta", tenantName: "Beta", appId: "app9", appName: "estoque", state: "running", memBytes: 2 * GB, cpuMillis: 500, diskBytes: GB, memLimitBytes: 4 * GB, cpuLimitMillis: 1000, diskLimitBytes: 5 * GB, hostId: "h1", hostName: "vps-2" }] } }),
  );
  await page.route("**/api/v1/platform/environments/*/stop", (route) => {
    state.stops.push({ appId: route.request().url().split("/").slice(-2)[0]!, reason: route.request().postDataJSON().reason });
    return route.fulfill({ status: 202 });
  });
  return state;
}

test.describe("Operação da central", () => {
  test("mostra um card por servidor com medidores, histórico e CPU desconhecida como traço", async ({ page }) => {
    await setup(page);
    await page.goto("/#/operations");
    await expect(page.getByRole("heading", { name: "Operação", level: 1 })).toBeVisible();
    const local = page.getByRole("region", { name: "Servidor local" });
    await expect(local.getByRole("meter", { name: "Memória" })).toBeVisible();
    await expect(local.getByText("6 GB de 16 GB")).toBeVisible();
    await expect(local.getByRole("img", { name: /Uso nas últimas 24 horas; agora: memória \d+%, CPU \d+%, disco \d+%/ })).toBeVisible();
    await local.getByText("Ver o histórico como tabela").click();
    await expect(local.getByRole("columnheader", { name: "Memória %" })).toBeVisible();
    // agente antigo: sem núcleos, a CPU aparece como traço e não como 0%
    const old = page.getByRole("region", { name: "vps-2" });
    await expect(old.getByText("CPU: —")).toBeVisible();
    await expect(old.getByRole("meter", { name: "CPU" })).toHaveCount(0);
  });

  test("avisa quando o servidor passou do limite de proteção", async ({ page }) => {
    await setup(page, { servers: [server("local", "Servidor local", { protecting: true })] });
    await page.goto("/#/operations");
    await expect(page.getByRole("status").filter({ hasText: "passou do limite de segurança" })).toBeVisible();
  });

  test("a lista de tenants mostra o consumo com o estado em texto e ordena e filtra", async ({ page }) => {
    const s = await setup(page);
    await page.goto("/#/operations");
    const rows = page.getByRole("row");
    await expect(rows.filter({ hasText: "Acme" })).toContainText("2 GB de 4 GB");
    await expect(rows.filter({ hasText: "Acme" })).toContainText("sem limite"); // disco
    await expect(rows.filter({ hasText: "Beta" })).toContainText("acima do limite");

    await page.getByRole("combobox", { name: "Ordenar por" }).selectOption("mem");
    await expect.poll(() => s.calls.some((c) => c.includes("sort=mem&order=desc"))).toBe(true);
    await expect(page.getByRole("row").nth(1)).toContainText("Beta"); // maior memória primeiro

    await page.getByRole("combobox", { name: "Filtrar por servidor" }).selectOption("local");
    await expect(page.getByRole("row").filter({ hasText: "Beta" })).toHaveCount(0);
    await page.getByRole("searchbox", { name: "Filtrar por tenant" }).fill("zzz");
    await expect(page.getByText("Nenhum tenant encontrado.")).toBeVisible();
  });

  test("abre um tenant, vê os ambientes e desliga com motivo obrigatório", async ({ page }) => {
    const s = await setup(page);
    await page.goto("/#/operations");
    await page.getByRole("row").filter({ hasText: "Beta" }).getByRole("button", { name: "Ver ambientes" }).click();
    const env = page.getByRole("row").filter({ hasText: "estoque" });
    await expect(env).toContainText("Ligado");
    await expect(env).toContainText("vps-2");
    await env.getByRole("button", { name: "Desligar" }).click();
    const confirm = page.getByRole("button", { name: "Desligar" }).last();
    await expect(confirm).toBeDisabled();
    await page.getByLabel("Motivo").fill("consumo acima do contratado");
    await confirm.click();
    await expect(page.getByText("estoque foi desligado.")).toBeVisible();
    expect(s.stops).toEqual([{ appId: "app9", reason: "consumo acima do contratado" }]);
  });

  test("atualiza sozinha a cada 30 s sem recarregar e mantém o que está na tela se uma leitura falhar", async ({ page }) => {
    await page.clock.install();
    const s = await setup(page);
    await page.goto("/#/operations");
    await expect(page.getByRole("row").filter({ hasText: "Acme" })).toBeVisible();
    const before = s.calls.length;
    await page.clock.fastForward(31_000);
    await expect.poll(() => s.calls.length).toBeGreaterThan(before);

    s.fail = true;
    await page.clock.fastForward(31_000);
    await expect(page.getByRole("row").filter({ hasText: "Acme" })).toBeVisible(); // os dados antigos continuam
  });

  test("mostra o estado vazio e o erro de leitura", async ({ page }) => {
    await setup(page, { servers: [], tenants: [] });
    await page.goto("/#/operations");
    await expect(page.getByText("Nenhum servidor cadastrado.")).toBeVisible();
    await expect(page.getByText("Nenhum tenant encontrado.")).toBeVisible();

    const failing = await setup(page, { servers: [], tenants: [], fail: true });
    await page.reload();
    expect(failing.fail).toBe(true);
    await expect(page.getByRole("alert")).toBeVisible();
  });

  test("o menu da central leva à Operação", async ({ page }) => {
    await setup(page);
    await page.goto("/");
    await page.getByRole("link", { name: "Operação" }).click();
    await expect(page.getByRole("heading", { name: "Operação", level: 1 })).toBeVisible();
    expect(localHost.id).toBe("local");
  });
});
