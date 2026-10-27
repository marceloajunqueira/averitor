import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';
import { admin, adminRoutes, mockApi, state, user, userRoutes } from './support';

// WCAG 2.1 AA em todas as telas do Averitor (o editor e os apps publicados ficam de fora: FR-024c).
const TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'];

async function check(page: import('@playwright/test').Page, path: string) {
  await page.goto(path);
  await page.waitForLoadState('networkidle');
  const result = await new AxeBuilder({ page }).withTags(TAGS).analyze();
  expect(result.violations, `${path}: ${result.violations.map((v) => v.id).join(', ')}`).toEqual([]);
}

test.describe('acessibilidade do admin', () => {
  for (const route of adminRoutes) {
    test(route, async ({ page }) => {
      await mockApi(page, state(admin));
      await check(page, route);
    });
  }
});

test.describe('acessibilidade do user', () => {
  for (const route of userRoutes) {
    test(route, async ({ page }) => {
      await mockApi(page, state(user));
      await check(page, route);
    });
  }
});

test('a navegação por teclado alcança o conteúdo e os menus', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.goto('/admin/apps');
  await expect(page.getByRole('heading', { name: 'Apps', level: 1 })).toBeVisible();
  await page.keyboard.press('Tab');
  await expect(page.getByText('Pular para o conteúdo')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.locator('main')).toBeFocused();
});

test('a tela de servidores continua acessível com o diálogo de cadastro aberto', async ({ page }) => {
  await mockApi(page, state({ ...admin, mode: 'standalone', platform: true } as typeof admin));
  await page.goto('/admin/hosts');
  await page.getByRole('button', { name: 'Adicionar servidor' }).click();
  await expect(page.getByRole('textbox', { name: 'Nome do servidor' })).toBeVisible();
  const result = await new AxeBuilder({ page }).withTags(TAGS).analyze();
  expect(result.violations, result.violations.map((v) => v.id).join(', ')).toEqual([]);
});
