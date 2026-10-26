import { expect, test } from "@playwright/test";
import { mockApi, state, user } from "./support";

const myApp = {
  id: "app1",
  name: "orcamento",
  areaName: "Financeiro",
  state: "stopped",
  publicUrl: "https://orcamento.apps.acme.com",
  canManagePublication: true,
};

const access = (over: object) => ({
  external: false,
  provider: "cloudflare",
  mode: "areas",
  areas: [{ id: "a1", name: "Financeiro", selected: true, locked: false }],
  emails: [],
  canPublic: true,
  domains: [],
  canDomain: false,
  members: 3,
  loginConfigured: false,
  ...over,
});

test.describe("Acesso aos apps com o Cloudflare Access", () => {
  test("sem domínios na integração a opção 'Aberto para o domínio' não aparece", async ({ page }) => {
    await mockApi(page, state(user));
    await page.route("**/api/v1/my/apps", (r) => r.fulfill({ json: [myApp] }));
    await page.route("**/api/v1/apps/app1/publication/access", (r) =>
      r.request().method() === "GET" ? r.fulfill({ json: access({}) }) : r.fallback(),
    );
    await page.goto("/apps/app1/publication");
    await page.getByRole("tab", { name: "Acesso" }).click();
    await expect(page.getByRole("radio", { name: /Aberto para as áreas selecionadas/ })).toBeVisible();
    await expect(page.getByRole("radio", { name: /Aberto para o domínio/ })).toHaveCount(0);
  });

  test("app já aberto para o domínio, mas a integração ficou sem domínios: fica bloqueado e diz onde configurar", async ({ page }) => {
    await mockApi(page, state(user));
    await page.route("**/api/v1/my/apps", (r) => r.fulfill({ json: [myApp] }));
    await page.route("**/api/v1/apps/app1/publication/access", (r) =>
      r.request().method() === "GET" ? r.fulfill({ json: access({ mode: "domain" }) }) : r.fallback(),
    );
    await page.goto("/apps/app1/publication");
    await page.getByRole("tab", { name: "Acesso" }).click();
    await expect(page.getByRole("radio", { name: /Aberto para o domínio/ })).toBeDisabled();
    await expect(page.getByText(/integração do Cloudflare .* não tem domínios de e-mail definidos/)).toBeVisible();
  });

  test("com domínios na integração, a opção fica disponível e lista os domínios", async ({ page }) => {
    await mockApi(page, state(user));
    await page.route("**/api/v1/my/apps", (r) => r.fulfill({ json: [myApp] }));
    await page.route("**/api/v1/apps/app1/publication/access", (r) =>
      r.request().method() === "GET"
        ? r.fulfill({ json: access({ mode: "domain", domains: ["acme.com"], canDomain: true }) })
        : r.fallback(),
    );
    await page.goto("/apps/app1/publication");
    await page.getByRole("tab", { name: "Acesso" }).click();
    const radio = page.getByRole("radio", { name: /Aberto para o domínio/ });
    await expect(radio).toBeEnabled();
    await expect(radio).toBeChecked();
    await expect(page.getByText("Domínios liberados: acme.com")).toBeVisible();
  });
});
