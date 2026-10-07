import type { Page, Route } from '@playwright/test';

export const admin = {
  user: { id: 'u0', email: 'admin@acme.com', name: 'Ana Admin', role: 'admin' },
  areas: [{ id: 'a1', name: 'Financeiro', slug: 'financeiro' }],
};
export const user = {
  user: { id: 'u1', email: 'maria@acme.com', name: 'Maria', role: 'user' },
  areas: [{ id: 'a1', name: 'Financeiro', slug: 'financeiro' }],
};

export interface State {
  me: typeof admin;
  brand: { primaryColor: string; logoUrl?: string };
}

export const state = (me: typeof admin): State => ({
  me,
  brand: { primaryColor: '#7fd6c9', logoUrl: '' },
});

const step = (name: string, st = 'done') => ({ seq: 1, name, state: st, attempts: 1 });

/** Responde a toda a API com dados fixos, para exercitar as telas sem servidor. */
export async function mockApi(page: Page, s: State): Promise<void> {
  const json = (route: Route, body: unknown, status = 200) => route.fulfill({ status, json: body });
  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url());
    const p = url.pathname.replace('/api/v1', '');
    const method = route.request().method();
    if (method !== 'GET') return json(route, {});
    switch (true) {
      case p === '/me':
        return json(route, s.me);
      case p === '/branding':
        return json(route, s.brand);
      case p === '/my/apps':
        return json(route, [
          {
            id: 'app1',
            name: 'orcamento',
            areaName: 'Financeiro',
            state: 'stopped',
            publicUrl: 'https://orcamento.apps.acme.com',
            lastPublicationStatus: 'success',
            terminalEnabled: false,
            canTerminal: false,
          },
        ]);
      case p === '/apps':
        return json(route, [
          {
            id: 'app1',
            name: 'orcamento',
            areaId: 'a1',
            areaName: 'Financeiro',
            recipeId: 'r1',
            publicUrl: 'https://orcamento.apps.acme.com',
            terminalEnabled: false,
            aiKeyId: 'k1',
            workspaceState: 'stopped',
            lastPublicationStatus: 'success',
            createdAt: '2026-01-01T00:00:00Z',
            run: {
              id: 'run1',
              appId: 'app1',
              kind: 'create',
              state: 'failed',
              steps: [
                step('validar'),
                { ...step('repositorio', 'failed'), errorCode: 'provider.unreachable' },
              ],
            },
          },
        ]);
      case p === '/apps/app1/log':
        return json(route, {
          app: {
            id: 'app1',
            name: 'orcamento',
            areaId: 'a1',
            areaName: 'Financeiro',
            recipeId: 'r1',
            publicUrl: '',
            terminalEnabled: false,
            workspaceState: 'preparing',
            lastPublicationStatus: '',
            createdAt: '2026-01-01T00:00:00Z',
            run: {
              id: 'run1',
              appId: 'app1',
              kind: 'create',
              state: 'failed',
              steps: [
                step('validar'),
                {
                  ...step('publicacao', 'failed'),
                  errorCode: 'provisioning.step_failed',
                  params: { reason: 'conflict' },
                },
              ],
            },
          },
          events: [
            {
              at: '2026-01-01T10:00:00Z',
              level: 'info',
              step: 'publicacao',
              message: 'etapa iniciada',
            },
            {
              at: '2026-01-01T10:00:01Z',
              level: 'warn',
              step: 'publicacao',
              message: 'GET https://coolify.acme.com/api/v1/projects → 200 (84 ms)',
            },
            {
              at: '2026-01-01T10:00:01Z',
              level: 'error',
              step: 'publicacao',
              message:
                'etapa falhou: coolify ensure_project: provider.conflict: resposta inesperada (text/html)',
            },
          ],
        });
      case p === '/areas':
        return json(route, [{ id: 'a1', name: 'Financeiro', slug: 'financeiro', members: 1 }]);
      case p === '/folders':
        return json(route, []);
      case p === '/users':
        return json(route, [
          { id: 'u1', email: 'maria@acme.com', name: 'Maria', role: 'user', areaIds: ['a1'] },
        ]);
      case p === '/recipes':
        return json(route, [
          {
            id: 'r1',
            name: 'Padrão',
            version: 1,
            areaIds: ['a1'],
            repoConnectionId: 'c1',
            publisherConnectionId: 'c2',
            agentsMd: '# regras',
            initialFiles: [],
            editorConfig: {},
            approvalPolicy: 'safe',
            approvalLists: {},
            resources: {},
            image: '',
            startCommand: '',
          },
        ]);
      case p === '/recipes/zoo-template':
        return json(route, {
          template: {
            providerProfiles: {
              currentApiConfigName: 'craftero',
              apiConfigs: {
                craftero: { openAiApiKey: '{{ai.apiKey}}', reasoningEffort: 'medium' },
              },
            },
            globalSettings: {
              language: 'pt-BR',
              autoApprovalEnabled: true,
              allowedCommands: ['git status', 'ls'],
              deniedCommands: ['sudo'],
            },
          },
          placeholders: [
            'ai.apiKey',
            'ai.baseUrl',
            'ai.model',
            'ai.contextWindow',
            'ai.supportsImages',
            'ai.isAzure',
          ],
        });
      case p === '/connections':
        return json(route, [
          {
            id: 'c1',
            kind: 'repo',
            provider: 'gitea',
            name: 'Gitea',
            config: { baseUrl: 'https://gitea.acme.com' },
            credentialsSet: true,
          },
          {
            id: 'c2',
            kind: 'publisher',
            provider: 'coolify',
            name: 'Coolify',
            config: { baseUrl: 'https://coolify.acme.com', domainSuffix: 'apps.acme.com' },
            credentialsSet: true,
          },
          {
            id: 'c3',
            kind: 'repo',
            provider: 'github',
            name: 'GitHub',
            config: { authMode: 'app', org: 'acme', appId: '123' },
            credentialsSet: true,
          },
          {
            id: 'c4',
            kind: 'identity',
            provider: 'oidc',
            name: 'Google',
            config: {
              issuer: 'https://accounts.google.com',
              clientId: 'x',
              preset: 'google',
              allowedEmailDomains: ['acme.com'],
            },
            credentialsSet: true,
          },
        ]);
      case p === '/ai-keys':
        return json(route, [
          {
            id: 'k1',
            name: 'Principal',
            baseUrl: 'https://llm.acme.com/v1',
            model: 'm',
            contextWindow: 128000,
            supportsImages: false,
            inputPrice: 3,
            outputPrice: 15,
            cacheReadsPrice: 0.3,
            cacheWritesPrice: 3.75,
            supportsPromptCache: false,
            apps: 1,
            createdAt: '2026-01-01T00:00:00Z',
          },
          {
            id: 'k2',
            name: 'Imagens',
            baseUrl: 'https://llm.acme.com/v1',
            model: 'vision',
            contextWindow: 64000,
            supportsImages: true,
            inputPrice: 0,
            outputPrice: 0,
            cacheReadsPrice: 0,
            cacheWritesPrice: 0,
            supportsPromptCache: false,
            apps: 0,
            createdAt: '2026-01-01T00:00:00Z',
          },
        ]);
      case p === '/settings':
        return json(route, {
          ttlMinutes: 240,
          windowIdleMinutes: 60,
          graceMinutes: 5,
          maxRunning: 20,
          auditRetentionMonths: 12,
          metricsRetentionDays: 7,
        });
      case p === '/operations':
        return json(route, {
          running: 1,
          max: 20,
          server: { memBytes: 90 << 20, cpuMillis: 40 },
          workspaces: [
            {
              appId: 'app1',
              appName: 'orcamento',
              areaName: 'Financeiro',
              state: 'running',
              memBytes: 300 << 20,
              cpuMillis: 100,
              diskBytes: 50 << 20,
              diskLimitBytes: 2048 << 20,
              workspaceId: 'w1',
            },
          ],
        });
      case p === '/alerts':
        return json(route, {
          alerts: [
            {
              id: 'al1',
              kind: 'ai_key_invalid',
              severity: 'high',
              messageKey: 'alert.ai_key_invalid',
              createdAt: '2026-01-01T00:00:00Z',
            },
          ],
          unread: 1,
        });
      case p === '/queue':
        return json(route, [
          { class: 'provision', limit: 2, running: 1, queued: 0 },
          { class: 'start', limit: 3, running: 0, queued: 2 },
        ]);
      case p === '/audit':
        return json(route, [
          {
            id: 'e1',
            ts: '2026-01-02T10:00:00Z',
            actorEmail: 'ana@acme.com',
            action: 'app.create',
            targetType: 'app',
            targetId: 'app1-aaaa',
            details: { name: 'orcamento' },
          },
          {
            id: 'e2',
            ts: '2026-01-03T10:00:00Z',
            actorEmail: 'maria@acme.com',
            action: 'workspace.start',
            targetType: 'app',
            targetId: 'app1-aaaa',
          },
          {
            id: 'e3',
            ts: '2026-01-01T10:00:00Z',
            actorEmail: 'ana@acme.com',
            action: 'app.create',
            targetType: 'app',
            targetId: 'app2-bbbb',
          },
        ]);
      case p === '/security':
        return json(route, []);
      default:
        return json(route, {});
    }
  });
}

export const adminRoutes = [
  '/admin/apps',
  '/admin/apps/new',
  '/admin/apps/app1/log',
  '/admin/areas',
  '/admin/recipes',
  '/admin/operations',
  '/admin/alerts',
  '/admin/integrations',
  '/admin/ai-keys',
  '/admin/settings',
  '/admin/audit',
  '/admin/security',
];
export const userRoutes = ['/'];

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
