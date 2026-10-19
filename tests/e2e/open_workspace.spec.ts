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
  await page.route('**/api/v1/my/apps/app1/status', (r) => r.fulfill({ json: { state: 'running' } }));
  await page.route('**/w/orcamento/_ready', (r) => r.fulfill({ json: { ready: true } }));
  await page.route(/\/w\/orcamento\/(\?.*)?$/, (r) =>
    r.fulfill({ contentType: 'text/html', body: '<html><body><h1>code-server</h1></body></html>' }),
  );
  await page.route('**/w/orcamento/_heartbeat', (r) => r.fulfill({ json: heartbeat }));
  await page.route('**/w/orcamento/_close', (r) => r.fulfill({ status: 204 }));
}

test('o user vê a lista com o estado da publicação e quem está usando', async ({ page }) => {
  await mockApi(page);
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Apps', level: 1 })).toBeVisible();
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
  // "Pré-visualizar" e "Publicar alterações" valem para todos os agentes, não só para os de conversa
  await expect(page.getByRole('button', { name: 'Pré-visualizar' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Publicar alterações' })).toBeVisible();
});

test('o admin liberar o bloqueio mostra o aviso na janela de quem estava usando', async ({ page }) => {
  await page.clock.install();
  await mockApi(page, { open: false, reason: 'takeover' });
  await page.goto('/open/app1');
  await expect(page.frameLocator('iframe[title="Editor"]').getByRole('heading', { name: 'code-server' })).toBeVisible({ timeout: 15_000 });
  await page.clock.fastForward(16_000);
  await expect(page.getByText('O administrador liberou este ambiente.')).toBeVisible();
});

test('janela fechada por queda de conexão é refeita sem aviso e sem recarregar a interface', async ({ page }) => {
  await page.clock.install();
  await mockApi(page);
  let opens = 0;
  await page.route('**/api/v1/my/apps/app1/open', (r) => {
    opens += 1;
    return r.fulfill({ json: { url: '/w/orcamento/', windowId: `w${opens}`, started: opens === 1 } });
  });
  let beats = 0;
  await page.route('**/w/orcamento/_heartbeat', (r) => {
    beats += 1;
    return r.fulfill({ json: beats === 1 ? { open: false, reason: 'disconnect' } : { open: true } });
  });
  await page.goto('/open/app1');
  const frame = page.frameLocator('iframe[title="Editor"]');
  await expect(frame.getByRole('heading', { name: 'code-server' })).toBeVisible({ timeout: 15_000 });
  await page.clock.fastForward(16_000);
  await expect.poll(() => opens).toBe(2);
  await expect(page.getByText('A conexão foi perdida')).toHaveCount(0);
  await expect(frame.getByRole('heading', { name: 'code-server' })).toBeVisible();
  await page.clock.fastForward(16_000);
  await expect.poll(() => beats).toBeGreaterThan(1);
  await expect(page.getByText('A conexão foi perdida')).toHaveCount(0);
});

test('com o ambiente na fila, a pessoa vê a posição e o editor abre quando chega a vez', async ({ page }) => {
  await mockApi(page);
  let calls = 0;
  await page.route('**/api/v1/my/apps/app1/status', (r) => {
    calls += 1;
    return r.fulfill({ json: calls === 1 ? { state: 'queued', position: 3 } : { state: 'running' } });
  });
  await page.goto('/open/app1');
  await expect(page.getByText('você está na fila (posição 3)', { exact: false })).toBeVisible();
  await expect(page.frameLocator('iframe[title="Editor"]').getByRole('heading', { name: 'code-server' })).toBeVisible({ timeout: 15_000 });
});

test('a lista mostra o build em andamento e a posição na fila', async ({ page }) => {
  await mockApi(page);
  await page.route('**/api/v1/my/apps', (r) =>
    r.fulfill({
      json: [
        { ...myApps[0], state: 'preparing', activity: { kind: 'provision', queued: false } },
        { ...myApps[1], state: 'stopped', activity: { kind: 'start', queued: true, position: 2 } },
      ],
    }),
  );
  await page.goto('/');
  await expect(page.getByText('Em build', { exact: true })).toBeVisible();
  await expect(page.getByText('Na fila para ligar (posição 2)')).toBeVisible();
});

test('o editor ocupa a área toda ao lado do menu e tem cabeçalho com o nome e o botão de voltar', async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await mockApi(page);
  await page.goto('/');
  await page.getByRole('button', { name: 'Abrir' }).first().click();
  const header = page.locator('editor-frame-page header');
  await expect(header.getByRole('heading', { name: 'orcamento' })).toBeVisible();
  await expect(page.locator('admin-shell header').first()).not.toBeVisible(); // a barra do topo some no editor
  const frame = page.locator('editor-frame-page iframe');
  await expect(frame).toBeVisible();
  const box = await frame.boundingBox();
  expect(box!.width).toBeGreaterThan(1400); // sem a largura máxima do conteúdo
  expect(box!.x + box!.width).toBeGreaterThan(1590);
  await header.getByRole('button', { name: 'Voltar' }).click();
  await expect(page.getByRole('heading', { name: 'Apps', level: 1 })).toBeVisible();
});

test('o voltar do editor leva à lista mesmo depois de navegar dentro do iframe', async ({ page }) => {
  await mockApi(page);
  await page.goto('/');
  await page.getByRole('button', { name: 'Abrir' }).first().click();
  const frame = page.locator('editor-frame-page iframe');
  await expect(frame).toBeVisible();
  await expect(page.frameLocator('iframe[title="Editor"]').getByRole('heading', { name: 'code-server' })).toBeVisible({ timeout: 15_000 });
  await frame.evaluate((f: HTMLIFrameElement) => {
    f.contentWindow!.history.pushState({}, '', '/w/orcamento/outra');
    f.contentWindow!.history.pushState({}, '', '/w/orcamento/mais-uma');
  });
  await page.locator('editor-frame-page header').getByRole('button', { name: 'Voltar' }).click();
  await expect(page.getByRole('heading', { name: 'Apps', level: 1 })).toBeVisible();
});
