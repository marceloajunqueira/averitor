import { expect, test } from "@playwright/test";
import { admin, mockApi, sampleHosts, state } from "./support";

const platformAdmin = { ...admin, mode: "standalone", platform: true } as typeof admin;

test.describe("Servidores de ambientes", () => {
  test("a lista mostra o servidor local e os remotos com estado, memória e disco", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    await page.goto("/admin/hosts");
    await expect(page.getByRole("heading", { name: "Servidores de ambientes", level: 1 })).toBeVisible();
    const rows = page.getByRole("row");
    await expect(rows.filter({ hasText: "Servidor local" })).toContainText("Disponível");
    await expect(rows.filter({ hasText: "vps-2" })).toContainText("https://host2.acme.com");
    await expect(rows.filter({ hasText: "vps-2" })).toContainText("2 ligados de 5");
    await expect(page.getByRole("img", { name: /^Memória: / }).first()).toBeVisible();
  });

  test("o menu só mostra Servidores para quem opera a plataforma", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    await page.goto("/admin/operations");
    await expect(page.getByRole("link", { name: "Servidores" })).toBeVisible();

    await mockApi(page, state({ ...admin, mode: "multi-tenant", platform: false } as typeof admin));
    await page.goto("/admin/operations");
    await expect(page.getByRole("link", { name: "Servidores" })).toHaveCount(0);
  });

  test("cadastra um servidor, mostra o token uma vez e depois o teste de conexão", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    let created: Record<string, unknown> = {};
    let hosts = [...sampleHosts];
    await page.route("**/api/v1/platform/hosts", (r) => {
      if (r.request().method() === "POST") {
        created = r.request().postDataJSON() as Record<string, unknown>;
        const host = { ...sampleHosts[1], id: "h2", name: "vps-3", address: "https://host3.acme.com", state: "disabled", rawState: "disabled", acceptsNew: false, environments: 0, running: 0 };
        hosts = [...hosts, host];
        return r.fulfill({ status: 201, json: { host, install: { token: "TOKEN-SECRETO-123", env: { AGENT_TOKEN: "TOKEN-SECRETO-123", AI_UPSTREAM: "https://ai.acme.com" } } } });
      }
      return r.fulfill({ json: { hosts, apiVersion: 1 } });
    });
    await page.route("**/api/v1/platform/hosts/h2/test", (r) =>
      r.fulfill({ json: { ok: true, checks: [{ name: "connection", ok: true }, { name: "docker", ok: true, detail: "27.3" }, { name: "ai", ok: true, warning: true, detail: "sem IA" }] } }),
    );

    await page.goto("/admin/hosts");
    await page.getByRole("button", { name: "Adicionar servidor" }).click();
    await page.getByRole("textbox", { name: "Nome do servidor" }).fill("vps-3");
    await page.getByRole("textbox", { name: "Endereço do agente (HTTPS)" }).fill("https://host3.acme.com");
    await page.getByRole("button", { name: "Cadastrar" }).click();
    await expect.poll(() => created.name).toBe("vps-3");
    await expect(page.getByText("o token não aparece de novo")).toBeVisible();
    await expect(page.getByText("AGENT_TOKEN=TOKEN-SECRETO-123")).toBeVisible();
    await page.getByRole("button", { name: "Já guardei" }).click();

    // depois de fechar, o token não aparece em lugar nenhum da tela
    await expect(page.getByText("TOKEN-SECRETO-123")).toHaveCount(0);
    const row = page.getByRole("row").filter({ hasText: "vps-3" });
    await expect(row).toContainText("Desativado");
    await row.getByRole("button", { name: "Testar conexão" }).click();
    await expect(page.getByText("O servidor está apto a receber ambientes.")).toBeVisible();
    await expect(page.getByText("Docker").first()).toBeVisible();
  });

  test("ativar um servidor que reprova no teste mostra o motivo e o mantém inativo", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    const disabled = { ...sampleHosts[1], state: "disabled", rawState: "disabled", acceptsNew: false };
    await page.route("**/api/v1/platform/hosts", (r) => r.fulfill({ json: { hosts: [sampleHosts[0], disabled], apiVersion: 1 } }));
    await page.route("**/api/v1/platform/hosts/h1/state", (r) => r.fulfill({ status: 409, json: { error: { code: "host.not_ready" } } }));
    await page.route("**/api/v1/platform/hosts/h1/test", (r) =>
      r.fulfill({ json: { ok: false, checks: [{ name: "connection", ok: true }, { name: "image", ok: false, detail: "ghcr.io/x/ws:latest" }] } }),
    );
    await page.goto("/admin/hosts");
    await page.getByRole("row").filter({ hasText: "vps-2" }).getByRole("button", { name: "Ativar" }).click();
    await expect(page.getByText("O servidor não passou no teste e continua inativo.").first()).toBeVisible();
    await expect(page.getByText("Imagem do ambiente")).toBeVisible();
  });

  test("enquanto a imagem é baixada o teste mostra o andamento e se atualiza sozinho até passar", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    const disabled = { ...sampleHosts[1], state: "disabled", rawState: "disabled", acceptsNew: false };
    await page.route("**/api/v1/platform/hosts", (r) => r.fulfill({ json: { hosts: [sampleHosts[0], disabled], apiVersion: 1 } }));
    let calls = 0;
    await page.route("**/api/v1/platform/hosts/h1/test", (r) => {
      calls++;
      const done = calls >= 3;
      return r.fulfill({
        json: done
          ? { ok: true, checks: [{ name: "connection", ok: true }, { name: "image", ok: true, detail: "ghcr.io/x/ws:latest" }] }
          : { ok: false, pending: true, checks: [{ name: "connection", ok: true }, { name: "image", ok: false, pending: true, detail: "baixando a imagem no servidor; pode levar alguns minutos" }] },
      });
    });
    await page.goto("/admin/hosts");
    await page.getByRole("row").filter({ hasText: "vps-2" }).getByRole("button", { name: "Testar conexão" }).click();
    await expect(page.getByText("Baixando a imagem do ambiente no servidor").first()).toBeVisible();
    await expect(page.getByText("baixando a imagem no servidor; pode levar alguns minutos")).toBeVisible();
    await expect(page.getByText("O servidor não passou no teste")).toHaveCount(0);
    await expect(page.getByText("O servidor está apto a receber ambientes.")).toBeVisible({ timeout: 15_000 });
    expect(calls).toBe(3);
  });

  test("host indisponível mostra o motivo e host perdido não oferece ações", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    const down = { ...sampleHosts[1], id: "h3", name: "vps-down", state: "unreachable", reason: "conexão recusada", since: "2026-10-27T00:00:00Z" };
    const lost = { ...sampleHosts[1], id: "h4", name: "vps-lost", state: "lost", rawState: "lost", reason: "disco morto" };
    await page.route("**/api/v1/platform/hosts", (r) => r.fulfill({ json: { hosts: [sampleHosts[0], down, lost], apiVersion: 1 } }));
    await page.goto("/admin/hosts");
    const d = page.getByRole("row").filter({ hasText: "vps-down" });
    await expect(d).toContainText("Indisponível");
    await expect(d).toContainText("conexão recusada");
    const l = page.getByRole("row").filter({ hasText: "vps-lost" });
    await expect(l).toContainText("Perdido");
    await expect(l.getByRole("button")).toHaveCount(0);
  });

  test("alertas dos servidores aparecem na tela e podem ser marcados como lidos", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    let read = false;
    await page.route("**/api/v1/platform/alerts*", (r) =>
      r.fulfill({ json: { alerts: read ? [] : [{ id: "a1", kind: "host_unavailable", severity: "high", messageKey: "alert.host_unavailable", params: { host: "vps-2" }, createdAt: "2026-10-27T00:00:00Z" }] } }),
    );
    await page.route("**/api/v1/platform/alerts/a1/read", (r) => {
      read = true;
      return r.fulfill({ status: 204, body: "" });
    });
    await page.goto("/admin/hosts");
    await expect(page.getByText("O servidor vps-2 não responde.")).toBeVisible();
    await page.getByRole("button", { name: "Marcar como lido" }).click();
    await expect(page.getByText("O servidor vps-2 não responde.")).toHaveCount(0);
  });

  test("declarar um servidor perdido exige o nome e o motivo", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    let body: Record<string, string> = {};
    await page.route("**/api/v1/platform/hosts/h1/lost", (r) => {
      body = r.request().postDataJSON() as Record<string, string>;
      return r.fulfill({ json: { ...sampleHosts[1], state: "lost", rawState: "lost", reason: body.reason } });
    });
    await page.goto("/admin/hosts");
    await page.getByRole("row").filter({ hasText: "vps-2" }).getByRole("button", { name: "Declarar perdido" }).click();
    const declare = page.getByRole("button", { name: "Declarar perdido" }).last();
    await expect(declare).toBeDisabled();
    await page.getByRole("textbox", { name: "Digite o nome do servidor para confirmar" }).fill("vps-2");
    await expect(declare).toBeDisabled(); // falta o motivo
    await page.getByRole("textbox", { name: "Motivo" }).fill("disco morto");
    await declare.click();
    await expect.poll(() => body.confirm).toBe("vps-2");
    expect(body.reason).toBe("disco morto");
  });

  test("move um ambiente desligado para outro servidor e confirma a limpeza", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    let moved: Record<string, string> = {};
    let phase: "idle" | "awaiting" | "done" = "idle";
    await page.route("**/api/v1/platform/hosts/local/environments", (r) => {
      const move = phase === "awaiting" ? { id: "m1", appId: "app1", state: "awaiting_cleanup", files: 3, bytes: 10, copiedBytes: 10 } : undefined;
      return r.fulfill({ json: { environments: phase === "done" ? [] : [{ tenantId: "t", appId: "app1", appName: "Controle de estoque", memBytes: 1024, running: false, state: "stopped", move }] } });
    });
    await page.route("**/api/v1/platform/environments/app1/move", (r) => {
      moved = r.request().postDataJSON() as Record<string, string>;
      phase = "awaiting";
      return r.fulfill({ status: 202, json: { id: "m1", appId: "app1", state: "copying", files: 0, bytes: 0, copiedBytes: 0 } });
    });
    await page.route("**/api/v1/platform/environments/app1/move/confirm-cleanup", (r) => {
      phase = "done";
      return r.fulfill({ status: 204, body: "" });
    });
    await page.goto("/admin/hosts");
    await page.getByRole("row").filter({ hasText: "Servidor local" }).getByRole("button", { name: "Ambientes" }).click();
    await expect(page.getByText("Controle de estoque")).toBeVisible();
    await page.getByRole("combobox", { name: "Servidor de destino de Controle de estoque" }).selectOption("h1");
    await page.getByRole("button", { name: "Mover", exact: true }).click();
    await expect.poll(() => moved.toHost).toBe("h1");
    await expect(page.getByText("Copiado e conferido. A cópia antiga ainda existe.")).toBeVisible();
    await page.getByRole("button", { name: "Apagar a cópia antiga" }).click();
    await expect(page.getByText("Controle de estoque")).toHaveCount(0);
  });

  test("o cadastro aceita a origem da central e mostra o AGENT_ALLOW_CIDR pronto; valor inválido mostra o erro", async ({ page }) => {
    await mockApi(page, state(platformAdmin));
    let posted: Record<string, unknown> = {};
    await page.route("**/api/v1/platform/hosts", (r) => {
      if (r.request().method() === "POST") {
        const body = r.request().postDataJSON() as Record<string, unknown>;
        if ((body.allowedOrigins as string[] | undefined)?.includes("zzz")) {
          return r.fulfill({ status: 400, json: { error: { code: "host.bad_origin" } } });
        }
        posted = body;
        const host = { ...sampleHosts[1], id: "h2", name: "vps-3", state: "disabled", rawState: "disabled", acceptsNew: false, allowedOrigins: ["203.0.113.10/32", "10.0.0.0/24"] };
        return r.fulfill({ status: 201, json: { host, install: { token: "TOKEN-123", env: { AGENT_TOKEN: "TOKEN-123", AGENT_ALLOW_CIDR: "203.0.113.10/32,10.0.0.0/24" } } } });
      }
      return r.fulfill({ json: { hosts: sampleHosts, apiVersion: 1 } });
    });
    await page.goto("/admin/hosts");
    await page.getByRole("button", { name: "Adicionar servidor" }).click();
    await expect(page.getByText("Recomendado: informe o IP")).toBeVisible();
    await page.getByRole("textbox", { name: "Nome do servidor" }).fill("vps-3");
    await page.getByRole("textbox", { name: "Endereço do agente (HTTPS)" }).fill("https://host3.acme.com");

    await page.getByRole("textbox", { name: "Origem da central (opcional)" }).fill("zzz");
    await page.getByRole("button", { name: "Cadastrar" }).click();
    await expect(page.getByRole("alert")).toContainText("Informe endereços IP ou faixas");

    await page.getByRole("textbox", { name: "Origem da central (opcional)" }).fill("203.0.113.10, 10.0.0.0/24");
    await page.getByRole("button", { name: "Cadastrar" }).click();
    await expect.poll(() => posted.allowedOrigins).toEqual(["203.0.113.10", "10.0.0.0/24"]);
    await expect(page.getByText("AGENT_ALLOW_CIDR=203.0.113.10/32,10.0.0.0/24")).toBeVisible();
  });
});
