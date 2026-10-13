import { expect, test } from '@playwright/test';
import { admin, mockApi, state } from './support';

test('o terminal tem um cabeçalho com o nome do app e o botão de voltar', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/my/apps/app1/terminal', (r) => r.fulfill({ status: 403, json: { error: { code: 'workspace.terminal_disabled' } } }));
  await page.goto('/admin/apps');
  // o mesmo caminho do botão Terminal do app: navega pela própria SPA (o histórico guarda a página de origem)
  await page.evaluate(() => {
    history.pushState({}, '', '/terminal/app1');
    window.dispatchEvent(new PopStateEvent('popstate'));
  });
  await expect(page).toHaveURL(/\/terminal\/app1$/);
  const header = page.locator('terminal-page header');
  await expect(header.getByRole('heading', { name: 'orcamento' })).toBeVisible();
  // sem menu nem barra do topo: só o cabeçalho discreto da página
  await expect(page.locator('admin-shell aside')).not.toBeVisible();
  await expect(page.locator('admin-shell header').first()).not.toBeVisible();
  await header.getByRole('button', { name: 'Voltar' }).click();
  await expect(page).toHaveURL(/\/admin\/apps$/);
});

test('no editor o menu do admin some e sobra só o cabeçalho com o botão de voltar', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 800 });
  await mockApi(page, state(admin));
  await page.route('**/api/v1/my/apps/app1/open', (r) => r.fulfill({ json: { url: '/w/orcamento/', windowId: 'w1', started: false } }));
  await page.route('**/api/v1/my/apps/app1/status', (r) => r.fulfill({ json: { state: 'running' } }));
  await page.route('**/w/orcamento/_ready', (r) => r.fulfill({ json: { ready: true } }));
  await page.route(/\/w\/orcamento\/(\?.*)?$/, (r) => r.fulfill({ contentType: 'text/html', body: '<html><body>code-server</body></html>' }));
  await page.route('**/w/orcamento/_heartbeat', (r) => r.fulfill({ json: { open: true } }));
  await page.route('**/w/orcamento/_close', (r) => r.fulfill({ status: 204 }));
  await page.goto('/admin/apps');
  await expect(page.locator('admin-shell aside')).toBeVisible();
  await page.evaluate(() => {
    history.pushState({ from: '/admin/apps' }, '', '/open/app1');
    window.dispatchEvent(new PopStateEvent('popstate'));
  });
  const frame = page.locator('editor-frame-page iframe');
  await expect(frame).toBeVisible();
  await expect(page.locator('admin-shell aside')).not.toBeVisible();
  const box = await frame.boundingBox();
  expect(box!.x).toBe(0);
  expect(box!.width).toBe(1440); // a tela toda, sem o menu
  const back = page.locator('editor-frame-page header').getByRole('button', { name: 'Voltar' });
  expect((await back.boundingBox())!.width).toBeLessThanOrEqual(32); // discreto
  await back.click();
  await expect(page).toHaveURL(/\/admin\/apps$/);
  await expect(page.locator('admin-shell aside')).toBeVisible(); // o menu volta ao sair
});
