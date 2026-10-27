import { expect, test, type Page } from "@playwright/test";
import { FakeCentral, type FakeTenant } from "./central_support";

function tenant(over: Partial<FakeTenant> = {}): FakeTenant {
  return { id: "t1", slug: "acme", name: "Acme", state: "active", host: "acme.exemplo.com", company: {}, appsStopped: false, createdAt: "2026-10-01T00:00:00Z", hostId: "local", hostName: "Servidor local", ...over };
}

async function setup(page: Page, tn = tenant()) {
  const c = new FakeCentral();
  c.authed = true;
  c.tenants = [tn];
  await c.install(page);
  return c;
}

test.describe("Cota do tenant na central", () => {
  test("mostra o consumo, salva a cota e avisa da sobrealocação", async ({ page }) => {
    const GB = 1024 ** 3;
    const c = await setup(page, tenant({ used: { memory: 2 * GB, cpu: 1000, disk: 3 * GB, running: 2, created: 4 } }));
    await page.goto("/#/tenants/t1");
    await expect(page.getByRole("heading", { name: "Cota", exact: true })).toBeVisible();
    await expect(page.getByText("sem limite").first()).toBeVisible();

    await page.getByLabel("Memória (MB)").fill("4096");
    await page.getByLabel("CPU (núcleos)").fill("2");
    await page.getByLabel("Ambientes ligados ao mesmo tempo").fill("2");
    c.overcommit = { hostId: "local", hostName: "Servidor local", committedBytes: 20 * GB, capacityBytes: 14 * GB };
    await page.getByRole("button", { name: "Salvar a cota" }).click();
    await expect(page.getByRole("status").filter({ hasText: "Cota salva." })).toContainText("somam 20 GB, mais do que a capacidade dele (14 GB)");
    expect(c.audit[0]?.action).toBe("tenant.limits");
    expect(c.tenants[0]!.limits).toMatchObject({ memoryMb: 4096, cpuMillis: 2000, maxRunning: 2, diskMb: null });

    // o consumo aparece frente ao limite, com o estado em texto: 2 de 2 ligados
    const root = page.locator("quota-card");
    await expect(root.getByText("2 GB de 4 GB")).toBeVisible();
    await expect(root.getByText("acima do limite").first()).toBeVisible();
    await expect(root.getByRole("meter", { name: "ambientes ligados" })).toHaveAttribute("aria-valuenow", "100");
    await expect(root.getByText("Nada foi desligado")).toBeVisible();
  });

  test("valores inválidos são recusados antes de enviar e vazio remove o limite", async ({ page }) => {
    const c = await setup(page, tenant({ limits: { maxRunning: 3 } }));
    await page.goto("/#/tenants/t1");
    await expect(page.getByLabel("Ambientes ligados ao mesmo tempo")).toHaveValue("3");
    await page.getByLabel("Memória (MB)").fill("0");
    await page.getByRole("button", { name: "Salvar a cota" }).click();
    await expect(page.getByRole("alert")).toContainText("números inteiros maiores que zero");
    expect(c.audit.length).toBe(0);

    await page.getByLabel("Memória (MB)").fill("");
    await page.getByLabel("Ambientes ligados ao mesmo tempo").fill("");
    await page.getByRole("button", { name: "Salvar a cota" }).click();
    await expect(page.getByText("Cota salva.")).toBeVisible();
    expect(Object.values(c.tenants[0]!.limits ?? {}).every((v) => v == null)).toBe(true);
  });

  test("criar tenant com cota opcional", async ({ page }) => {
    const c = await setup(page);
    await page.goto("/");
    await page.getByRole("button", { name: "Novo tenant" }).click();
    await page.getByLabel("Nome", { exact: true }).fill("Beta");
    await page.getByLabel("Endereço (subdomínio)").fill("beta");
    await page.getByLabel("E-mails dos admins").fill("dono@beta.com");
    await page.getByLabel("Apps criados").fill("5");
    await page.getByRole("button", { name: "Criar tenant" }).click();
    await expect(page.getByText("https://beta.exemplo.com/auth/invite")).toBeVisible();
    expect(c.lastCreate.limits).toMatchObject({ maxCreated: 5, memoryMb: null });
  });
});

test.describe("Recusa por cota no editor", () => {
  const me = { user: { id: "u1", email: "maria@acme.com", name: "Maria", role: "user" }, areas: [{ id: "a1", name: "Financeiro", slug: "financeiro" }] };
  const apps = [{ id: "app1", name: "orcamento", areaName: "Financeiro", state: "stopped", publicUrl: "", lastPublicationStatus: "success", terminalEnabled: false, canTerminal: false }];

  async function refuse(page: Page, error: { status: number; code: string; params?: Record<string, unknown> }) {
    await page.route("**/api/v1/me", (r) => r.fulfill({ json: me }));
    await page.route("**/api/v1/my/apps", (r) => r.fulfill({ json: apps }));
    await page.route("**/api/v1/my/apps/app1/open", (r) => r.fulfill({ status: error.status, json: { error: { code: error.code, params: error.params ?? {} } } }));
  }

  test("limite de ambientes ligados explica o uso e o próximo passo, sem nome de servidor", async ({ page }) => {
    await refuse(page, { status: 409, code: "tenant.limit.running", params: { limit: "running", current: 3, max: 3, needs: 4 } });
    await page.goto("/open/app1");
    await expect(page.getByText("Sua empresa já está usando 3 de 3 ambientes ligados ao mesmo tempo")).toBeVisible();
    await expect(page.getByText(/servidor/i)).toHaveCount(0);
  });

  test("limite menor que um ambiente diz que ele não pode ligar", async ({ page }) => {
    await refuse(page, { status: 409, code: "tenant.limit.memory", params: { limit: "memory", current: 0, max: 104857600, needs: 536870912 } });
    await page.goto("/open/app1");
    await expect(page.getByText("é menor do que este ambiente precisa")).toBeVisible();
    await expect(page.getByText(/Avise o administrador/)).toBeVisible();
  });

  test("tenant em manutenção pede para tentar de novo", async ({ page }) => {
    await refuse(page, { status: 409, code: "tenant.moving" });
    await page.goto("/open/app1");
    await expect(page.getByText("Sua empresa está em manutenção")).toBeVisible();
  });
});
