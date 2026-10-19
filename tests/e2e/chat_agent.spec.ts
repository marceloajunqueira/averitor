import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

const TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'];

const me = {
  user: { id: 'u1', email: 'maria@acme.com', name: 'Maria', role: 'user' },
  areas: [{ id: 'a1', name: 'Financeiro', slug: 'financeiro' }],
  language: 'pt-BR',
};

const changes = {
  files: [
    { path: 'app.py', status: 'modified' },
    { path: 'novo.py', status: 'added' },
  ],
  count: 2,
  ahead: 1,
  commits: ['Cria o relatório'],
  loose: true,
  notice: '',
};

interface Calls {
  save: number;
  previewPosts: number;
  restarts?: number;
}

async function mockApi(page: Page, calls: Calls, opts: { openStatus?: number; openBody?: object } = {}) {
  const ctx = page.context(); // vale também para a janela da prévia, aberta em outra aba
  await ctx.route('**/api/v1/me', (r) => r.fulfill({ json: me }));
  await ctx.route('**/api/v1/my/apps', (r) =>
    r.fulfill({ json: [{ id: 'app1', name: 'orcamento', areaName: 'Financeiro', state: 'stopped', lastPublicationStatus: 'success', terminalEnabled: false, canTerminal: false }] }),
  );
  await ctx.route('**/api/v1/my/apps/app1/open', (r) =>
    opts.openStatus
      ? r.fulfill({ status: opts.openStatus, json: opts.openBody })
      : r.fulfill({ json: { url: '/w/orcamento/', windowId: 'w1', started: false, agent: 'opencode', ui: 'chat', preview: true } }),
  );
  await ctx.route('**/api/v1/my/apps/app1/status', (r) => r.fulfill({ json: { state: 'running' } }));
  await ctx.route('**/api/v1/my/apps/app1/changes', (r) => r.fulfill({ json: changes }));
  await ctx.route('**/api/v1/my/apps/app1/publication', (r) => r.fulfill({ json: { state: 'live' } }));
  await ctx.route('**/api/v1/my/apps/app1/save', (r) => {
    calls.save += 1;
    return r.fulfill({ json: { result: 'pushed', commit: 'abc1234' } });
  });
  await ctx.route('**/api/v1/my/apps/app1/preview', (r) => {
    if (r.request().method() === 'POST') calls.previewPosts += 1;
    return r.fulfill({ json: { state: 'unconfigured' } });
  });
  await ctx.route('**/api/v1/my/apps/app1/preview/restart', (r) => {
    calls.restarts = (calls.restarts ?? 0) + 1;
    return r.fulfill({ json: { state: 'starting' } });
  });
  await ctx.route('**/w/orcamento/_ready', (r) => r.fulfill({ json: { ready: true } }));
  await ctx.route('**/w/orcamento/_heartbeat', (r) => r.fulfill({ json: { open: true } }));
  await ctx.route('**/w/orcamento/_close', (r) => r.fulfill({ status: 204 }));
  await ctx.route(/\/w\/orcamento\/(\?.*)?$/, (r) =>
    r.fulfill({ contentType: 'text/html', body: '<html><body><h1>OpenCode</h1></body></html>' }),
  );
}

