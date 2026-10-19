import { expect, test } from '@playwright/test';
import { mockApi, state, user } from './support';

// SC-012: a mudança de marca chega à tela do user em menos de 1 minuto, sem ação técnica.
test('a mudança de cor aparece na tela do user em menos de 1 minuto', async ({ page }) => {
  const s = state(user);
  await page.clock.install();
  await mockApi(page, s);
  await page.goto('/');
  const before = await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--md-sys-color-primary').trim());

  // o admin muda a marca
  s.brand = { ...s.brand, primaryColor: '#ffb4ab' };
  await page.clock.fastForward(31_000); // a SPA consulta a marca a cada 30 s
  await expect
    .poll(() => page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--md-sys-color-primary').trim()))
    .not.toBe(before);
});

test('a tela do user mostra só o logotipo da empresa, sem o nome do Averitor', async ({ page }) => {
  const s = state(user);
  s.brand.logoUrl = 'data:image/gif;base64,R0lGODlhAQABAAAAACw=';
  await mockApi(page, s);
  await page.goto('/');
  // a marca fica no topo do menu lateral (no celular, também na barra do topo)
  await expect(page.locator('admin-shell aside .brand img')).toBeVisible();
  await expect(page.locator('admin-shell aside .brand')).not.toContainText('Averitor');
});

test('sem logotipo, a tela do user mostra o nome do Averitor', async ({ page }) => {
  await mockApi(page, state(user));
  await page.goto('/');
  await expect(page.locator('admin-shell aside .brand')).toContainText('Averitor');
});
