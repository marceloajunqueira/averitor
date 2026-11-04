import AxeBuilder from "@axe-core/playwright";
import { expect, test } from "@playwright/test";
import { admin, mockApi, publicationSummary, state, user } from "./support";

const myApp = {
  id: "app1",
  name: "orcamento",
  areaName: "Financeiro",
  state: "stopped",
  publicUrl: "https://orcamento.apps.acme.com",
  lastPublicationStatus: "success",
  terminalEnabled: false,
  canTerminal: false,
  publicationState: "live",
  visibility: "protected",
};

const TAGS = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"];

test("o admin vê o resumo, as variáveis sem segredos, o histórico e a aba de acesso", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.goto("/apps/app1/publication");
  await expect(
    page.getByRole("heading", { name: /Publicação/, level: 1 }),
  ).toBeVisible();
  await expect(page.getByRole("tab", { name: "Acesso" })).toBeVisible();
  await expect(page.getByText("No ar").first()).toBeVisible();
  await expect(page.getByText("Protegido e recebendo tráfego")).toBeVisible();
  await expect(page.getByRole("button", { name: "Republicar" })).toBeVisible();

  await page.getByRole("tab", { name: "Variáveis" }).click();
  await expect(page.getByText("API_TOKEN")).toBeVisible();
  await expect(page.getByText("https://api.acme.com")).toBeVisible();
  // o valor do segredo nunca chega à tela
  await expect(page.getByLabel("Definida")).toBeVisible();
  await expect(
    page.getByRole("button", { name: /Aplicar e reiniciar \(1\)/ }),
  ).toBeEnabled();

  await page.getByRole("tab", { name: "Histórico" }).click();
  await expect(page.getByText("Envio ao repositório").first()).toBeVisible();
  await expect(page.getByText("Falhou na etapa: Construindo")).toBeVisible();

  await page.getByRole("tab", { name: "Acesso" }).click();
  await expect(
    page.getByText("Aberto para as áreas selecionadas", { exact: true }),
  ).toBeVisible();
  await expect(page.getByLabel("E-mails liberados")).toHaveValue(
    "ana@acme.com",
  );
  await expect(page.getByText("Sincronizado", { exact: true })).toBeVisible();
  await expect(page.getByRole("radio", { name: /Público/ })).toBeEnabled();
});

test("variável com valor enorme não alarga a tabela: o valor é cortado e não há rolagem horizontal", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  const long = "sk-" + "A1b2C3d4".repeat(300);
  await page.route("**/api/v1/apps/app1/publication/env", (route) =>
    route.fulfill({
      json: {
        pendingChanges: 0,
        vars: [
          {
            name: "CHAVE_GIGANTE_" + "X".repeat(200),
            isSecret: false,
            required: false,
            source: "manual",
            state: "set",
            pending: false,
            set: true,
            value: long,
          },
        ],
      },
    }),
  );
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto("/apps/app1/publication");
  await page.getByRole("tab", { name: "Variáveis" }).click();
  const value = page.locator("env-panel .val .mono").first();
  await expect(value).toBeVisible();
  const overflow = await value.evaluate((el) => {
    const wrap = (el.getRootNode() as ShadowRoot).querySelector(".wrap")!;
    return {
      wrap: wrap.scrollWidth - wrap.clientWidth,
      page: document.documentElement.scrollWidth - document.documentElement.clientWidth,
    };
  });
  expect(overflow.wrap).toBeLessThanOrEqual(0);
  expect(overflow.page).toBeLessThanOrEqual(0);
  await expect(value).toHaveAttribute("title", long);
});

