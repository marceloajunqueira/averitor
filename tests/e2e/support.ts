import type { Page, Route } from "@playwright/test";

export const admin = {
  user: { id: "u0", email: "admin@acme.com", name: "Ana Admin", role: "admin" },
  areas: [{ id: "a1", name: "Financeiro", slug: "financeiro" }],
};
export const user = {
  user: { id: "u1", email: "maria@acme.com", name: "Maria", role: "user" },
  areas: [{ id: "a1", name: "Financeiro", slug: "financeiro" }],
};

export interface State {
  me: typeof admin;
  brand: { primaryColor: string; logoUrl?: string };
}

export const state = (me: typeof admin): State => ({
  me,
  brand: { primaryColor: "#7fd6c9", logoUrl: "" },
});

const step = (name: string, st = "done") => ({
  seq: 1,
  name,
  state: st,
  attempts: 1,
});

/** Responde a toda a API com dados fixos, para exercitar as telas sem servidor. */
export async function mockApi(page: Page, s: State): Promise<void> {
  const json = (route: Route, body: unknown, status = 200) =>
    route.fulfill({ status, json: body });
  await page.route("**/api/v1/**", async (route) => {
    const url = new URL(route.request().url());
    const p = url.pathname.replace("/api/v1", "");
    const method = route.request().method();
    if (method !== "GET") return json(route, {});
    switch (true) {
      case p === "/me":
        return json(route, s.me);
      case p === "/branding":
        return json(route, s.brand);
      case p === "/my/apps":
        return json(route, [
          {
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
            canManagePublication: s.me.user.role === "admin",
          },
        ]);
      case p === "/apps":
        return json(route, [
          {
            id: "app1",
            name: "orcamento",
            areaId: "a1",
            areaName: "Financeiro",
            recipeId: "r1",
            publicUrl: "https://orcamento.apps.acme.com",
            terminalEnabled: false,
            publicationMgmtEnabled: false,
            visibility: "protected",
            aiKeyId: "k1",
            workspaceState: "stopped",
            lastPublicationStatus: "success",
            createdAt: "2026-01-01T00:00:00Z",
            run: {
              id: "run1",
              appId: "app1",
              kind: "create",
              state: "failed",
              steps: [
                step("validar"),
                {
                  ...step("repositorio", "failed"),
                  errorCode: "provider.unreachable",
                },
              ],
            },
          },
        ]);
      case p === "/apps/app1/log":
        return json(route, {
          app: {
            id: "app1",
            name: "orcamento",
            areaId: "a1",
            areaName: "Financeiro",
            recipeId: "r1",
            publicUrl: "",
            terminalEnabled: false,
            workspaceState: "preparing",
            lastPublicationStatus: "",
            createdAt: "2026-01-01T00:00:00Z",
            run: {
              id: "run1",
              appId: "app1",
              kind: "create",
              state: "failed",
              steps: [
                step("validar"),
                {
                  ...step("publicacao", "failed"),
                  errorCode: "provisioning.step_failed",
                  params: { reason: "conflict" },
                },
              ],
            },
          },
          events: [
            {
              at: "2026-01-01T10:00:00Z",
              level: "info",
              step: "publicacao",
              message: "etapa iniciada",
            },
            {
              at: "2026-01-01T10:00:01Z",
              level: "warn",
              step: "publicacao",
              message:
                "GET https://coolify.acme.com/api/v1/projects → 200 (84 ms)",
            },
            {
              at: "2026-01-01T10:00:01Z",
              level: "error",
              step: "publicacao",
              message:
                "etapa falhou: coolify ensure_project: provider.conflict: resposta inesperada (text/html)",
            },
          ],
        });
      case p === "/areas":
        return json(route, [
          { id: "a1", name: "Financeiro", slug: "financeiro", members: 1 },
        ]);
      case p === "/folders":
        return json(route, []);
      case p === "/users":
        return json(route, [
          {
            id: "u1",
            email: "maria@acme.com",
            name: "Maria",
            role: "user",
            areaIds: ["a1"],
          },
        ]);
      case p === "/recipes":
        return json(route, [
          {
            id: "r1",
            name: "Padrão",
            version: 1,
            areaIds: ["a1"],
            repoConnectionId: "c1",
            publisherConnectionId: "c2",
            agentsMd: "# regras",
            initialFiles: [
              { path: "compose.yaml", content: "services: {}" },
              { path: "app/main.py", content: 'print("oi")' },
            ],
            editorConfig: {},
            approvalPolicy: "safe",
            approvalLists: {},
            resources: {},
            image: "",
            startCommand: "",
          },
        ]);
      case p === "/recipes/prompt-blocks":
        return json(route, {
          profiles: ["leigo", "avancado"],
          workflows: ["publicar-direto"],
          stacks: [
            { id: "streamlit", startCommand: "streamlit run app.py", previewPort: 8501, files: [] },
            { id: "react", startCommand: "npm run build && node server/index.js", previewPort: 3000, files: [] },
          ],
          options: [],
          defaults: { profile: "leigo", workflow: "publicar-direto" },
        });
      case p === "/recipes/zoo-template":
        return json(route, {
          template: {
            providerProfiles: {
              currentApiConfigName: "averitor",
              apiConfigs: {
                averitor: {
                  openAiApiKey: "{{ai.apiKey}}",
                  reasoningEffort: "medium",
                },
              },
            },
            globalSettings: {
              language: "pt-BR",
              autoApprovalEnabled: true,
              allowedCommands: ["git status", "ls"],
              deniedCommands: ["sudo"],
            },
          },
          placeholders: [
            "ai.apiKey",
            "ai.baseUrl",
            "ai.model",
            "ai.contextWindow",
            "ai.supportsImages",
            "ai.isAzure",
          ],
        });
      case p === "/connections":
        return json(route, [
          {
            id: "c1",
            kind: "repo",
            provider: "gitea",
            name: "Gitea",
            config: { baseUrl: "https://gitea.acme.com" },
            credentialsSet: true,
          },
          {
            id: "c2",
            kind: "publisher",
            provider: "coolify",
            name: "Coolify",
            config: {
              baseUrl: "https://coolify.acme.com",
              domainSuffix: "apps.acme.com",
            },
            credentialsSet: true,
          },
          {
            id: "c3",
            kind: "repo",
            provider: "github",
            name: "GitHub",
            config: { authMode: "app", org: "acme", appId: "123" },
            credentialsSet: true,
          },
          {
            id: "c4",
            kind: "identity",
            provider: "oidc",
            name: "Google",
            config: {
              issuer: "https://accounts.google.com",
              clientId: "x",
              preset: "google",
              allowedEmailDomains: ["acme.com"],
            },
            credentialsSet: true,
          },
        ]);
      case p === "/ai-keys":
        return json(route, [
          {
            id: "k1",
            name: "Principal",
            baseUrl: "https://llm.acme.com/v1",
            model: "m",
            contextWindow: 128000,
            supportsImages: false,
            inputPrice: 3,
            outputPrice: 15,
            cacheReadsPrice: 0.3,
            cacheWritesPrice: 3.75,
            supportsPromptCache: false,
            apps: 1,
            createdAt: "2026-01-01T00:00:00Z",
          },
          {
            id: "k2",
            name: "Imagens",
            baseUrl: "https://llm.acme.com/v1",
            model: "vision",
            contextWindow: 64000,
            supportsImages: true,
            inputPrice: 0,
            outputPrice: 0,
            cacheReadsPrice: 0,
            cacheWritesPrice: 0,
            supportsPromptCache: false,
            apps: 0,
            createdAt: "2026-01-01T00:00:00Z",
          },
        ]);
      case p === "/settings":
        return json(route, {
          ttlMinutes: 240,
          windowIdleMinutes: 60,
          graceMinutes: 5,
          maxRunning: 20,
          auditRetentionMonths: 12,
          metricsRetentionDays: 7,
          appLoginConnectionId: "",
          appSessionHours: 8,
          revocationMinutes: 5,
          publicationLogRetentionDays: 30,
          publicationLogMaxKB: 256,
          defaultMemoryMB: 2048,
          defaultCpus: 1,
          defaultDiskMB: 2048,
          publicationsPerApp: 50,
        });
      case p === "/gateway/status":
        return json(route, { enabled: true });
      case p === "/instance-backups": // não existe no multi-tenant; os testes do backup do Averitor registram a rota
        return route.fulfill({ status: 404, json: { error: { code: "not_found" } } });
      case p === "/published-backups":
        return json(route, { storage: "local", destination: "", contact: "", apps: [] });
      case p === "/published-backups/config":
        return json(route, { retentionDays: 7, hour: 3, storage: "local", connectionId: "", custom: false });
      case p === "/volume-limits":
        return json(route, { defaultBytes: 5 * 1024 ** 3, tenantBytes: null, effectiveBytes: 5 * 1024 ** 3, contact: "", editable: true });
      case p === "/backups":
        return json(route, sampleBackupOverview);
      case p === "/apps/app1/backups":
        return json(route, sampleBackupListing);
      case p === "/apps/app1/publication":
        return json(route, publicationSummary);
      case p === "/apps/app1/publication/env":
        return json(route, publicationEnv);
      case p === "/apps/app1/publications":
        return json(route, publicationHistory);
      case p === "/apps/app1/publication/access":
        return json(route, {
          external: false,
          provider: "cloudflare",
          mode: "emails",
          areas: [
            { id: "a1", name: "Financeiro", selected: true, locked: false },
            { id: "a2", name: "Vendas", selected: false, locked: false },
          ],
          emails: ["ana@acme.com"],
          canPublic: true,
          domains: [],
          canDomain: false,
          members: 3,
          loginConfigured: false,
          sync: { state: "synced", syncedAt: "2026-01-01T00:00:00Z" },
        });
      case p === "/apps/app1/publication/app-log":
        return json(route, { text: "servidor ouvindo na porta 3000" });
      case p === "/operations":
        return json(route, {
          running: 1,
          max: 20,
          server: {
            memBytes: 90 << 20,
            cpuMillis: 40,
            hostTotalBytes: 22 * 1024 ** 3,
            hostUsedBytes: 16 * 1024 ** 3,
            hostCpuPercent: 12.5,
            hostCpus: 8,
            hostDiskTotalBytes: 500 * 1024 ** 3,
            hostDiskUsedBytes: 180 * 1024 ** 3,
          },
          workspaces: [
            {
              appId: "app1",
              appName: "orcamento",
              areaName: "Financeiro",
              state: "running",
              memBytes: 300 << 20,
              cpuMillis: 100,
              memLimitBytes: 2048 * 1024 * 1024,
              cpuLimitMillis: 1000,
              diskBytes: 50 << 20,
              diskLimitBytes: 2048 * 1024 * 1024,
              workspaceId: "w1",
            },
            {
              appId: "app2",
              appName: "relatorio",
              areaName: "Financeiro",
              state: "running",
              memBytes: 600 << 20,
              cpuMillis: 400,
              memLimitBytes: 2048 * 1024 * 1024,
              cpuLimitMillis: 1000,
              diskBytes: 10 << 20,
              diskLimitBytes: 2048 * 1024 * 1024,
              workspaceId: "w2",
            },
          ],
        });
      case p === "/platform/hosts":
        return json(route, { hosts: sampleHosts, apiVersion: 1 });
      case p === "/platform/alerts":
        return json(route, { alerts: [] });
      case p === "/ai/usage":
        return json(route, aiUsage(url.searchParams.get("groupBy") ?? "app"));
      case p === "/alerts":
        return json(route, {
          alerts: [
            {
              id: "al1",
              kind: "ai_key_invalid",
              severity: "high",
              messageKey: "alert.ai_key_invalid",
              createdAt: "2026-01-01T00:00:00Z",
            },
          ],
          unread: 1,
        });
      case p === "/queue":
        return json(route, [
          { class: "provision", limit: 2, running: 1, queued: 0 },
          { class: "start", limit: 3, running: 0, queued: 2 },
        ]);
      case p === "/audit":
        return json(route, [
          {
            id: "e1",
            ts: "2026-01-02T10:00:00Z",
            actorEmail: "ana@acme.com",
            action: "app.create",
            targetType: "app",
            targetId: "app1-aaaa",
            targetName: "orcamento",
            details: { name: "orcamento" },
          },
          {
            id: "e2",
            ts: "2026-01-03T10:00:00Z",
            actorEmail: "maria@acme.com",
            action: "workspace.start",
            targetType: "app",
            targetId: "app1-aaaa",
            targetName: "relatorio",
          },
          {
            id: "e3",
            ts: "2026-01-01T10:00:00Z",
            actorEmail: "ana@acme.com",
            action: "app.create",
            targetType: "app",
            targetId: "app2-bbbb",
            targetName: "relatorio",
          },
        ]);
      case p === "/security":
        return json(route, [
          {
            appId: "app1",
            appName: "orcamento",
            areaName: "Financeiro",
            status: "findings",
            scannedAt: "2026-01-03T10:00:00Z",
            count: 2,
            scanning: false,
            findings: [
              {
                ruleId: "aws-key",
                description: "Chave",
                file: "app.py",
                line: 12,
              },
              {
                ruleId: "aws-key",
                description: "Chave",
                file: "config.py",
                line: 3,
              },
            ],
          },
          {
            appId: "app2",
            appName: "relatorio",
            areaName: "Financeiro",
            status: "clean",
            scannedAt: "2026-01-04T10:00:00Z",
            count: 0,
            scanning: false,
            findings: [],
          },
          {
            appId: "app3",
            appName: "novo",
            areaName: "RH",
            status: "never",
            count: 0,
            scanning: true,
            findings: [],
          },
        ]);
      default:
        return json(route, {});
    }
  });
}

