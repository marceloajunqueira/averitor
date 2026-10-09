import { expect, test } from '@playwright/test';
import { admin, mockApi, state } from './support';

const base = {
  areaId: 'a1',
  areaName: 'Financeiro',
  recipeId: 'r1',
  publicUrl: 'https://x.apps.acme.com',
  terminalEnabled: false,
  workspaceState: 'stopped',
  lastPublicationStatus: 'success',
  createdAt: '2026-01-01T00:00:00Z',
};

// Roteiro 5 (quickstart): aplicar a versão mais recente da Receita (agente novo) a vários apps, ver o aviso de chave
// incompatível por app, confirmar, e conferir que cada app é trocado por uma chamada própria.
test('aplicar a versão da Receita em lote mostra os avisos de chave por app e só aplica ao confirmar', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) =>
    r.fulfill({
      json: [
        { ...base, id: 'a1', name: 'um', agent: 'zoo-code', aiKeyId: 'k1' },
        { ...base, id: 'a2', name: 'dois', agent: 'zoo-code', aiKeyId: '' },
        { ...base, id: 'a3', name: 'tres', agent: 'opencode', aiKeyId: 'k1' },
      ],
    }),
  );
  const calls: string[] = [];
  await page.route('**/api/v1/apps/*/recipe/check', (r) => {
    const id = new URL(r.request().url()).pathname.split('/')[4];
    calls.push(`check ${id}`);
    return r.fulfill({ json: { warnings: id === 'a2' ? [{ code: 'agent.key_missing' }] : [], agent: 'opencode' } });
  });
  await page.route('**/api/v1/apps/*/recipe', (r) => {
    const id = new URL(r.request().url()).pathname.split('/')[4];
    calls.push(`apply ${id}`);
    return r.fulfill({ json: { version: 2 } });
  });

  await page.goto('/admin/apps');
  // o agente de cada app aparece no card
  await expect(page.getByText('OpenCode', { exact: true })).toHaveCount(1);
  await expect(page.getByText('Zoo Code', { exact: true })).toHaveCount(2);

  await page.getByRole('checkbox', { name: 'Selecionar todos' }).click();
  await page.getByRole('button', { name: 'Aplicar versão da Receita (3)' }).click();
  await expect(page.getByText('Aplicar a versão mais recente da Receita a 3 apps')).toBeVisible();
  await expect(page.getByText('o ambiente não vai abrir')).toHaveCount(1);
  expect(calls.filter((c) => c.startsWith('check')).length).toBe(3);
  expect(calls.some((c) => c.startsWith('apply'))).toBe(false); // nada é aplicado antes da confirmação

  await page.getByRole('button', { name: 'Aplicar', exact: true }).click();
  await expect.poll(() => calls.filter((c) => c.startsWith('apply')).sort()).toEqual(['apply a1', 'apply a2', 'apply a3']);
});

test('cancelar a confirmação não aplica nada', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) => r.fulfill({ json: [{ ...base, id: 'a1', name: 'um', agent: 'zoo-code', aiKeyId: 'k1' }] }));
  let applied = 0;
  await page.route('**/api/v1/apps/*/recipe/check', (r) => r.fulfill({ json: { warnings: [], agent: 'opencode' } }));
  await page.route('**/api/v1/apps/*/recipe', (r) => {
    applied += 1;
    return r.fulfill({ json: {} });
  });
  await page.goto('/admin/apps');
  await page.getByRole('checkbox', { name: 'Selecionar um' }).click();
  await page.getByRole('button', { name: 'Aplicar versão da Receita (1)' }).click();
  await expect(page.getByText('sem avisos')).toBeVisible();
  await page.getByRole('button', { name: 'Cancelar' }).click();
  await expect(page.getByText('Aplicar a versão mais recente')).toHaveCount(0);
  expect(applied).toBe(0);
});
