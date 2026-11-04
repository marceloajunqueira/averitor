import AxeBuilder from "@axe-core/playwright";
import { expect, test, type Page } from "@playwright/test";
import { FakeCentral, localHost } from "./central_support";

const SECTIONS = ["Tenants", "Operação", "Servidores", "Backup", "Super admins", "Auditoria", "Login da central"];

async function setup(page: Page) {
  const c = new FakeCentral();
  c.authed = true;
  c.tenants = [{ id: "t1", slug: "acme", name: "Acme", state: "active", host: "acme.exemplo.com", company: {}, appsStopped: false, createdAt: "2026-10-01T00:00:00Z", hostId: "local", hostName: "Servidor local" }];
  await c.install(page);
  await page.route("**/api/v1/central/operations?**", (r) => r.fulfill({ json: { servers: [], tenants: [], refreshSeconds: 30 } }));
  return c;
}

test.describe("Menu lateral da central", () => {
  test("em tela larga o menu é fixo à esquerda, com as seções, o item atual e o rodapé", async ({ page }) => {
    await setup(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/");
    const nav = page.getByRole("navigation", { name: "Seções da central" });
    await expect(nav.getByRole("link")).toHaveText(SECTIONS);
    await expect(nav.getByRole("link", { name: "Tenants" })).toHaveAttribute("aria-current", "page");
    const box = await nav.boundingBox();
    expect(box!.x).toBeLessThan(20); // à esquerda
    await expect(page.getByRole("button", { name: "Abrir o menu" })).toBeHidden(); // sem botão de menu em tela larga

    await nav.getByRole("link", { name: "Operação" }).click();
    await expect(page).toHaveURL(/#\/operations$/);
    await expect(nav.getByRole("link", { name: "Operação" })).toHaveAttribute("aria-current", "page");
    await expect(nav.getByRole("link", { name: "Tenants" })).not.toHaveAttribute("aria-current", "page");

    // rodapé: pessoa, idioma e sair
    await expect(page.getByText("ana@acme.com")).toBeVisible();
    await expect(page.getByRole("combobox", { name: "Idioma" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Sair" })).toBeVisible();
  });

  test("em tela estreita o menu desliza, fecha ao escolher uma seção e com Esc devolve o foco", async ({ page }) => {
    await setup(page);
    await page.setViewportSize({ width: 600, height: 800 });
    await page.goto("/");
    const open = page.getByRole("button", { name: "Abrir o menu" });
    await expect(open).toBeVisible();
    await expect(page.getByRole("navigation", { name: "Seções da central" })).toBeHidden();
    await open.click();
    const nav = page.getByRole("navigation", { name: "Seções da central" });
    await expect(nav).toBeVisible();
    await expect(open).toHaveAttribute("aria-expanded", "true");
    await page.keyboard.press("Escape");
    await expect(nav).toBeHidden();
    await expect(open).toBeFocused();

    await open.click();
    await nav.getByRole("link", { name: "Servidores" }).click();
    await expect(nav).toBeHidden();
    await expect(page).toHaveURL(/#\/hosts$/);
  });

  test("dá para navegar só pelo teclado, com o foco visível, e o conteúdo recebe o foco ao trocar de seção", async ({ page }) => {
    await setup(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/");
    await expect(page.getByRole("heading", { name: "Tenants", level: 1 })).toBeVisible();
    await page.keyboard.press("Tab");
    await expect(page.getByText("Pular para o conteúdo")).toBeFocused();
    await page.keyboard.press("Tab");
    const first = page.getByRole("navigation", { name: "Seções da central" }).getByRole("link", { name: "Tenants" });
    await expect(first).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(page.getByRole("link", { name: "Operação" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/#\/operations$/);
    await expect(page.locator("main")).toBeFocused();
  });

  test("o idioma muda na hora e o sair encerra a sessão", async ({ page }) => {
    const c = await setup(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto("/");
    await page.getByRole("combobox", { name: "Idioma" }).selectOption("en-US");
    await expect(page.getByRole("navigation", { name: "Central sections" }).getByRole("link", { name: "Operations" })).toBeVisible();
    await page.getByRole("button", { name: "Sign out" }).click();
    await expect.poll(() => c.authed).toBe(false);
  });

  for (const scheme of ["light", "dark"] as const) {
    test(`tema ${scheme}: sem violações de acessibilidade em todas as seções, com o diálogo de criar tenant aberto`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme });
      await setup(page);
      await page.setViewportSize({ width: 1280, height: 800 });
      for (const route of ["/#/tenants", "/#/tenants/t1", "/#/operations", "/#/hosts", "/#/super-admins", "/#/audit", "/#/login"]) {
        await page.goto(route);
        await page.waitForLoadState("networkidle");
        const result = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
        expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`), route).toEqual([]);
      }
      await page.goto("/#/tenants");
      await page.getByRole("button", { name: "Novo tenant" }).click();
      await expect(page.getByLabel("Nome", { exact: true })).toBeVisible();
      const result = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
      expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`), "diálogo").toEqual([]);
    });
  }

  for (const scheme of ["light", "dark"] as const) {
    test(`tema ${scheme}: o diálogo de mover tenant, a lista com medidores e a cota não têm violações`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme });
      const c = await setup(page);
      c.hosts = [localHost, { ...localHost, id: "h1", kind: "remote", name: "vps-2" }];
      c.tenants[0]!.limits = { memoryMb: 4096, maxRunning: 3 };
      c.tenants[0]!.used = { memory: 3.5 * 1024 ** 3, cpu: 500, disk: 1024 ** 3, running: 3, created: 2 };
      await page.setViewportSize({ width: 1280, height: 800 });
      const axe = async (label: string) => {
        const result = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
        expect(result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(" | ")}`), label).toEqual([]);
      };
      await page.goto("/#/tenants");
      await expect(page.getByRole("row").filter({ hasText: "Acme" }).getByRole("meter").first()).toBeVisible();
      await axe("lista com medidores");
      await page.goto("/#/tenants/t1");
      await expect(page.locator("quota-card").getByRole("meter").first()).toBeVisible();
      await axe("cota do tenant");
      await page.getByRole("button", { name: "Mover tenant", exact: true }).click();
      await page.getByRole("combobox", { name: "Servidor de destino" }).click();
      await page.getByRole("option", { name: "vps-2" }).click();
      await expect(page.getByText("Começa agora")).toBeVisible();
      await axe("diálogo de mover tenant");
    });
  }
});
