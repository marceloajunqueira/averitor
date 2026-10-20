import { expect, test } from '@playwright/test';
import { admin, mockApi, state } from './support';

test('Chaves de IA: custo do modelo e prompt cache são cadastrados e enviados', async ({
  page,
}) => {
  let body: Record<string, unknown> = {};
  await mockApi(page, state(admin));
  await page.route('**/api/v1/ai-keys/k1', (r) => {
    if (r.request().method() !== 'PATCH') return r.fallback();
    body = r.request().postDataJSON() as Record<string, unknown>;
    return r.fulfill({ json: {} });
  });
  await page.goto('/admin/ai-keys');
  await expect(
    page.getByText('Custo: US$ 3 de entrada e US$ 15 de saída por 1M de tokens'),
  ).toBeVisible();
  await page.getByRole('button', { name: 'Editar' }).first().click();

  const input = page.getByRole('spinbutton', { name: 'Preço de entrada (US$ / 1M tokens)' });
  await expect(input).toHaveValue('3');
  // o preço de leitura vale para cache automático do provedor, então aparece sem a marcação de cache
  await expect(
    page.getByRole('spinbutton', { name: 'Preço de leitura do cache (US$ / 1M)' }),
  ).toBeVisible();
  await expect(
    page.getByRole('spinbutton', { name: 'Preço de escrita do cache (US$ / 1M)' }),
  ).toHaveCount(0);

  await input.fill('2.5');
  await page.getByText('O editor marca o cache nos pedidos').click();
  await page.getByRole('spinbutton', { name: 'Preço de leitura do cache (US$ / 1M)' }).fill('0.25');
  await page.getByRole('spinbutton', { name: 'Preço de escrita do cache (US$ / 1M)' }).fill('3.1');
  await page.getByRole('button', { name: 'Salvar' }).click();

  await expect.poll(() => body.inputPrice).toBe(2.5);
  expect(body).toMatchObject({
    outputPrice: 15,
    supportsPromptCache: true,
    cacheReadsPrice: 0.25,
    cacheWritesPrice: 3.1,
  });
});
