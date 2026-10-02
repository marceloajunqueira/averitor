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
  await expect(header.getByText('Terminal')).toBeVisible();
  await header.getByRole('button', { name: 'Voltar' }).click();
  await expect(page).toHaveURL(/\/admin\/apps$/);
});