/** Backups de exemplo: só no servidor. */
export const sampleBackupOverview = {
  storage: "local",
  connectionId: "",
  externalName: "",
  externalError: false,
  count: 3,
  localBytes: 5 * 1024 ** 2,
  externalBytes: 0,
  apps: [
    { appId: "app1", appName: "orcamento", areaId: "a1", count: 2, localBytes: 3 * 1024 ** 2, externalBytes: 0, lastAt: "2026-10-20T03:00:00Z", busy: "", unavailable: false },
    { appId: "app2", appName: "estoque", areaId: "a1", count: 1, localBytes: 2 * 1024 ** 2, externalBytes: 0, lastAt: "2026-10-19T03:00:00Z", busy: "", unavailable: false },
  ],
};

export const sampleBackupListing = {
  appName: "orcamento",
  busy: "",
  storage: "local",
  externalName: "",
  externalError: false,
  localBytes: 3 * 1024 ** 2,
  externalBytes: 0,
  step: "",
  done: 0,
  total: 0,
  lastError: "",
  lastErrorAt: "",
  backups: [
    { name: "20261020T030000Z-auto.tar.gz", kind: "auto", createdAt: "2026-10-20T03:00:00Z", sizeBytes: 2 * 1024 ** 2, local: true, external: false },
    { name: "20261019T030000Z-manual.tar.gz", kind: "manual", createdAt: "2026-10-19T03:00:00Z", sizeBytes: 1024 ** 2, local: true, external: false },
  ],
};

