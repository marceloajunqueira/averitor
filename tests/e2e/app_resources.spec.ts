import { expect, test } from "@playwright/test";
import { admin, mockApi, state } from "./support";

const app = {
  id: "app1",
  name: "orcamento",
  areaId: "a1",
  areaName: "Financeiro",
  recipeId: "r1",
  publicUrl: "https://orcamento.apps.acme.com",
  terminalEnabled: false,
  publicationMgmtEnabled: false,
  visibility: "protected",
  aiKeyId: "k1",
  workspaceState: "stopped",
  lastPublicationStatus: "success",
  createdAt: "2026-01-01T00:00:00Z",
  memoryMB: 0,
  diskMB: 0,
};

test.describe("Memória e disco de um app", () => {
  test("no standalone o admin define os limites só deste app e vê o aviso quando o ambiente está ligado", async ({ page }) => {
    await mockApi(page, state({ ...admin, mode: "standalone", platform: true } as typeof admin));
    await page.route("**/api/v1/apps", (r) => r.fulfill({ json: [{ ...app, workspaceState: "running" }] }));
    let body: Record<string, number> = {};
    await page.route("**/api/v1/apps/app1/resources", (r) => {
      body = r.request().postDataJSON() as Record<string, number>;
      return r.fulfill({ json: { memoryMB: body.memoryMB, diskMB: body.diskMB, restartNeeded: true } });
    });
    await page.goto("/admin/apps");
    await page.getByRole("button", { name: "Mais ações" }).click();
    await page.getByRole("menuitem", { name: "Editar" }).click();
    await page.getByRole("spinbutton", { name: "Memória deste app (MB)" }).fill("6144");
    await page.getByRole("spinbutton", { name: "Disco deste app (MB)" }).fill("10240");
    await page.getByRole("button", { name: "Salvar" }).click();
    await expect.poll(() => body.memoryMB).toBe(6144);
    expect(body.diskMB).toBe(10240);
    await expect(page.getByText("só passa a usá-los na próxima vez que ligar")).toBeVisible();
  });

  test("sem a capacidade de operar a plataforma (multi-tenant, admin de área) os campos não aparecem", async ({ page }) => {
    await mockApi(page, state({ ...admin, mode: "multi-tenant", platform: false } as typeof admin));
    await page.route("**/api/v1/apps", (r) => r.fulfill({ json: [app] }));
    await page.goto("/admin/apps");
    await page.getByRole("button", { name: "Mais ações" }).click();
    await page.getByRole("menuitem", { name: "Editar" }).click();
    await expect(page.getByRole("button", { name: "Salvar" })).toBeVisible();
    await expect(page.getByRole("spinbutton", { name: "Memória deste app (MB)" })).toHaveCount(0);
  });
});