test('o agente de conversa abre sem code-server, com a barra de três ações', async ({ page }) => {
  const calls: Calls = { save: 0, previewPosts: 0 };
  await mockApi(page, calls);
  await page.goto('/open/app1');
  await expect(page.frameLocator('iframe[title="Editor"]').getByRole('heading', { name: 'OpenCode' })).toBeVisible({ timeout: 15_000 });
  await expect(page.getByRole('button', { name: 'Pré-visualizar' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Publicar alterações' })).toBeVisible();
  await expect(page.getByText('Publicação: no ar')).toBeVisible();
  // o iframe é da interface do agente (sem ?folder=, que é do code-server)
  await expect(page.locator('iframe[title="Editor"]')).toHaveAttribute('src', /\/w\/orcamento\/\?lang=br$/);
});

test('salvar mostra o resumo, confirma e acompanha a publicação', async ({ page }) => {
  const calls: Calls = { save: 0, previewPosts: 0 };
  await mockApi(page, calls);
  await page.goto('/open/app1');
  await page.getByRole('button', { name: 'Publicar alterações' }).click();
  const dialog = page.getByRole('dialog', { name: 'Publicar alterações' });
  await expect(dialog.getByText('Commits incluídos: 2')).toBeVisible();
  await expect(dialog.getByText('Cria o relatório')).toBeVisible();
  // a lista de arquivos fica fechada até a pessoa abrir
  await expect(dialog.getByText('app.py')).toBeHidden();
  await dialog.getByText('Arquivos alterados (2)').click();
  await expect(dialog.getByText('app.py')).toBeVisible();

  const axe = await new AxeBuilder({ page }).withTags(TAGS).exclude('iframe').analyze();
  expect(axe.violations, axe.violations.map((v) => v.id).join(', ')).toEqual([]);

  await dialog.getByRole('button', { name: 'Publicar', exact: true }).click();
  await expect(page.getByText('Trabalho salvo no repositório')).toBeVisible();
  expect(calls.save).toBe(1);
});

test('"Pré-visualizar" abre a página da prévia em janela nova', async ({ page }) => {
  const calls: Calls = { save: 0, previewPosts: 0 };
  await mockApi(page, calls);
  await page.goto('/open/app1');
  const [popup] = await Promise.all([page.waitForEvent('popup'), page.getByRole('button', { name: 'Pré-visualizar' }).click()]);
  await popup.waitForLoadState();
  await expect(popup).toHaveURL(/\/preview\/app1$/);
  await expect(popup.getByText('Não encontrei um app rodando')).toBeVisible();
  expect(calls.previewPosts).toBe(1);
  const axe = await new AxeBuilder({ page: popup }).withTags(TAGS).analyze();
  expect(axe.violations, axe.violations.map((v) => v.id).join(', ')).toEqual([]);
});

test('chave de IA incompatível mostra a mensagem simples e não abre o editor', async ({ page }) => {
  const calls: Calls = { save: 0, previewPosts: 0 };
  await mockApi(page, calls, { openStatus: 409, openBody: { error: { code: 'agent.incompatible', params: { reason: 'key_missing' } } } });
  await page.goto('/open/app1');
  await expect(page.getByText('precisa de uma chave de IA')).toBeVisible();
  await expect(page.locator('iframe')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Pré-visualizar' })).toHaveCount(0);
});

test('sem sessão a barra não aparece e o editor pede login', async ({ page }) => {
  const ctx = page.context();
  await ctx.route('**/api/v1/me', (r) => r.fulfill({ status: 401, json: { error: { code: 'unauthorized' } } }));
  await ctx.route('**/auth/providers', (r) => r.fulfill({ json: [] }));
  await page.goto('/open/app1');
  await expect(page.getByRole('button', { name: 'Publicar alterações' })).toHaveCount(0);
});

test('"Reiniciar app" reinicia a prévia e avisa; sem comando de início explica', async ({ page }) => {
  const calls: Calls = { save: 0, previewPosts: 0 };
  await mockApi(page, calls);
  await page.goto('/open/app1');
  await page.getByRole('button', { name: 'Reiniciar app' }).click();
  await expect(page.getByText('App reiniciado. Clique em Pré-visualizar para abrir.')).toBeVisible();
  expect(calls.restarts).toBe(1);
  expect(calls.previewPosts).toBe(0); // reiniciar não abre a janela da prévia

  await page.route('**/api/v1/my/apps/app1/preview/restart', (r) => r.fulfill({ json: { state: 'unconfigured' } }));
  await page.getByRole('button', { name: 'Fechar' }).click();
  await page.getByRole('button', { name: 'Reiniciar app' }).click();
  await expect(page.getByText('Esta Receita não tem comando de início')).toBeVisible();
  const axe = await new AxeBuilder({ page }).withTags(TAGS).exclude('iframe').analyze();
  expect(axe.violations, axe.violations.map((v) => v.id).join(', ')).toEqual([]);
});
