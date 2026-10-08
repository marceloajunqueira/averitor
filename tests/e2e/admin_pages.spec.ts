import { expect, test } from "@playwright/test";
import { admin, mockApi, state } from "./support";

const readyApp = {
  id: "app1",
  name: "orcamento",
  areaId: "a1",
  areaName: "Financeiro",
  recipeId: "r1",
  publicUrl: "https://orcamento.apps.acme.com",
  terminalEnabled: false,
  aiKeyId: "k1",
  workspaceState: "stopped",
  lastPublicationStatus: "success",
  createdAt: "2026-01-01T00:00:00Z",
};

test.describe("Apps", () => {
  test("criar app é um botão de ícone no topo e a linha do app tem ações em ícones", async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await mockApi(page, state(admin));
    await page.route("**/api/v1/apps", (r) => r.fulfill({ json: [readyApp] }));
    await page.goto("/admin/apps");
    const create = page.getByRole("button", { name: "Criar app" });
    await expect(create).toBeVisible();
    const box = await create.boundingBox();
    expect(box!.x).toBeGreaterThan(700); // canto direito
    expect(box!.y).toBeLessThan(160);
    await expect(page.getByText("orcamento", { exact: true })).toBeVisible();
    await expect(page.getByRole("button", { name: "Editar" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Excluir" })).toBeVisible();
    await expect(
      page.getByRole("combobox", { name: "Filtrar por área" }),
    ).toBeVisible();
    await create.click();
    await expect(page).toHaveURL(/\/admin\/apps\/new$/);
  });

  test("o filtro por área esconde apps de outras áreas", async ({ page }) => {
    await mockApi(page, state(admin));
    await page.route("**/api/v1/areas", (r) =>
      r.fulfill({
        json: [
          { id: "a1", name: "Financeiro", slug: "financeiro", members: 1 },
          { id: "a2", name: "RH", slug: "rh", members: 0 },
        ],
      }),
    );
    await page.route("**/api/v1/apps", (r) => r.fulfill({ json: [readyApp] }));
    await page.goto("/admin/apps");
    await expect(page.getByText("1 apps")).toBeVisible();
    await page
      .getByRole("combobox", { name: "Filtrar por área" })
      .selectOption({ label: "RH" });
    await expect(page.getByText("Nenhum app com esses filtros.")).toBeVisible();
  });

  test("Editar abre o formulário com área, pasta e chave de IA", async ({
    page,
  }) => {
    await mockApi(page, state(admin));
    await page.route("**/api/v1/apps", (r) => r.fulfill({ json: [readyApp] }));
    await page.goto("/admin/apps");
    await page.getByRole("button", { name: "Editar" }).click();
    await expect(page.getByRole("button", { name: "Salvar" })).toBeVisible();
    await expect(page.getByText("Terminal liberado para a área")).toBeVisible();
  });
});

test("Apps: filtra por ligados e pausados e mostra quem está com o editor aberto", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route("**/api/v1/apps", (r) =>
    r.fulfill({
      json: [
        { ...readyApp, workspaceState: "running", inUseBy: "João Souza" },
        {
          ...readyApp,
          id: "app2",
          name: "relatorio",
          workspaceState: "stopped",
        },
      ],
    }),
  );
  await page.goto("/admin/apps");
  await expect(page.getByText("Em uso por João Souza")).toBeVisible();
  const filter = page.getByRole("combobox", { name: "Filtrar por situação" });
  await filter.selectOption({ label: "Ligados" });
  await expect(page.getByText("2 apps")).toHaveCount(0);
  await expect(page.getByText("1 apps")).toBeVisible();
  await expect(page.getByText("orcamento", { exact: true })).toBeVisible();
  await expect(page.getByText("relatorio", { exact: true })).toHaveCount(0);
  await filter.selectOption({ label: "Em pausa" });
  await expect(page.getByText("relatorio", { exact: true })).toBeVisible();
  await expect(page.getByText("orcamento", { exact: true })).toHaveCount(0);
  await filter.selectOption({ label: "Com editor aberto" });
  await expect(page.getByText("orcamento", { exact: true })).toBeVisible();
  await expect(page.getByText("relatorio", { exact: true })).toHaveCount(0);
});

test("Apps: Liberar bloqueio fica na linha, só vale com o editor em uso, e não existe Assumir", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route("**/api/v1/apps", (r) =>
    r.fulfill({
      json: [
        { ...readyApp, workspaceState: "running", inUseBy: "João Souza" },
        {
          ...readyApp,
          id: "app2",
          name: "relatorio",
          workspaceState: "running",
        },
      ],
    }),
  );
  await page.goto("/admin/apps");
  const release = page.getByRole("button", { name: "Liberar bloqueio" });
  await expect(release).toHaveCount(2);
  await expect(release.first()).toBeEnabled();
  await expect(release.nth(1)).toBeDisabled();
  const req = page.waitForRequest(
    (r) =>
      r.url().endsWith("/api/v1/apps/app1/workspace/lock/release") &&
      r.method() === "POST",
  );
  await release.first().click();
  await req;
  await page.getByRole("button", { name: "Editar" }).first().click();
  await expect(page.getByRole("button", { name: "Assumir" })).toHaveCount(0);
});

