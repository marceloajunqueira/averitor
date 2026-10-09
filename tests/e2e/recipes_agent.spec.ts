import { expect, test, type Page } from '@playwright/test';
import { admin, mockApi, state } from './support';

async function openEditor(page: Page): Promise<{ body: () => Record<string, unknown> }> {
  let last: Record<string, unknown> = {};
  await mockApi(page, state(admin));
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

test('Receitas: arquivos iniciais aparecem em árvore e o conteúdo abre ao escolher o arquivo', async ({ page }) => {
  const rec = await openEditor(page);
  const tree = page.getByRole('tree', { name: 'Arquivos iniciais da Receita' });
  await expect(tree.getByRole('treeitem', { name: 'app' })).toBeVisible();
  await expect(tree.getByRole('treeitem', { name: 'compose.yaml' })).toBeVisible();
  const content = page.getByRole('textbox', { name: 'Conteúdo' });
  await expect(content).toHaveValue('services: {}');

  await tree.getByRole('treeitem', { name: 'main.py' }).click();
  await expect(page.getByRole('textbox', { name: 'Caminho do arquivo' })).toHaveValue('app/main.py');
  await expect(content).toHaveValue('print("oi")');
  const save = page.getByRole('button', { name: 'Salvar arquivo' });
  await expect(save).toBeDisabled();
  await content.fill('print("mudou")');
  await expect(save).toBeEnabled();
  await save.click();
  await expect(save).toBeDisabled();

  await page.getByRole('button', { name: 'Salvar', exact: true }).click();
  await expect
    .poll(() => rec.body().initialFiles)
    .toEqual([
      { path: 'compose.yaml', content: 'services: {}' },
      { path: 'app/main.py', content: 'print("mudou")' },
    ]);
});

test('Receitas: novo arquivo, caminho inválido bloqueia e salvar a Receita leva o arquivo aberto', async ({ page }) => {
  const rec = await openEditor(page);
  await page.getByRole('button', { name: 'Novo arquivo' }).click();
  const path = page.getByRole('textbox', { name: 'Caminho do arquivo' });
  await expect(path).toHaveValue('novo-arquivo.txt');
  await path.fill('compose.yaml');
  await expect(page.getByText('Já existe um arquivo com esse caminho.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Salvar arquivo' })).toBeDisabled();
  await path.fill('Dockerfile');
  await page.getByRole('textbox', { name: 'Conteúdo' }).fill('FROM python:3.12-slim\n');
  // sem clicar em "Salvar arquivo": salvar a Receita leva o arquivo aberto
  await page.getByRole('button', { name: 'Salvar', exact: true }).click();
  await expect
    .poll(() => (rec.body().initialFiles as { path: string }[] | undefined)?.map((f) => f.path))
    .toEqual(['compose.yaml', 'app/main.py', 'Dockerfile']);
});

test('Receitas: excluir um arquivo pede confirmação e tira o arquivo da lista', async ({ page }) => {
  const rec = await openEditor(page);
  page.on('dialog', (d) => void d.accept());
  await page.getByRole('treeitem', { name: 'main.py' }).click();
  await page.getByRole('button', { name: 'Excluir arquivo' }).click();
  await expect(page.getByRole('treeitem', { name: 'main.py' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Salvar', exact: true }).click();
  await expect.poll(() => (rec.body().initialFiles as unknown[] | undefined)?.length).toBe(1);
});