/** Dados fixos da gestão da publicação (spec 002). */
export const publicationSummary = {
  state: "live",
  address: "https://orcamento.apps.acme.com",
  visibility: "protected",
  publicationMgmtEnabled: true,
  pendingChanges: 0,
  capabilities: {
    envs: true,
    restart: true,
    appLogs: true,
    pinnedCommit: true,
    deploymentLog: true,
  },
  gateway: { receivingTraffic: true },
  latest: {
    id: "p2",
    source: "push",
    commit: "bbbb2222cccc3333",
    message: "ajusta o relatório",
    state: "success",
    stage: "live",
    active: true,
    startedAt: "2026-01-02T10:00:00Z",
    finishedAt: "2026-01-02T10:02:00Z",
    pushedBy: "Maria",
    stages: [
      { stage: "queued", at: "2026-01-02T10:00:00Z" },
      { stage: "building", at: "2026-01-02T10:00:20Z" },
      { stage: "live", at: "2026-01-02T10:02:00Z" },
    ],
  },
};

export const publicationEnv = {
  pendingChanges: 1,
  vars: [
    {
      name: "API_URL",
      isSecret: false,
      required: false,
      source: "declared",
      state: "set",
      pending: false,
      set: true,
      value: "https://api.acme.com",
    },
    {
      name: "API_TOKEN",
      isSecret: true,
      required: true,
      source: "declared",
      state: "set",
      pending: true,
      set: true,
    },
    {
      name: "DEBUG",
      isSecret: false,
      required: false,
      source: "manual",
      state: "set",
      pending: false,
      set: true,
      value: "1",
    },
  ],
};

