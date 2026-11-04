import { expect, test, type Page } from '@playwright/test';
import { admin, mockApi, state } from './support';

async function openEditor(
  page: Page,
  agents: { id: string }[] = [],
): Promise<{ body: () => Record<string, unknown> }> {
  let last: Record<string, unknown> = {};
  await mockApi(page, state(admin));
  if (agents.length) await page.route('**/api/v1/recipes/agents', (r) => r.fulfill({ json: agents }));
  await page.route('**/api/v1/recipes/r1/versions', (r) => {
    last = r.request().postDataJSON() as Record<string, unknown>;
    return r.fulfill({ status: 201, json: {} });
  });
  await page.goto('/admin/recipes');
  await page.getByRole('button', { name: 'Nova versão' }).click();
  return { body: () => last };
}

test('Receitas: escolher o GitHub Copilot esconde a política do Zoo Code e grava o agente', async ({
  page,
}) => {
  const rec = await openEditor(page);
  await expect(page.getByText('Escolha o agente de IA.')).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Aprovação das ações da IA' })).toBeVisible();
  await page.getByRole('combobox', { name: 'Agente' }).click();
  await page.getByRole('option', { name: 'GitHub Copilot' }).click();
  await expect(page.getByText('Usa o chat de IA do próprio code-server')).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Aprovação das ações da IA' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Salvar', exact: true }).click();
  await expect
    .poll(() => (rec.body().editorConfig as { agent?: string } | undefined)?.agent)
    .toBe('github-copilot');
  expect((rec.body().editorConfig as { zoo?: unknown }).zoo).toBeUndefined();
});

test('Receitas: o OpenCode também mostra a aprovação das ações e grava "Automático total"', async ({
  page,
}) => {
  const rec = await openEditor(page, [{ id: 'zoo-code' }, { id: 'opencode' }]);
  await page.getByRole('combobox', { name: 'Agente' }).click();
  await page.getByRole('option', { name: 'OpenCode' }).click();
  const approval = page.getByRole('combobox', { name: 'Aprovação das ações da IA' });
  await expect(approval).toBeVisible();
  await approval.click();
  await page.getByRole('option', { name: 'Automático total' }).click();
  await expect(page.getByText('a IA executa qualquer comando sem perguntar')).toBeVisible();
  await page.getByRole('button', { name: 'Salvar', exact: true }).click();
  await expect.poll(() => rec.body().approvalPolicy).toBe('full');
  expect((rec.body().editorConfig as { agent?: string }).agent).toBe('opencode');
});

test('Receitas: o JSON do Zoo Code pode ser personalizado pelos parâmetros e pelo JSON completo', async ({
  page,
}) => {
  const rec = await openEditor(page);
  await page.getByText('Personalizar o JSON completo do Zoo Code').click();
  const editor = page.locator('zoo-editor');
  await expect(editor.getByRole('tab', { name: 'Parâmetros' })).toBeVisible();
  await expect(editor.getByText('{{ai.apiKey}}')).toBeVisible();

  await editor.getByRole('tab', { name: 'JSON' }).click();
  const json = editor.getByRole('textbox', { name: 'JSON do Zoo Code' });
  await expect(json).toHaveValue(/"openAiApiKey": "\{\{ai\.apiKey\}\}"/);

  await json.fill('{ quebrado');
  await expect(page.getByRole('alert').filter({ hasText: 'JSON inválido' })).toBeVisible();
  await expect(editor.getByRole('tab', { name: 'Parâmetros' })).toBeDisabled();

  await json.fill(
    JSON.stringify({
      globalSettings: { language: 'en', maxOpenTabsContext: 5 },
      k: '{{ai.model}}',
    }),
  );
  await expect(page.getByRole('alert').filter({ hasText: 'JSON inválido' })).toHaveCount(0);
  await editor.getByRole('tab', { name: 'Parâmetros' }).click();
  await expect(editor.getByRole('spinbutton', { name: 'Abas abertas enviadas à IA' })).toHaveValue(
    '5',
  );

  await page.getByRole('button', { name: 'Salvar', exact: true }).click();
  await expect
    .poll(() => (rec.body().editorConfig as { zoo?: { k?: string } } | undefined)?.zoo?.k)
    .toBe('{{ai.model}}');
  expect((rec.body().editorConfig as { agent?: string }).agent).toBe('zoo-code');
});
