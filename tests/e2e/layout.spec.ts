import { expect, test } from "@playwright/test";
import { admin, mockApi, state } from "./support";

test.describe("menu lateral e barra superior", () => {
  test("o menu fica à esquerda e agrupa Operação, Segurança e Auditoria em Governança", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await mockApi(page, state(admin));
    await page.goto("/admin/apps");
    const nav = page.locator("admin-shell nav");
    const box = await nav.boundingBox();
    expect(box!.x).toBeLessThan(40);
    expect(box!.width).toBeLessThan(320);
    await expect(nav.getByText("Governança")).toBeVisible();
    for (const name of ["Operação", "Segurança", "Auditoria"])
      await expect(nav.getByRole("link", { name })).toBeVisible();
    // Alertas não está no menu: fica no sino do topo
    await expect(nav.getByRole("link", { name: "Alertas" })).toHaveCount(0);
    await expect(nav.getByRole("link", { name: "Apps" })).toHaveAttribute(
      "aria-current",
      "page",
    );
  });

  test("sem barra no topo: sino, nome da pessoa e Sair ficam embaixo do menu, com o Averitor pequeno", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await mockApi(page, state(admin));
    await page.goto("/admin/apps");
    const aside = page.locator("admin-shell aside");
    await expect(page.locator("admin-shell header")).not.toBeVisible();
    const bell = aside.getByRole("link", { name: "Alertas não lidos: 1" });
    await expect(bell).toBeVisible();
    const box = await bell.boundingBox();
    expect(box!.x).toBeLessThan(80);
    expect(box!.y).toBeGreaterThan(500); // embaixo, e não no topo
    await expect(aside.getByText("Ana Admin")).toBeVisible();
    await expect(aside.getByRole("button", { name: "Sair" })).toBeVisible();
    const mini = aside.locator(".mini");
    await expect(mini).toHaveText("Averitor");
    const outBox = await aside
      .getByRole("button", { name: "Sair" })
      .boundingBox();
    expect((await mini.boundingBox())!.y).toBeGreaterThan(outBox!.y); // o nome do produto fica abaixo do Sair
    await bell.click();
    await expect(page).toHaveURL(/\/admin\/alerts$/);
    await expect(page.getByRole("heading", { name: "Alertas" })).toBeVisible();
  });

  test("o menu é estreito e, com logotipo, o topo mostra só o logotipo", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const s = state(admin);
    s.brand.logoUrl = "data:image/gif;base64,R0lGODlhAQABAAAAACw=";
    await mockApi(page, s);
    await page.goto("/admin/apps");
    const aside = page.locator("admin-shell aside");
    expect((await aside.boundingBox())!.width).toBeLessThanOrEqual(240);
    await expect(aside.locator(".brand img")).toBeVisible();
    await expect(aside.locator(".brand")).not.toContainText("Averitor");
    await expect(aside.locator(".mini")).toHaveText("Averitor");
  });

  test("em tela estreita o menu abre pelo botão e fecha ao escolher uma página", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 390, height: 800 });
    await mockApi(page, state(admin));
    await page.goto("/admin/apps");
    const apps = page
      .locator("admin-shell nav")
      .getByRole("link", { name: "Integrações" });
    await expect(apps).not.toBeVisible();
    await page.getByRole("button", { name: "Abrir o menu" }).click();
    await expect(apps).toBeVisible();
    await apps.click();
    await expect(page).toHaveURL(/\/admin\/integrations$/);
    await expect(apps).not.toBeVisible();
  });
});

