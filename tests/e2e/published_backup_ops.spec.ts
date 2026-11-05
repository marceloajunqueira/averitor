import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';
import { admin, mockApi, state } from './support';

const GB = 1024 ** 3;

const pub = (over: Record<string, unknown> = {}) => ({
  appId: 'p1', appName: 'Orçamentos', areaName: 'Comercial', state: 'running', monitoring: 'ok', monitoringReason: '',
  memBytes: 256 << 20, cpuMillis: 120, storageBytes: GB, storageMeasuredAt: '2026-11-04T10:00:00Z', storageLimitBytes: 5 * GB, storageBand: 0, ...over,
});

async function open(page: Page, published: unknown[]) {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/operations', async (r) => {
    // parte da resposta fixa do mockApi, com os apps publicados acrescentados
    const body = {
      running: 1, max: 20, workspaces: [],
      server: { memBytes: 90 << 20, cpuMillis: 40, hostTotalBytes: 22 * GB, hostUsedBytes: 16 * GB, hostCpuPercent: 12.5, hostCpus: 8, hostDiskTotalBytes: 500 * GB, hostDiskUsedBytes: 180 * GB },
      publishedApps: published,
    };
    return r.fulfill({ json: body });
  });
  await page.goto('/admin/operations');
  await expect(page.getByRole('heading', { name: 'Operação', level: 1 })).toBeVisible();
}

const openPublished = (page: Page) => page.getByRole('tab', { name: 'Apps publicados' }).click();

test('Operação: apps publicados com estado, consumo e armazenamento ao lado do limite', async ({ page }) => {
  await open(page, [pub()]);
  await openPublished(page);
  const card = page.locator('published-ops-section .card').first();
  await expect(page.locator('published-ops-section').getByRole('heading', { name: 'Apps publicados' })).toBeVisible();
  await expect(card.getByText('Orçamentos')).toBeVisible();
  await expect(card.getByText('Ligado')).toBeVisible();
  await expect(card.getByText('256 MB')).toBeVisible();
  await expect(card.getByText('120 milésimos de núcleo')).toBeVisible();
  await expect(card.getByText('1 GB / 5 GB')).toBeVisible();
});

test('Operação: 80% e 100% do limite ficam destacados em texto', async ({ page }) => {
  await open(page, [
    pub({ appId: 'p1', appName: 'Perto', storageBytes: 4.3 * GB, storageBand: 80 }),
    pub({ appId: 'p2', appName: 'Acima', storageBytes: 6 * GB, storageBand: 100 }),
  ]);
  await openPublished(page);
  await expect(page.locator('published-ops-section .card', { hasText: 'Perto' }).getByText('perto do limite')).toBeVisible();
  await expect(page.locator('published-ops-section .card', { hasText: 'Acima' }).getByText('acima do limite')).toBeVisible();
});

test('Operação: app fora do servidor aparece "sem monitoramento" com o motivo e sem consumo', async ({ page }) => {
  await open(page, [pub({ monitoring: 'unavailable', monitoringReason: 'not_found_here', memBytes: 0, cpuMillis: 0 })]);
  await openPublished(page);
  const card = page.locator('published-ops-section .card').first();
  await expect(card.getByText('Sem monitoramento')).toBeVisible();
  await expect(card.getByText(/não está neste servidor/)).toBeVisible();
  await expect(card.getByText('milésimos')).toHaveCount(0);
});

test('Operação: histórico de 7 dias do app publicado e acessibilidade', async ({ page }) => {
  await open(page, [pub()]);
  await openPublished(page);
  let asked = '';
  await page.route('**/api/v1/operations/history**', (r) => {
    asked = r.request().url();
    const pts = Array.from({ length: 5 }, (_, i) => ({ ts: `2026-11-04T10:0${i}:00Z`, scope: 'published', workspaceId: 'p1', memBytes: (100 + i * 10) << 20, cpuMillis: 50 + i * 20, diskBytes: 0 }));
    return r.fulfill({ json: pts });
  });
  await page.getByRole('button', { name: 'Ver histórico' }).click();
  await expect(page.getByRole('img', { name: 'Memória nos últimos 7 dias' })).toBeVisible();
  await expect(page.getByRole('img', { name: 'Processamento nos últimos 7 dias' })).toBeVisible();
  expect(asked).toContain('scope=published');
  expect(asked).toContain('appId=p1');
  const res = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
  expect(res.violations).toEqual([]);
});

test('Operação: sem apps publicados a tela continua como antes', async ({ page }) => {
  await open(page, []);
  await expect(page.getByRole('heading', { name: 'Apps publicados' })).toHaveCount(0);
  await expect(page.getByRole('tab')).toHaveCount(0);
});

test('Operação: abas separam os ambientes dos apps publicados e funcionam pelo teclado', async ({ page }) => {
  await open(page, [pub()]);
  const envTab = page.getByRole('tab', { name: 'Ambientes' });
  const pubTab = page.getByRole('tab', { name: 'Apps publicados' });
  await expect(envTab).toHaveAttribute('aria-selected', 'true');
  await expect(page.locator('published-ops-section')).toHaveCount(0);
  await envTab.focus();
  await page.keyboard.press('ArrowRight');
  await expect(pubTab).toHaveAttribute('aria-selected', 'true');
  await expect(page.locator('published-ops-section .card')).toHaveCount(1);
  await envTab.click();
  await expect(page.locator('published-ops-section')).toHaveCount(0);
});

test('Operação: o card "Apps publicados" soma memória, CPU e armazenamento só dos apps monitorados', async ({ page }) => {
  await open(page, [
    pub({ appId: 'p1', appName: 'A', memBytes: 256 << 20, cpuMillis: 400, storageBytes: GB }),
    pub({ appId: 'p2', appName: 'B', memBytes: 512 << 20, cpuMillis: 400, storageBytes: 2 * GB }),
    pub({ appId: 'p3', appName: 'C', state: 'stopped', memBytes: 0, cpuMillis: 0, storageBytes: GB }),
    pub({ appId: 'p4', appName: 'D', monitoring: 'unavailable', monitoringReason: 'not_found_here', memBytes: 0, cpuMillis: 0, storageBytes: null }),
  ]);
  const card = page.locator('section.panel', { has: page.getByRole('heading', { name: 'Apps publicados' }) });
  await expect(card).toBeVisible();
  await expect(card.getByText('2/4')).toBeVisible(); // ligados de todos
  await expect(card.getByText('768 MB')).toBeVisible(); // 256 + 512
  await expect(card.getByText('4 GB')).toBeVisible(); // 1 + 2 + 1
  await expect(card.getByText('1 sem monitoramento')).toBeVisible();
  // continua visível na aba de ambientes e sem apps publicados o card não existe
  await expect(page.getByRole('tab', { name: 'Ambientes' })).toHaveAttribute('aria-selected', 'true');
});

test('Operação: sem apps publicados não há card "Apps publicados"', async ({ page }) => {
  await open(page, []);
  await expect(page.locator('section.panel', { has: page.getByRole('heading', { name: 'Apps publicados' }) })).toHaveCount(0);
});
