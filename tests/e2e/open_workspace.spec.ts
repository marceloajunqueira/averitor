import { expect, test, type Page } from '@playwright/test';

const me = {
  user: { id: 'u1', email: 'maria@acme.com', name: 'Maria', role: 'user' },
  areas: [{ id: 'a1', name: 'Financeiro', slug: 'financeiro' }],
};

const myApps = [
  {
    id: 'app1', name: 'orcamento', areaName: 'Financeiro', state: 'stopped', publicUrl: 'https://orcamento.apps.acme.com',
    lastPublicationStatus: 'success', terminalEnabled: false, canTerminal: false,
  },
  {
    id: 'app2', name: 'vendas', areaName: 'Financeiro', state: 'running', publicUrl: '', lastPublicationStatus: 'failed',
    inUseBy: 'João Souza', terminalEnabled: false, canTerminal: false,
  },
];

async function mockApi(page: Page, heartbeat: object = { open: true }) {
  await page.route('**/api/v1/me', (r) => r.fulfill({ json: me }));
  await page.route('**/api/v1/my/apps', (r) => r.fulfill({ json: myApps }));
  await page.route('**/api/v1/my/apps/app1/open', (r) => r.fulfill({ json: { url: '/w/orcamento/', windowId: 'w1', started: true } }));
  await page.route('**/w/orcamento/healthz', (r) => r.fulfill({ json: { status: 'alive' } }));
  await page.route(/\/w\/orcamento\/(\?.*)?$/, (r) =>
    r.fulfill({ contentType: 'text/html', body: '<html><body><h1>code-server</h1></body></html>' }),
  );
  await page.route('**/w/orcamento/_heartbeat', (r) => r.fulfill({ json: heartbeat }));
  await page.route('**/w/orcamento/_close', (r) => r.fulfill({ status: 204 }));
}

test('o user vê a lista com o estado da publicação e quem está usando', async ({ page }) => {
  await mockApi(page);
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Meus ambientes' })).toBeVisible();
  await expect(page.getByText('orcamento', { exact: true })).toBeVisible();
  await expect(page.getByText('Última publicação: no ar')).toBeVisible();
  await expect(page.getByText('Em uso por João Souza')).toBeVisible();
  await expect(page.getByText('Última publicação: falhou')).toBeVisible();
  // o user não tem criar, mover, excluir nem pausar
  await expect(page.getByText('Criar app')).toHaveCount(0);
  await expect(page.getByText('Pausar')).toHaveCount(0);
});

test('abrir o ambiente mostra o editor', async ({ page }) => {
  await mockApi(page);
  await page.goto('/');
  await page.getByRole('button', { name: 'Abrir' }).first().click();
  const frame = page.frameLocator('iframe[title="Editor"]');
  await expect(frame.getByRole('heading', { name: 'code-server' })).toBeVisible({ timeout: 15_000 });
});

test('o admin assumir o ambiente mostra o aviso na janela de quem estava usando', async ({ page }) => {
  await page.clock.install();
  await mockApi(page, { open: false, reason: 'takeover' });
  await page.goto('/open/app1');
  await expect(page.frameLocator('iframe[title="Editor"]').getByRole('heading', { name: 'code-server' })).toBeVisible({ timeout: 15_000 });
  await page.clock.fastForward(16_000);
  await expect(page.getByText('O administrador assumiu este ambiente.')).toBeVisible();
});