export const publicationHistory = [
  { ...publicationSummary.latest },
  {
    id: "p1",
    source: "manual",
    commit: "aaaa1111dddd4444",
    state: "success",
    stage: "live",
    active: false,
    startedAt: "2026-01-01T10:00:00Z",
    finishedAt: "2026-01-01T10:03:00Z",
  },
  {
    id: "p0",
    source: "push",
    commit: "0000ffff",
    state: "failed",
    stage: "failed",
    failedStage: "building",
    active: false,
    startedAt: "2025-12-31T10:00:00Z",
    finishedAt: "2025-12-31T10:01:00Z",
    hasStoredLog: true,
  },
];

/** Resposta de exemplo do relatório de consumo de IA (o agrupamento muda só o rótulo das linhas). */
export function aiUsage(groupBy: string, enabled = true) {
  const label: Record<string, [string, string]> = {
    app: ["orcamento", "estoque"],
    user: ["Maria Silva", "(sem pessoa no editor)"],
    key: ["Principal", "(chave removida)"],
    model: ["gpt-4o", "gpt-4o-mini"],
    day: ["2026-10-20", "2026-10-19"],
    minute: ["2026-10-20T10:15", "2026-10-20T10:16"],
    keyminute: ["Principal · 2026-10-20T10:15", "Principal · 2026-10-20T10:16"],
  };
  const [a, b] = label[groupBy] ?? label.app!;
  const row = (l: string, over: object = {}) => ({
    key: l, label: l, calls: 12, errors: 2, tokensIn: 150000, tokensOut: 42000, tokensCached: 9000,
    costMicros: 1234500, estimatedCalls: 0, avgLatencyMs: 820, peakConcurrent: 4, ...over,
  });
  return {
    enabled,
    report: {
      groupBy,
      rows: enabled ? [row(a), row(b, { calls: 3, errors: 0, costMicros: 45000, estimatedCalls: 3 })] : [],
      total: row("total", { calls: enabled ? 15 : 0, errors: enabled ? 2 : 0, costMicros: enabled ? 1279500 : 0 }),
      failures: enabled
        ? [{ at: "2026-10-20T10:00:00Z", appId: "app1", app: "orcamento", user: "Maria Silva", model: "gpt-4o", path: "/v1/chat/completions", status: 429, latencyMs: 80, error: "Rate limit reached for tokens per minute", requestBytes: 92160, maxTokens: 8192, messages: 14, tools: 6, concurrent: 3, limits: "retry-after=11; x-ratelimit-remaining-tokens=0" }]
        : [],
    },
  };
}

