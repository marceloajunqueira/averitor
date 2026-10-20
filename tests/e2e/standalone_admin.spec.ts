import { expect, test } from '@playwright/test';
import { admin, mockApi, state, visibleText } from './support';

// Instalação standalone (spec 004): um só tenant no domínio principal. O administrador acumula o perfil de plataforma e vê
// servidor, ambientes e filas no mesmo portal, sem nenhum texto sobre "tenant".
const standaloneAdmin = { ...admin, mode: 'standalone', tenantState: 'active', platform: true };

test.describe('Instalação standalone', () => {
  test('o admin vê a operação do servidor e das filas no próprio portal', async ({ page }) => {
    await mockApi(page, state(standaloneAdmin));
    await page.goto('/admin/operations');
    await expect(page.getByRole('heading', { name: 'Servidor' })).toBeVisible();
    await expect(page.getByRole('group', { name: 'Filas' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Ambientes', exact: true })).toBeVisible();
  });

  test('nenhuma tela do admin menciona o conceito de tenant', async ({ page }) => {
    await mockApi(page, state(standaloneAdmin));
    for (const path of ['/admin/apps', '/admin/operations', '/admin/people', '/admin/settings']) {
      await page.goto(path);
      await expect(page.locator('main, body').first()).toBeVisible();
      const text = (await visibleText(page)).join(' ');
      expect(text.toLowerCase(), `texto de ${path}`).not.toContain('tenant');
    }
  });
});
