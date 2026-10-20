import { expect, test } from "@playwright/test";
import { FakeCentral } from "./central_support";

test.describe("Acesso à central", () => {
  test("sem provedor de login ativo o primeiro acesso é pelo token da instalação", async ({ page }) => {
    const c = new FakeCentral();
    c.setupOpen = true;
    await c.install(page);
    await page.goto("/");
    await expect(page.getByText("A central ainda não tem login configurado")).toBeVisible();
    await page.getByLabel("Token de configuração").fill("errado");
    await page.getByRole("button", { name: "Entrar" }).click();
    await expect(page.getByRole("alert")).toContainText("Token de configuração inválido");
    await page.getByLabel("Token de configuração").fill("token-de-teste");
    await page.getByRole("button", { name: "Entrar" }).click();
    await expect(page.getByRole("navigation", { name: "Seções da central" })).toBeVisible();
    await expect(page.getByText("ana@acme.com").first()).toBeVisible();
  });

  test("com login ativo a tela oferece só o botão de entrar, sem o campo de token", async ({ page }) => {
    const c = new FakeCentral();
    await c.install(page);
    await page.goto("/");
    await expect(page.getByRole("link", { name: "Entrar com minha conta" })).toBeVisible();
    await expect(page.getByLabel("Token de configuração")).toHaveCount(0);
  });

  test("a sessão expirada volta ao login", async ({ page }) => {
    const c = new FakeCentral();
    c.authed = true;
    await c.install(page);
    await page.goto("/");
    await expect(page.getByRole("heading", { name: "Tenants" })).toBeVisible();
    c.authed = false;
    await page.getByRole("link", { name: "Auditoria" }).click();
    await expect(page.getByRole("link", { name: "Entrar com minha conta" })).toBeVisible();
  });

  test("super admins: o fixo não sai, o cadastrado sim, e duplicado é recusado", async ({ page }) => {
    const c = new FakeCentral();
    c.authed = true;
    await c.install(page);
    await page.goto("/#/super-admins");
    await expect(page.getByRole("cell", { name: "ana@acme.com" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Remover" })).toHaveCount(0);

    await page.getByLabel("E-mail").fill("bia@acme.com");
    await page.getByRole("button", { name: "Adicionar" }).click();
    await expect(page.getByRole("cell", { name: "bia@acme.com" })).toBeVisible();
    await page.getByLabel("E-mail").fill("bia@acme.com");
    await page.getByRole("button", { name: "Adicionar" }).click();
    await expect(page.getByRole("alert")).toContainText("já é de um super admin");

    await page.getByRole("button", { name: "Remover" }).click();
    await expect(page.getByRole("cell", { name: "bia@acme.com" })).toHaveCount(0);
  });

  test("o provedor de login nunca mostra o segredo salvo", async ({ page }) => {
    const c = new FakeCentral();
    c.authed = true;
    await c.install(page);
    await page.goto("/#/login");
    await page.getByLabel("Emissor (issuer)").fill("https://idp.acme.com");
    await page.getByLabel("Identificador do cliente").fill("central");
    await page.getByLabel("Segredo do cliente").fill("s3gredo");
    await page.getByRole("button", { name: "Salvar" }).click();
    await expect(page.getByText("Login salvo.")).toBeVisible();
    await expect(page.getByText("Em branco mantém o segredo atual.").last()).toBeVisible();
    expect(await page.content()).not.toContain("s3gredo");
  });
});
