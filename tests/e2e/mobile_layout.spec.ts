import { expect, test, type Page } from '@playwright/test';
import { admin, mockApi, state } from './support';

const PHONE = { width: 360, height: 740 };

/** Quanto a página (ou o elemento) passa da largura da tela; 0 = sem rolagem horizontal. */
const pageOverflow = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

test('celular: os botões do app cabem na tela da lista de apps', async ({ page }) => {
  await page.setViewportSize(PHONE);
  await mockApi(page, state(admin));
  // app ligado, com terminal e publicação: o caso com o maior número de botões
  await page.route('**/api/v1/my/apps', (r) =>
    r.fulfill({
      json: [
        {
          id: 'app1', name: 'orcamento', areaName: 'Financeiro', state: 'running', publicUrl: 'https://orcamento.apps.acme.com',
          lastPublicationStatus: 'success', terminalEnabled: true, canTerminal: true, publicationState: 'live',
          visibility: 'protected', canManagePublication: true,
        },
      ],
    }),
  );
  await page.goto('/my');
  const open = page.getByRole('button', { name: 'Abrir' }).first();
  await expect(open).toBeVisible();
  const box = await open.boundingBox();
  expect(box!.width).toBeLessThan(64);
  expect(await pageOverflow(page)).toBeLessThanOrEqual(0);
  const buttons = page.locator('my-apps-page .actions button');
  expect(await buttons.count()).toBe(4);
  for (let i = 0; i < 4; i++) {
    const b = await buttons.nth(i).boundingBox();
    expect(b!.x + b!.width).toBeLessThanOrEqual(PHONE.width);
  }
  await page.screenshot({ path: '/tmp/mobile-my.png' });
});

test('celular: a barra do Averitor sobre o agente de conversa quebra a linha e mostra tudo', async ({ page }) => {
  await page.setViewportSize(PHONE);
  const ctx = page.context();
  await ctx.route('**/api/v1/me', (r) => r.fulfill({ json: { ...admin, language: 'pt-BR' } }));
  await ctx.route('**/api/v1/my/apps', (r) =>
    r.fulfill({ json: [{ id: 'app1', name: 'orcamento', areaName: 'Financeiro', state: 'stopped', lastPublicationStatus: 'success', terminalEnabled: false, canTerminal: false }] }),
  );
  await ctx.route('**/api/v1/my/apps/app1/open', (r) =>
    r.fulfill({ json: { url: '/w/orcamento/', windowId: 'w1', started: false, agent: 'opencode', ui: 'chat', preview: true } }),
  );
  await ctx.route('**/api/v1/my/apps/app1/status', (r) => r.fulfill({ json: { state: 'running' } }));
  await ctx.route('**/api/v1/my/apps/app1/publication', (r) => r.fulfill({ json: { state: 'live' } }));
  await ctx.route('**/w/orcamento/_ready', (r) => r.fulfill({ json: { ready: true } }));
  await ctx.route('**/w/orcamento/_heartbeat', (r) => r.fulfill({ json: { open: true } }));
  await ctx.route('**/w/orcamento/_close', (r) => r.fulfill({ status: 204 }));
  await ctx.route(/\/w\/orcamento\/(\?.*)?$/, (r) =>
    r.fulfill({ contentType: 'text/html', body: '<html><body><h1>OpenCode</h1></body></html>' }),
  );
  await page.goto('/open/app1');
  const names = ['Pré-visualizar', 'Reiniciar', 'Publicar alterações', 'Variáveis'];
  for (const name of names) await expect(page.getByRole('button', { name })).toBeVisible({ timeout: 15_000 });
  expect(await pageOverflow(page)).toBeLessThanOrEqual(0);
  for (const name of names) {
    const b = await page.getByRole('button', { name }).boundingBox();
    expect(b!.x).toBeGreaterThanOrEqual(0);
    expect(b!.x + b!.width).toBeLessThanOrEqual(PHONE.width);
  }
  const header = await page.locator('editor-frame-page header').boundingBox();
  expect(header!.width).toBeLessThanOrEqual(PHONE.width);
  await page.screenshot({ path: '/tmp/mobile-bar.png' });
});

test('celular: a lista de apps do admin não passa da largura da tela', async ({ page }) => {
  await page.setViewportSize(PHONE);
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) =>
    r.fulfill({
      json: [
        {
          id: 'app1', name: 'orcamento', areaId: 'a1', areaName: 'Financeiro', recipeId: 'r1', publicUrl: 'https://orcamento.apps.acme.com',
          terminalEnabled: true, publicationMgmtEnabled: true, visibility: 'protected', aiKeyId: 'k1', workspaceState: 'running',
          lastPublicationStatus: 'success', createdAt: '2026-01-01T00:00:00Z',
        },
      ],
    }),
  );
  await page.goto('/admin/apps');
  await expect(page.getByRole('button', { name: 'Abrir editor' })).toBeVisible();
  expect(await pageOverflow(page)).toBeLessThanOrEqual(0);
  await page.screenshot({ path: '/tmp/mobile-admin.png' });
});