test("tornar o app público exige a escolha, o aviso e a confirmação", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  let body: unknown;
  await page.route("**/api/v1/apps/app1/publication/access", (r) => {
    if (r.request().method() === "PUT") {
      body = r.request().postDataJSON();
      return r.fulfill({ status: 204 });
    }
    return r.fallback();
  });
  await page.goto("/apps/app1/publication");
  await page.getByRole("tab", { name: "Acesso" }).click();
  await page.getByRole("radio", { name: /Público/ }).check();
  await expect(
    page.getByText(/Qualquer pessoa na internet abre/),
  ).toBeVisible();
  await expect(
    page.getByText(/Qualquer pessoa na internet poderá/),
  ).toBeVisible();
  const save = page.getByRole("button", { name: "Salvar" });
  await expect(save).toBeDisabled();
  await page.getByText("Entendo e quero tornar o app público").click();
  await expect(save).toBeEnabled();
  await save.click();
  await expect
    .poll(() => body)
    .toMatchObject({ mode: "public", confirm: true, areaIds: ["a1"] });
});

test("o membro liberado edita o acesso, mas não escolhe público", async ({
  page,
}) => {
  await mockApi(page, state(user));
  await page.route("**/api/v1/my/apps", (r) =>
    r.fulfill({ json: [{ ...myApp, canManagePublication: true }] }),
  );
  await page.route("**/api/v1/apps/app1/publication/access", (r) => {
    if (r.request().method() !== "GET") return r.fallback();
    return r.fulfill({
      json: {
        external: false,
        provider: "cloudflare",
        mode: "areas",
        areas: [
          { id: "a1", name: "Financeiro", selected: true, locked: false },
        ],
        emails: [],
        canPublic: false,
        domains: [],
        canDomain: false,
        members: 3,
        loginConfigured: false,
      },
    });
  });
  await page.goto("/apps/app1/publication");
  await page.getByRole("tab", { name: "Acesso" }).click();
  await expect(page.getByRole("radio", { name: /Público/ })).toBeDisabled();
  await expect(
    page.getByText("Somente o administrador pode tornar um app público."),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "Salvar" })).toBeDisabled();
});

test("o membro liberado vê a gestão (com o acesso) e sem excluir", async ({
  page,
}) => {
  await mockApi(page, state(user));
  await page.route("**/api/v1/my/apps", (r) =>
    r.fulfill({ json: [{ ...myApp, canManagePublication: true }] }),
  );
  await page.goto("/");
  await expect(
    page.getByText("Publicação: No ar", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Publicação", exact: true }).click();
  await expect(page).toHaveURL(/\/apps\/app1\/publication$/);
  await expect(page.getByRole("tab", { name: "Resumo" })).toBeVisible();
  await expect(page.getByRole("tab", { name: "Acesso" })).toBeVisible();
  await expect(page.getByRole("button", { name: /Excluir/ })).toHaveCount(0);
});

test("o membro sem liberação não vê o botão de publicação", async ({
  page,
}) => {
  await mockApi(page, state(user));
  await page.route("**/api/v1/my/apps", (r) =>
    r.fulfill({ json: [{ ...myApp, canManagePublication: false }] }),
  );
  await page.goto("/");
  await expect(
    page.getByText("Publicação: No ar", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Publicação", exact: true }),
  ).toHaveCount(0);
});

test("versão fixada: faixa, sem republicar e com a volta ao código mais recente", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route("**/api/v1/apps/app1/publication", (r) =>
    r.request().method() === "GET"
      ? r.fulfill({
          json: { ...publicationSummary, pinnedCommit: "aaaa1111dddd4444" },
        })
      : r.fallback(),
  );
  let unpinned = false;
  await page.route("**/api/v1/apps/app1/publication/unpin", (r) => {
    unpinned = true;
    return r.fulfill({ status: 202, json: { publicationId: "p9" } });
  });
  await page.goto("/apps/app1/publication");
  await expect(page.getByText(/Versão fixada: aaaa1111/)).toBeVisible();
  await expect(page.getByRole("button", { name: "Republicar" })).toHaveCount(0);
  await page
    .getByRole("button", { name: "Voltar a seguir o código mais recente" })
    .click();
  await expect.poll(() => unpinned).toBe(true);
});

test("voltar para uma versão pede confirmação com o aviso de compatibilidade de dados", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  let body: unknown;
  await page.route("**/api/v1/apps/app1/publication/rollback", (r) => {
    body = r.request().postDataJSON();
    return r.fulfill({ status: 202, json: { publicationId: "p8" } });
  });
  await page.goto("/apps/app1/publication");
  await page.getByRole("tab", { name: "Histórico" }).click();
  await page
    .getByRole("button", { name: "Voltar para esta versão" })
    .first()
    .click();
  await expect(
    page.getByText(/podem ser incompatíveis com a versão antiga/),
  ).toBeVisible();
  await page.getByRole("button", { name: "Confirmar" }).click();
  await expect.poll(() => body).toEqual({ publicationId: "p1", confirm: true });
});

test("uma publicação que falhou mostra a etapa e o log", async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route("**/api/v1/apps/app1/publication", (r) =>
    r.fulfill({
      json: {
        ...publicationSummary,
        state: "failed",
        latest: {
          ...publicationSummary.latest,
          id: "pf",
          state: "failed",
          stage: "failed",
          failedStage: "building",
          active: false,
        },
      },
    }),
  );
  await page.route("**/api/v1/apps/app1/publications/pf/log**", (r) =>
    r.fulfill({
      json: {
        text: "npm ERR! build quebrou",
        nextOffset: 22,
        done: true,
        truncated: false,
        source: "stored",
      },
    }),
  );
  await page.goto("/apps/app1/publication");
  await expect(page.getByText("Falhou na etapa: Construindo")).toBeVisible();
  await expect(page.getByText("npm ERR! build quebrou")).toBeVisible();
});