test.describe("integrações", () => {
  test("o catálogo mostra os serviços com logotipo, separados por categoria", async ({
    page,
  }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/integrations");
    await expect(
      page.getByRole("tab", { name: "Origem do código" }),
    ).toBeVisible();
    await expect(
      page.getByRole("tab", { name: "Destino de publicação" }),
    ).toBeVisible();
    await expect(
      page.getByRole("tab", { name: "Provedores de login" }),
    ).toBeVisible();
    await expect(
      page.getByRole("img", { name: "GitHub" }).first(),
    ).toBeVisible();
    await expect(
      page.getByRole("img", { name: "Gitea" }).first(),
    ).toBeVisible();
    await page.getByRole("tab", { name: "Provedores de login" }).click();
    for (const name of ["Google", "Microsoft Entra ID", "Keycloak", "Okta"])
      await expect(page.getByRole("img", { name }).first()).toBeVisible();
  });

  test("GitHub: registrar o App é o caminho padrão e só pede a organização", async ({
    page,
  }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/integrations");
    await page.locator("button.tile", { hasText: "GitHub" }).click();
    await expect(
      page.getByRole("heading", { name: "Conectar GitHub" }),
    ).toBeVisible();
    await expect(
      page.getByRole("combobox", { name: "Como autenticar" }),
    ).toBeVisible();
    const register = page.getByRole("button", {
      name: "Registrar App no GitHub",
    });
    // a organização é opcional: sem ela o App fica na conta pessoal
    await expect(register).toBeEnabled();
    await expect(page.getByLabel("ID do App")).toHaveCount(0);
    await page.getByLabel("Organização do GitHub").fill("acme");
    const nav = page.waitForRequest((r) =>
      r.url().includes("/api/v1/github-app/register?org=acme"),
    );
    await register.click();
    await nav;
  });

  test("GitHub: quem já tem um App informa o ID e a chave privada", async ({
    page,
  }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/integrations");
    await page.locator("button.tile", { hasText: "GitHub" }).click();
    await page.getByRole("combobox", { name: "Como autenticar" }).click();
    await page.getByRole("option", { name: "Já tenho um GitHub App" }).click();
    await expect(page.getByLabel("ID do App")).toBeVisible();
    await expect(page.getByLabel("Chave privada do App")).toBeVisible();
    await expect(page.getByRole("button", { name: "Salvar" })).toBeVisible();
  });

  test("login com GitHub aparece no catálogo de login e exige domínios", async ({
    page,
  }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/integrations");
    await page.getByRole("tab", { name: "Provedores de login" }).click();
    await page.locator("button.tile", { hasText: "GitHub" }).click();
    await expect(
      page.getByLabel("Domínios de e-mail autorizados"),
    ).toBeVisible();
    await expect(page.getByText("Falta preencher: Client ID")).toBeVisible();
  });

  test("o destino de publicação pede o sufixo de domínio", async ({ page }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/integrations");
    await page.getByRole("tab", { name: "Destino de publicação" }).click();
    await page.locator("button.tile", { hasText: "Coolify" }).click();
    await expect(page.getByLabel("Sufixo de domínio dos apps")).toBeVisible();
  });
});

test("configurações trazem a personalização e não têm mais a chave de IA", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.goto("/admin/settings?tab=branding");
  await expect(
    page.getByRole("heading", { name: "Personalização" }),
  ).toBeVisible();
  await expect(page.getByText("Logotipo", { exact: true })).toBeVisible();
  await expect(page.getByLabel("Nome da empresa")).toHaveCount(0);
  await expect(page.getByLabel("Chave de acesso")).toHaveCount(0);
});

test("chaves de IA: lista os cadastros e quantos apps usam cada um", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.goto("/admin/ai-keys");
  await expect(page.getByText("Principal", { exact: true })).toBeVisible();
  await expect(page.getByText("Apps usando: 1")).toBeVisible();
});

test("sem provedor de login ativo a tela de entrada pede o token de configuração", async ({
  page,
}) => {
  await page.route("**/api/v1/me", (r) =>
    r.fulfill({ status: 401, json: { error: { code: "unauthorized" } } }),
  );
  await page.route("**/auth/providers", (r) => r.fulfill({ json: [] }));
  let sent = "";
  await page.route("**/auth/setup", async (r) => {
    sent = r.request().postData() ?? "";
    await r.fulfill({
      status: 401,
      json: { error: { code: "auth.setup_invalid" } },
    });
  });
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "Primeiro acesso" }),
  ).toBeVisible();
  const enter = page.getByRole("button", { name: "Entrar" });
  await expect(enter).toBeDisabled();
  await page.getByLabel("Token de configuração").fill("token-errado");
  await enter.click();
  await expect(page.getByText("Token de configuração inválido.")).toBeVisible();
  expect(sent).toContain("token-errado");
});

test('Operação: o estado "na fila" não cobre o nome do app no card', async ({
  page,
}) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await mockApi(page, state(admin));
  await page.route("**/api/v1/operations", (r) =>
    r.fulfill({
      json: {
        running: 0,
        max: 20,
        server: { memBytes: 90 << 20, cpuMillis: 40 },
        workspaces: [
          {
            appId: "app1",
            appName: "aplicativo-com-nome-comprido",
            areaName: "geral",
            state: "preparing",
            activity: { kind: "provision", queued: true, position: 11 },
            memBytes: 0,
            cpuMillis: 0,
            memLimitBytes: 2048 << 20,
            diskBytes: 0,
            diskLimitBytes: 2048 << 20,
            workspaceId: "w1",
          },
        ],
      },
    }),
  );
  await page.goto("/admin/operations");
  const chip = page.getByText("Na fila para o build (posição 11)");
  await expect(chip).toBeVisible();
  // largura de um card em tela estreita: o texto da fila não cabe ao lado do nome
  await page
    .locator(".ws")
    .first()
    .evaluate((el) => ((el as HTMLElement).style.width = "275px"));
  const title = (await page.locator(".ws-title").first().boundingBox())!;
  const c = (await chip.boundingBox())!;
  expect(title.width).toBeGreaterThan(80);
  const overlap =
    title.x < c.x + c.width &&
    c.x < title.x + title.width &&
    title.y < c.y + c.height &&
    c.y < title.y + title.height;
  expect(overlap).toBe(false);
});
