import { expect, test } from '@playwright/test';
import { admin, mockApi, state } from './support';

test('o ícone de depuração do app abre a página com o registro detalhado', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.goto('/admin/apps');
  await page.getByRole('button', { name: 'Mais ações' }).click();
  await page.getByRole('menuitem', { name: 'Depurar' }).click();
  await expect(page).toHaveURL(/\/admin\/apps\/app1\/log$/);
  await expect(page.getByRole('heading', { name: 'Registro de orcamento' })).toBeVisible();
  await expect(page.getByText('A criação parou em uma etapa')).toBeVisible();
  const log = page.getByRole('log', { name: 'Registro detalhado' });
  await expect(log).toContainText('coolify ensure_project: provider.conflict: resposta inesperada (text/html)');
  await expect(log).toContainText('GET https://coolify.acme.com/api/v1/projects → 200');
  await page.getByRole('button', { name: 'Voltar aos apps' }).click();
  await expect(page).toHaveURL(/\/admin\/apps$/);
});