test("a tela de acesso negado abre sem login e é acessível", async ({
  page,
}) => {
  await page.route("**/api/v1/**", (r) =>
    r.fulfill({ status: 401, json: { error: { code: "unauthorized" } } }),
  );
  await page.goto("/apps-auth/denied?app=orcamento");
  await expect(
    page.getByRole("heading", { name: "Acesso negado" }),
  ).toBeVisible();
  await expect(page.getByText(/não tem acesso a orcamento/)).toBeVisible();
  const result = await new AxeBuilder({ page }).withTags(TAGS).analyze();
  expect(result.violations).toEqual([]);
});

test("o painel de publicação é acessível em todas as abas", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.goto("/apps/app1/publication");
  for (const tab of [
    "Resumo",
    "Variáveis",
    "Histórico",
    "Logs do app",
    "Acesso",
  ]) {
    await page.getByRole("tab", { name: tab }).click();
    await page.waitForLoadState("networkidle");
    const result = await new AxeBuilder({ page }).withTags(TAGS).analyze();
    expect(
      result.violations,
      `${tab}: ${result.violations.map((v) => v.id).join(", ")}`,
    ).toEqual([]);
  }
});

test("sem o gateway em uso, o painel de acesso só informa e as configurações escondem o login dos apps", async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route("**/api/v1/apps/app1/publication/access", (r) =>
    r.fulfill({
      json: {
        external: true,
        provider: "",
        mode: "areas",
        areas: [],
        emails: [],
        canPublic: true,
        members: 3,
        loginConfigured: false,
      },
    }),
  );
  await page.goto("/apps/app1/publication");
  await page.getByRole("tab", { name: "Acesso" }).click();
  await expect(page.getByText(/controlado fora do Averitor/)).toBeVisible();
  await expect(page.getByRole("radio")).toHaveCount(0);
  await expect(
    page.getByText(/login dos apps não está configurado/),
  ).toHaveCount(0);

  await page.route("**/api/v1/gateway/status", (r) =>
    r.fulfill({ json: { enabled: false } }),
  );
  await page.goto("/admin/settings?tab=publishing");
  await expect(
    page.getByText(/gateway de acesso aos apps não está em uso/),
  ).toBeVisible();
  await expect(page.getByText("Duração da sessão nos apps")).toHaveCount(0);
});