/** Hosts de ambientes de exemplo: o servidor local e um host remoto disponível. */
export const sampleHosts = [
  {
    id: "local", kind: "local", name: "Servidor local", state: "available", rawState: "available", acceptsNew: true, compatible: true,
    agentVersion: "local", dockerVersion: "27.3", arch: "amd64", environments: 3, running: 1,
    memory: { total: 16 * 1024 ** 3, used: 6 * 1024 ** 3, reserved: 4 * 1024 ** 3, limitPct: 90, limit: 14 * 1024 ** 3 },
    disk: { total: 200 * 1024 ** 3, used: 80 * 1024 ** 3, reserved: 30 * 1024 ** 3, limitPct: 90, limit: 180 * 1024 ** 3 },
  },
  {
    id: "h1", kind: "remote", name: "vps-2", address: "https://host2.acme.com", state: "available", rawState: "available", acceptsNew: true,
    compatible: true, agentVersion: "abc1234", apiVersion: 1, dockerVersion: "27.3", arch: "amd64", environments: 5, running: 2,
    memory: { total: 32 * 1024 ** 3, used: 5 * 1024 ** 3, reserved: 8 * 1024 ** 3, limitPct: 90, limit: 28 * 1024 ** 3 },
    disk: { total: 400 * 1024 ** 3, used: 100 * 1024 ** 3, reserved: 50 * 1024 ** 3, limitPct: 90, limit: 360 * 1024 ** 3 },
  },
];

export const adminRoutes = [
  "/admin/hosts",
  "/admin/apps",
  "/apps/app1/publication",
  "/apps-auth/denied?app=orcamento",
  "/admin/apps/new",
  "/admin/apps/app1/log",
  "/admin/areas",
  "/admin/people",
  "/admin/recipes",
  "/admin/operations",
  "/admin/alerts",
  "/admin/integrations",
  "/admin/ai-keys",
  "/admin/ai-usage",
  "/admin/settings",
  "/admin/backups",
  "/admin/apps/app1/backups",
  "/admin/audit",
  "/admin/security",
];
export const userRoutes = ["/"];

/** Todo o texto visível, inclusive dentro de shadow roots. */
export function visibleText(page: Page): Promise<string[]> {
  return page.evaluate(() => {
    const out: string[] = [];
    const walk = (node: Node) => {
      if (node.nodeType === Node.TEXT_NODE) {
        const t = node.textContent?.trim();
        if (t) out.push(t);
      }
      const el = node as Element;
      if (el.shadowRoot) el.shadowRoot.childNodes.forEach(walk);
      node.childNodes.forEach(walk);
    };
    walk(document.body);
    return out;
  });
}
