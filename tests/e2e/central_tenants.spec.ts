import { expect, test } from "@playwright/test";
import { FakeCentral } from "./central_support";

test.describe("Tenants na central", () => {
  test("criar, suspender, reativar, renomear e remover um tenant", async ({ page }) => {
    const c = new FakeCentral();
    c.authed = true;
    await c.install(page);
    await page.goto("/");
    await expect(page.getByText("Nenhum tenant cadastrado.")).toBeVisible();

    // criação: exige admin e mostra o link do convite uma única vez
    await page.getByRole("button", { name: "Novo tenant" }).click();
    await page.getByLabel("Nome", { exact: true }).fill("Acme");
    await page.getByLabel("Endereço (subdomínio)").fill("acme");
    await expect(page.getByRole("button", { name: "Criar tenant" })).toBeDisabled();
    await page.getByLabel("E-mails dos admins").fill("dono@acme.com");
    await page.getByRole("button", { name: "Criar tenant" }).click();
    await expect(page.getByText("https://acme.exemplo.com/auth/invite?token=tok0")).toBeVisible();
    await page.getByRole("button", { name: "Fechar" }).click();
    await expect(page.getByRole("cell", { name: "acme.exemplo.com" })).toBeVisible();

    // endereço repetido é recusado com a mensagem traduzida
    await page.getByRole("button", { name: "Novo tenant" }).click();
    await page.getByLabel("Nome", { exact: true }).fill("Outra");
    await page.getByLabel("Endereço (subdomínio)").fill("acme");
    await page.getByLabel("E-mails dos admins").fill("x@y.com");
    await page.getByRole("button", { name: "Criar tenant" }).click();
    await expect(page.getByRole("alert")).toContainText("Esse endereço já está em uso");
    await page.getByRole("button", { name: "Cancelar" }).click();

    // detalhe e suspensão com motivo obrigatório
    await page.getByRole("link", { name: "Acme" }).click();
    await expect(page.getByRole("heading", { name: "Acme" })).toBeVisible();
    await expect(page.getByText("dono@acme.com")).toBeVisible();
    await page.getByRole("button", { name: "Suspender" }).click();
    await expect(page.getByRole("button", { name: "Suspender" }).last()).toBeDisabled();
    await page.getByLabel("Motivo").fill("inadimplência");
    await page.getByRole("button", { name: "Suspender" }).last().click();
    await expect(page.getByText("Suspenso").first()).toBeVisible();
    await expect(page.getByText("inadimplência")).toBeVisible();
    await expect(page.getByRole("button", { name: "Reativar" })).toBeVisible();

    await page.getByRole("button", { name: "Reativar" }).click();
    await expect(page.getByRole("button", { name: "Suspender" })).toBeVisible();

    // renomear mostra o aviso do alias
    await page.getByRole("button", { name: "Renomear endereço" }).click();
    await page.getByLabel("Endereço (subdomínio)").fill("acme-br");
    await page.getByRole("button", { name: "Renomear endereço" }).last().click();
    await expect(page.getByText("Novo endereço: acme-br.exemplo.com")).toBeVisible();

    // remoção: mostra o que continua existindo fora do Averitor e exige digitar o endereço
    await page.getByRole("button", { name: "Remover tenant" }).click();
    await expect(page.getByText("Gitea da empresa (gitea)")).toBeVisible();
    await expect(page.getByText("orcamento (https://orcamento.apps.acme.com)")).toBeVisible();
    const confirm = page.getByRole("button", { name: "Remover tenant" }).last();
    await expect(confirm).toBeDisabled();
    await page.getByLabel("Motivo").fill("contrato encerrado");
    await page.getByLabel("Digite acme-br para confirmar").fill("acme");
    await expect(confirm).toBeDisabled();
    await page.getByLabel("Digite acme-br para confirmar").fill("acme-br");
    await confirm.click();
    await expect(page.getByText("Em remoção").first()).toBeVisible();
    await expect(page.getByText("Remoção definitiva em")).toBeVisible();
    await page.getByRole("button", { name: "Cancelar remoção" }).click();
    await expect(page.getByText("Suspenso").first()).toBeVisible();

    // tudo ficou na auditoria
    await page.getByRole("link", { name: "Auditoria" }).click();
    for (const label of ["Tenant criado", "Tenant suspenso", "Tenant reativado", "Endereço renomeado", "Remoção pedida", "Remoção cancelada"]) {
      await expect(page.getByRole("cell", { name: label })).toBeVisible();
    }
  });

  test("reenviar o convite mostra o novo link junto do botão, mesmo com a página rolada", async ({ page }) => {
    await page.setViewportSize({ width: 1000, height: 500 });
    const c = new FakeCentral();
    c.authed = true;
    c.tenants = [{ id: "t1", slug: "acme", name: "Acme", state: "active", host: "acme.exemplo.com", company: {}, appsStopped: false, createdAt: "2026-01-01T00:00:00Z" } as never];
    await c.install(page);
    await page.goto("/#/tenants/t1");
    await expect(page.getByRole("heading", { name: "Acme" })).toBeVisible();

    await page.getByRole("button", { name: "Enviar convite" }).scrollIntoViewIfNeeded();
    await page.getByRole("button", { name: "Enviar convite" }).click();
    await page.getByLabel("E-mail do admin").fill("dono@acme.com");
    await page.getByRole("button", { name: "Salvar", exact: true }).click();

    const link = page.getByText("https://acme.exemplo.com/auth/invite?token=novo1");
    await expect(link).toBeVisible();
    await expect(link).toBeInViewport();
    await expect(page.getByRole("button", { name: "Copiar link" })).toBeVisible();
  });

  test("a lista filtra por estado e por nome", async ({ page }) => {
    const c = new FakeCentral();
    c.authed = true;
    const base = { company: {}, appsStopped: false, createdAt: "2026-01-01T00:00:00Z" };
    c.tenants = [
      { id: "t1", slug: "acme", name: "Acme", state: "active", host: "acme.exemplo.com", ...base },
      { id: "t2", slug: "beta", name: "Beta", state: "suspended", host: "beta.exemplo.com", ...base },
    ];
    await c.install(page);
    await page.goto("/");
    await expect(page.getByRole("cell", { name: "beta.exemplo.com" })).toBeVisible();
    await page.getByLabel("Estado").selectOption("suspended");
    await expect(page.getByRole("cell", { name: "acme.exemplo.com" })).toHaveCount(0);
    await page.getByLabel("Estado").selectOption("");
    await page.getByPlaceholder("Buscar por nome ou endereço").fill("acm");
    await expect(page.getByRole("cell", { name: "beta.exemplo.com" })).toHaveCount(0);
    await expect(page.getByRole("cell", { name: "acme.exemplo.com" })).toBeVisible();
  });

  test("o tenant suspenso mostra só 'Ambiente suspenso' a quem tem conta", async ({ page }) => {
    await page.route("**/api/v1/**", (route) => {
      const p = new URL(route.request().url()).pathname;
      if (p === "/api/v1/me")
        return route.fulfill({ json: { user: { id: "u1", email: "maria@acme.com", name: "Maria", role: "user" }, areas: [], mode: "multi-tenant", tenantState: "suspended" } });
      if (p === "/api/v1/branding") return route.fulfill({ json: { primaryColor: "#7fd6c9" } });
      return route.fulfill({ status: 403, json: { error: { code: "tenant.suspended" } } });
    });
    await page.goto("/");
    await expect(page.getByRole("heading", { name: "Ambiente suspenso" })).toBeVisible();
    await expect(page.getByRole("button", { name: "Sair" })).toBeVisible();
    await expect(page.getByRole("link", { name: "Apps" })).toHaveCount(0);
  });
});
