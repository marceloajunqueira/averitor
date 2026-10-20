import { expect, test } from "@playwright/test";
import { admin, aiUsage, mockApi, state } from "./support";

test.describe("Consumo de IA", () => {
  test("o admin vê o consumo por app, o total e o motivo das últimas falhas", async ({ page }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/ai-usage");
    await expect(page.getByRole("heading", { name: "Consumo de IA", level: 1 })).toBeVisible();
    await expect(page.getByRole("link", { name: "Consumo de IA" })).toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("cell", { name: "orcamento" }).first()).toBeVisible();
    await expect(page.getByText("Rate limit reached for tokens per minute")).toBeVisible();
    await expect(page.getByText("Maria Silva").first()).toBeVisible();
    // o que explica um 429: tamanho do pedido, simultâneas e os cabeçalhos de limite do provedor
    await expect(page.getByText("90 KB · 14 mensagens · 6 ferramentas · máx. 8.192 tokens de saída")).toBeVisible();
    await expect(page.getByText("retry-after=11; x-ratelimit-remaining-tokens=0")).toBeVisible();
    await expect(page.getByText("AI_PROXY=1")).toHaveCount(0);
    await expect(page.getByRole("link", { name: "Exportar CSV" }).or(page.getByRole("button", { name: "Exportar CSV" }))).toBeVisible();
  });

  test("trocar o agrupamento e o período consulta de novo com o filtro", async ({ page }) => {
    await mockApi(page, state(admin));
    const asked: string[] = [];
    await page.route("**/api/v1/ai/usage?**", (route) => {
      asked.push(new URL(route.request().url()).search);
      return route.fulfill({ json: aiUsage(new URL(route.request().url()).searchParams.get("groupBy") ?? "app") });
    });
    await page.goto("/admin/ai-usage");
    await expect(page.getByRole("cell", { name: "orcamento" }).first()).toBeVisible();
    await page.getByLabel("Agrupar por").selectOption("user");
    await expect(page.getByRole("cell", { name: "(sem pessoa no editor)" })).toBeVisible();
    await page.getByLabel("Agrupar por").selectOption("minute");
    await expect(page.getByRole("cell", { name: "2026-10-20T10:15" })).toBeVisible();
    await page.getByLabel("Até").fill("2026-10-10");
    await expect.poll(() => asked.at(-1)).toContain("to=2026-10-10");
    expect(asked.at(-1)).toContain("groupBy=minute");
  });

  test("com o proxy desligado a tela explica como ligar", async ({ page }) => {
    await mockApi(page, state(admin));
    await page.route("**/api/v1/ai/usage?**", (route) => route.fulfill({ json: aiUsage("app", false) }));
    await page.goto("/admin/ai-usage");
    await expect(page.getByText("AI_PROXY=1")).toBeVisible();
    await expect(page.getByText("Nenhuma chamada de IA neste período.")).toBeVisible();
  });

  test("quem não é admin não vê o item no menu nem abre a página", async ({ page }) => {
    await mockApi(page, state({ ...admin, user: { ...admin.user, role: "user" } }));
    await page.goto("/admin/ai-usage");
    await expect(page.getByRole("link", { name: "Consumo de IA" })).toHaveCount(0);
    await expect(page.getByText("Você não tem permissão para isso.")).toBeVisible();
  });
});
