import { expect, test } from "@playwright/test";
import { FakeCentral, localHost, type FakeTenant } from "./central_support";

const vps2 = {
  ...localHost, id: "h1", kind: "remote", name: "vps-2", address: "https://host2.acme.com",
  memory: { total: 64 * 1024 ** 3, used: 4 * 1024 ** 3, reserved: 2 * 1024 ** 3, limitPct: 90, limit: 57 * 1024 ** 3 },
};

function tenant(over: Partial<FakeTenant> = {}): FakeTenant {
  return {
    id: "t1", slug: "acme", name: "Acme", state: "active", host: "acme.exemplo.com", company: {}, appsStopped: false,
    createdAt: "2026-10-01T00:00:00Z", hostId: "local", hostName: "Servidor local", ...over,
  };
}

async function setup(page: import("@playwright/test").Page, hosts = [localHost, vps2], tn = tenant()) {
  const c = new FakeCentral();
  c.authed = true;
  c.hosts = hosts;
  c.tenants = [tn];
  await c.install(page);
  return c;
}

test.describe("Servidor do tenant na central", () => {
  test("o formulário de novo tenant pergunta o servidor só com mais de um e sugere o de mais folga", async ({ page }) => {
    const c = await setup(page, [localHost], tenant());
    await page.goto("/");
    await page.getByRole("button", { name: "Novo tenant" }).click();
    await expect(page.getByRole("combobox", { name: "Servidor de ambientes" })).toHaveCount(0);
    await page.getByRole("button", { name: "Cancelar" }).click();

    c.hosts = [localHost, vps2];
    await page.getByRole("button", { name: "Novo tenant" }).click();
    const select = page.getByRole("combobox", { name: "Servidor de ambientes" });
    await expect(select).toBeVisible();
    await expect(select).toContainText("vps-2 (sugerido)");
    await page.getByLabel("Nome", { exact: true }).fill("Beta");
    await page.getByLabel("Endereço (subdomínio)").fill("beta");
    await page.getByLabel("E-mails dos admins").fill("dono@beta.com");
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/v1/central/tenants"));
    await page.getByRole("button", { name: "Criar tenant" }).click();
    expect((await req).postDataJSON().hostId).toBe("h1");
  });

  test("mover o tenant: resumo, confirmação, fila, cancelar e apagar a cópia antiga", async ({ page }) => {
    const c = await setup(page);
    await page.goto("/#/tenants/t1");
    await expect(page.getByRole("heading", { name: "Servidor de ambientes" })).toBeVisible();
    await expect(page.getByText("Servidor local").first()).toBeVisible();

    await page.getByRole("button", { name: "Mover tenant", exact: true }).click();
    await expect(page.getByRole("button", { name: "Mover o tenant" })).toBeDisabled();
    await page.getByRole("combobox", { name: "Servidor de destino" }).click();
    await page.getByRole("option", { name: "vps-2" }).click();
    await expect(page.getByText("2 ambiente(s), 1 ligado(s)")).toBeVisible();
    await expect(page.getByText("3 GB de dados e 1 GB de backups")).toBeVisible();
    await expect(page.getByText("Começa agora")).toBeVisible();
    await page.getByRole("button", { name: "Mover o tenant" }).click();
    await expect(page.getByRole("status").filter({ hasText: "Na fila: posição 1" })).toBeVisible();
    expect(c.audit[0]?.action).toBe("tenant.move.start");

    // o worker segue: copiando, com progresso e um estado por ambiente
    c.tenants[0]!.move!.state = "copying";
    await expect(page.getByText("Copiando os dados e os backups…")).toBeVisible({ timeout: 8000 });
    await expect(page.getByRole("meter", { name: "Progresso da cópia" })).toBeVisible();
    await expect(page.getByText("Orçamento: Copiando")).toBeVisible();
    await expect(page.getByRole("button", { name: "Mover tenant", exact: true })).toHaveCount(0);

    // concluído: o tenant já está no destino e a cópia antiga espera confirmação
    c.tenants[0]!.move!.state = "awaiting_cleanup";
    c.tenants[0]!.hostId = "h1";
    c.tenants[0]!.hostName = "vps-2";
    await expect(page.getByText(/já funciona no novo servidor/)).toBeVisible({ timeout: 8000 });
    await page.getByRole("button", { name: "Apagar a cópia antiga" }).click();
    await expect(page.getByRole("button", { name: "Apagar a cópia antiga" })).toHaveCount(0);
    expect(c.audit[0]?.action).toBe("tenant.move.cleanup");
  });

  test("cancela uma movimentação em andamento", async ({ page }) => {
    const c = await setup(page);
    c.startMove(c.tenants[0]!, "h1", "copying");
    await page.goto("/#/tenants/t1");
    await expect(page.getByText("Copiando os dados e os backups…")).toBeVisible();
    await page.getByRole("button", { name: "Cancelar a movimentação" }).click();
    await expect(page.getByRole("button", { name: "Cancelar a movimentação" })).toHaveCount(0, { timeout: 8000 });
    expect(c.audit[0]?.action).toBe("tenant.move.cancel");
    await expect(page.getByRole("button", { name: "Mover tenant", exact: true })).toBeVisible();
  });

  test("a prévia recusada explica o motivo e não deixa confirmar", async ({ page }) => {
    const c = await setup(page);
    c.previewReason = "disk";
    await page.goto("/#/tenants/t1");
    await page.getByRole("button", { name: "Mover tenant", exact: true }).click();
    await page.getByRole("combobox", { name: "Servidor de destino" }).click();
    await page.getByRole("option", { name: "vps-2" }).click();
    await expect(page.getByRole("alert")).toContainText("espaço livre suficiente");
    await expect(page.getByRole("button", { name: "Mover o tenant" })).toBeDisabled();
  });

  test("ambientes fora do servidor do tenant são avisados", async ({ page }) => {
    const c = await setup(page);
    c.misplaced["t1"] = [{ appId: "a2", appName: "Estoque", hostId: "h1" }];
    await page.goto("/#/tenants/t1");
    await expect(page.getByText("1 ambiente(s) deste tenant estão fora do servidor dele")).toBeVisible();
  });

  test("servidor perdido: reatribui digitando o endereço do tenant", async ({ page }) => {
    const lost = { ...vps2, id: "h9", name: "vps-9", state: "lost", rawState: "lost" };
    const c = await setup(page, [localHost, vps2, lost], tenant({ hostId: "h9", hostName: "vps-9" }));
    await page.goto("/#/tenants/t1");
    await expect(page.getByText("Perdido").first()).toBeVisible();
    await page.getByRole("button", { name: "Reatribuir servidor" }).click();
    await page.getByRole("combobox", { name: "Servidor de destino" }).click();
    await page.getByRole("option", { name: "vps-2" }).click();
    await expect(page.getByRole("button", { name: "Reatribuir servidor" }).last()).toBeDisabled();
    await page.getByLabel(/Digite acme/).fill("acme");
    await page.getByRole("button", { name: "Reatribuir servidor" }).last().click();
    await expect.poll(() => c.audit[0]?.action).toBe("tenant.server.reassign");
  });

  test("a lista de servidores do multi-tenant mostra os tenants, não os ambientes", async ({ page }) => {
    const withTenants = { ...vps2, environments: 3, running: 1, tenants: 1, tenantList: [{ id: "t1", slug: "acme", name: "Acme", apps: 3, running: 1 }] };
    await setup(page, [localHost, withTenants]);
    await page.goto("/#/hosts");
    const row = page.getByRole("row").filter({ hasText: "vps-2" });
    await expect(row.getByRole("button", { name: "Ambientes" })).toHaveCount(0);
    await row.getByRole("button", { name: "Tenants" }).click();
    await expect(page.getByRole("link", { name: "Acme" })).toBeVisible();
    await expect(page.getByText("1 ligado(s) de 3")).toBeVisible();
  });
});