test("Apps no celular: Liberar bloqueio, Editar, Depurar e Excluir ficam no menu de três pontos", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await mockApi(page, state(admin));
  await page.route("**/api/v1/apps", (r) =>
    r.fulfill({
      json: [{ ...readyApp, workspaceState: "running", inUseBy: "João Souza" }],
    }),
  );
  await page.goto("/admin/apps");
  await expect(
    page.getByRole("button", { name: "Abrir editor" }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Editar" })).toHaveCount(0);
  await page.getByRole("button", { name: "Mais ações" }).click();
  for (const name of ["Liberar bloqueio", "Editar", "Depurar", "Excluir"])
    await expect(page.getByRole("menuitem", { name })).toBeVisible();
  await page.getByRole("menuitem", { name: "Editar" }).click();
  await expect(page.getByRole("button", { name: "Salvar" })).toBeVisible();
});

test("Apps: ambiente em andamento mostra uma barra de progresso na linha", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route("**/api/v1/apps", (r) =>
    r.fulfill({
      json: [
        {
          ...readyApp,
          workspaceState: "stopped",
          activity: { kind: "start", queued: true, position: 2 },
        },
      ],
    }),
  );
  await page.goto("/admin/apps");
  await expect(
    page.getByRole("progressbar", { name: "Na fila para ligar (posição 2)" }),
  ).toBeVisible();
});

test.describe("Operação", () => {
  test("mostra cartões de resumo e os ambientes em cartões compactos", async ({
    page,
  }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/operations");
    await expect(page.getByText("Ambientes ligados")).toBeVisible();
    await expect(page.getByText("1/20")).toBeVisible();
    await expect(page.getByText("orcamento")).toBeVisible();
  });
});

test.describe("Auditoria", () => {
  test("é uma tabela ordenável com filtros", async ({ page }) => {
    await mockApi(page, state(admin));
    await page.goto("/admin/audit");
    const rows = page.locator("tbody tr");
    await expect(rows).toHaveCount(3);
    await expect(rows.first()).toContainText("maria@acme.com"); // mais recente primeiro
    await page.getByRole("button", { name: "Ordenar por Pessoa" }).click();
    await expect(rows.first()).toContainText("ana@acme.com");
    await page
      .getByRole("combobox", { name: "Pessoa" })
      .selectOption("maria@acme.com");
    await expect(rows).toHaveCount(1);
    await expect(page.getByText("1 de 3 registros")).toBeVisible();
    await page.getByRole("button", { name: "Limpar filtros" }).click();
    await expect(rows).toHaveCount(3);
    await page
      .getByRole("searchbox", { name: "Buscar nos registros" })
      .fill("orcamento");
    await expect(rows).toHaveCount(1);
  });

  test("mostra os envios ao repositório e o resultado das publicações com os selos", async ({
    page,
  }) => {
    await mockApi(page, state(admin));
    let query = "";
    await page.route("**/api/v1/audit**", (r) => {
      query = new URL(r.request().url()).search;
      return r.fulfill({
        json: [
          {
            id: "e4",
            ts: "2026-01-03T11:00:00Z",
            action: "repo.push",
            targetType: "app",
            targetId: "app1",
            details: {
              branch: "main",
              sha: "bbbb2222",
              message: "ajusta o relatório",
              pusher: "carlos",
              origin: "external",
              outsideCraftero: true,
            },
          },
          {
            id: "e5",
            ts: "2026-01-03T11:02:00Z",
            action: "publication.finished",
            targetType: "app",
            targetId: "app1",
            details: {
              result: "failed",
              failedStage: "building",
              publicationId: "p0",
            },
          },
        ],
      });
    });
    await page.goto("/admin/audit?app=app1");
    await expect.poll(() => query).toContain("app=app1");
    const push = page.locator("tbody tr", { hasText: "Envio ao repositório" });
    await expect(push).toContainText("ramo main");
    await expect(push).toContainText("bbbb2222");
    await expect(push).toContainText("fora do Craftero");
    await expect(push).toContainText("fora do ambiente de edição");
    const done = page.locator("tbody tr", { hasText: "Publicação concluída" });
    await expect(done).toContainText("falhou");
    await expect(
      done.getByRole("link", { name: "Ver publicação" }),
    ).toBeVisible();
  });
});

test("Apps: o erro ao retomar um ambiente aparece no card do app (limite atingido)", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route("**/api/v1/apps", (r) =>
    r.fulfill({
      json: [
        { ...readyApp, workspaceState: "stopped" },
        {
          ...readyApp,
          id: "app2",
          name: "relatorio",
          workspaceState: "stopped",
        },
      ],
    }),
  );
  await page.route("**/api/v1/apps/app2/workspace/start", (r) =>
    r.fulfill({
      status: 503,
      json: { error: { code: "capacity.full" } },
    }),
  );
  await page.goto("/admin/apps");
  await page.getByRole("button", { name: "Retomar" }).nth(1).click();
  const alert = page
    .getByRole("alert")
    .filter({ hasText: "limite de ambientes ligados" });
  await expect(alert).toBeVisible();
  // a mensagem fica dentro do card do app que falhou
  await expect(
    page.locator(".app").filter({ hasText: "relatorio" }).getByRole("alert"),
  ).toBeVisible();
});
