import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";
import { admin, mockApi, state } from "./support";

const GB = 1024 ** 3;
const item = (used: number, limit: number | null) => ({
  used, limit, available: limit == null ? null : Math.max(0, limit - used),
  band: limit == null ? 0 : used / limit >= 1 ? 100 : used / limit >= 0.8 ? 80 : 0,
});
const usage = (hasLimits: boolean) => ({
  hasLimits, limits: {}, memory: item(2 * GB, hasLimits ? 4 * GB : null), cpu: item(1000, hasLimits ? 2000 : null), disk: item(3 * GB, hasLimits ? 3 * GB : null),
  running: item(2, hasLimits ? 3 : null), created: item(4, hasLimits ? 10 : null), real: { memBytes: GB, cpuMillis: 300 }, overLimit: hasLimits, measuredAt: "2026-10-27T14:00:00Z",
});

const workspaces = [
  { appId: "app1", appName: "orcamento", areaName: "Financeiro", state: "running", workspaceId: "w1", memBytes: 300 << 20, cpuMillis: 250, memLimitBytes: 2048 << 20, cpuLimitMillis: 1000, diskBytes: 120 << 20, diskLimitBytes: 300 << 20 },
];

async function multiTenant(page: import("@playwright/test").Page, hasLimits: boolean) {
  await mockApi(page, state(admin));
  await page.route("**/api/v1/operations", (r) => r.fulfill({ json: { running: 1, max: 3, workspaces, quota: { hasLimits, usage: usage(hasLimits) } } }));
}

test.describe("Operação do tenant com cota", () => {
  test("multi-tenant: só os ambientes do tenant e o card de cota, sem card de servidor", async ({ page }) => {
    await multiTenant(page, true);
    await page.goto("/admin/operations");
    await expect(page.getByRole("heading", { name: "Operação", level: 1 })).toBeVisible();
    await expect(page.getByRole("region", { name: "Servidor" })).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Servidor", exact: true })).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Ambientes", exact: true })).toBeVisible();
    await expect(page.getByText("orcamento")).toBeVisible();

    const quota = page.locator("quota-card");
    await expect(quota.getByRole("heading", { name: "Cota" })).toBeVisible();
    await expect(quota.getByText("2 GB de 4 GB")).toBeVisible();
    await expect(quota.getByText("Disponível: 2 GB")).toBeVisible();
    await expect(quota.getByRole("meter", { name: "ambientes ligados" })).toHaveAttribute("aria-valuenow", "67");
    await expect(quota.getByText("acima do limite").first()).toBeVisible(); // disco no limite
    await expect(page.getByText(/servidor/i).first()).toHaveCount(0);
  });

  test("sem limites definidos mostra o consumo e \"sem limite\"", async ({ page }) => {
    await multiTenant(page, false);
    await page.goto("/admin/operations");
    const quota = page.locator("quota-card");
    await expect(quota.getByText("sem limite").first()).toBeVisible();
    await expect(quota.getByRole("meter")).toHaveCount(0);
  });

  test("standalone continua com o card do servidor e sem cota", async ({ page }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/operations");
    await expect(page.getByRole("heading", { name: "Servidor", exact: true })).toBeVisible();
    await expect(page.locator("quota-card")).toHaveCount(0);
  });

  for (const scheme of ["light", "dark"] as const) {
    test(`tema ${scheme}: o card de cota da Operação do tenant não tem violações de acessibilidade`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme });
      await multiTenant(page, true);
      await page.goto("/admin/operations");
      await expect(page.locator("quota-card").getByRole("meter").first()).toBeVisible();
      const result = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
      expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`)).toEqual([]);
    });
  }
});
