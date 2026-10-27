import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { FakeCentral, type FakeTenant } from "./central_support";

const GB = 1024 ** 3;

function tenant(id: string, name: string, over: Partial<FakeTenant> = {}): FakeTenant {
  return { id, slug: name.toLowerCase(), name, state: "active", host: `${name.toLowerCase()}.exemplo.com`, company: {}, appsStopped: false, createdAt: "2026-10-01T00:00:00Z", hostId: "local", hostName: "Servidor local", ...over };
}

async function setup(page: Page) {
  const c = new FakeCentral();
  c.authed = true;
  c.tenants = [
    tenant("t1", "Alfa", { used: { memory: 2 * GB, cpu: 500, disk: 3 * GB, running: 1, created: 2 } }), // sem cota
    tenant("t2", "Beta", { limits: { memoryMb: 4096, maxRunning: 10 }, used: { memory: 3.4 * GB, cpu: 800, disk: 6 * GB, running: 2, created: 3 } }), // 85% da memória
    tenant("t3", "Gama", { limits: { memoryMb: 2048, maxRunning: 2 }, used: { memory: 2 * GB, cpu: 1500, disk: 10 * GB, running: 2, created: 8 } }), // no limite
    tenant("t4", "Delta"), // ainda sem medição
  ];
  await c.install(page);
  return c;
}

test.describe("Medidores na lista de tenants", () => {
  test("cada linha mostra o consumo, a proporção da cota e o estado em texto", async ({ page }) => {
    await setup(page);
    await page.goto("/");
    const row = (name: string) => page.getByRole("row").filter({ hasText: name });

    await expect(row("Alfa")).toContainText("2 GB"); // sem cota: só o valor
    await expect(row("Alfa")).toContainText("sem limite");
    await expect(row("Alfa").getByRole("meter")).toHaveCount(0);

    await expect(row("Beta")).toContainText("3,4 GB de 4 GB");
    await expect(row("Beta")).toContainText("perto do limite");
    await expect(row("Beta").getByRole("meter", { name: "Memória" })).toHaveAttribute("aria-valuenow", "85");

    await expect(row("Gama")).toContainText("acima do limite");
    await expect(row("Gama").getByRole("meter", { name: "ambientes ligados" })).toHaveAttribute("aria-valuenow", "100");

    await expect(row("Delta")).toContainText("medindo…");
    await expect(page.getByText("Servidor local").first()).toBeVisible();
  });

  test("ordena por consumo, com uma só chamada à lista", async ({ page }) => {
    const c = await setup(page);
    await page.goto("/");
    await expect(page.getByRole("row").nth(1)).toContainText("Alfa"); // por nome
    const before = c.calls.filter((x) => x.endsWith("/api/v1/central/tenants")).length;
    await page.getByRole("combobox", { name: "Ordenar por" }).selectOption("disk");
    await expect.poll(() => c.calls.filter((x) => x.endsWith("/api/v1/central/tenants")).length).toBe(before + 1);
    expect(c.calls.filter((x) => /\/tenants\/[^/]+\//.test(x)).length).toBe(0); // nenhuma consulta por tenant
  });

  test("a lista não tem violações de acessibilidade (WCAG 2.1 AA)", async ({ page }) => {
    await setup(page);
    await page.goto("/");
    await expect(page.getByRole("row").filter({ hasText: "Beta" })).toBeVisible();
    const result = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
    expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`)).toEqual([]);
  });
});
