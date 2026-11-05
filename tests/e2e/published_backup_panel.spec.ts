import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';
import { admin, mockApi, state } from './support';

const GB = 1024 ** 3;

const app = (over: Record<string, unknown> = {}) => ({
  appId: 'app1', appName: 'Orçamentos', areaName: 'Comercial', enabled: true, coverage: 'full', coverageReason: '',
  lastOkAt: '2026-11-04T03:00:00Z', lastError: '', lastErrorAt: '', volumesBytes: 1 * GB, measuredAt: '2026-11-04T03:00:00Z',
  limitBytes: 5 * GB, limitSource: 'default', overLimit: false, band: 0, busy: '', step: '', done: 0, total: 0,
  backups: [{ name: '20261104T030000Z-auto.avpub', kind: 'auto', at: '2026-11-04T03:00:00Z', bytes: 2 * 1024 * 1024, local: true, external: false }],
  ...over,
});

const detail = (a: ReturnType<typeof app>, over: Record<string, unknown> = {}) => ({
  ...a, destination: 'Servidor do Averitor', storage: 'local',
  runs: [
    { id: 'r1', appId: 'app1', kind: 'auto', status: 'ok', startedAt: '2026-11-04T03:00:00Z', finishedAt: '2026-11-04T03:01:00Z', bytes: 2 * 1024 * 1024, destination: 'local' },
    { id: 'r2', appId: 'app1', kind: 'manual', status: 'failed', startedAt: '2026-11-03T10:00:00Z', bytes: 0, destination: 'local', error: 'sem espaço no destino' },
  ],
  ...over,
});

async function setup(page: Page, apps: ReturnType<typeof app>[], opts: { editable?: boolean } = {}) {
  await mockApi(page, state(admin));
  const calls: string[] = [];
  const posts: unknown[] = [];
  let list = apps;
  await page.route('**/api/v1/published-backups', (r) => r.fulfill({ json: { storage: 'local', destination: 'Servidor do Averitor', contact: 'suporte@acme.com', apps: list } }));
  await page.route('**/api/v1/apps/*/published-backups', (r) => {
    const id = new URL(r.request().url()).pathname.split('/')[4]!;
    if (r.request().method() === 'POST') {
      calls.push(`backup:${id}`);
      list = list.map((x) => (x.appId === id ? { ...x, busy: 'backup', step: 'volume' } : x));
      return r.fulfill({ status: 202, json: {} });
    }
    return r.fulfill({ json: detail(list.find((x) => x.appId === id)!) });
  });
  await page.route('**/api/v1/apps/*/published-backups/settings', (r) => {
    const body = r.request().postDataJSON() as { enabled: boolean };
    const id = new URL(r.request().url()).pathname.split('/')[4]!;
    calls.push(`enabled:${id}:${body.enabled}`);
    list = list.map((x) => (x.appId === id ? { ...x, enabled: body.enabled, coverage: body.enabled ? 'full' : 'none', coverageReason: body.enabled ? '' : 'disabled' } : x));
    return r.fulfill({ status: 204 });
  });
  await page.route('**/api/v1/apps/*/published-backups/*/restore', (r) => {
    const body = r.request().postDataJSON() as { dryRun?: boolean; confirm?: boolean };
    posts.push(body);
    if (body.dryRun)
      return r.fulfill({
        json: {
          backup: list[0]!.backups[0], mounts: [{ mount: '/data', bytes: 2 * 1024 * 1024, match: 'ok' }],
          envAdd: ['NOVA_CHAVE'], envChange: ['API_URL'], envRemove: ['ANTIGA'], overLimit: false, canStop: true,
        },
      });
    return r.fulfill({ status: 202, json: {} });
  });
  await page.route('**/api/v1/volume-limits', (r) =>
    r.fulfill({ json: { defaultBytes: 5 * GB, tenantBytes: null, effectiveBytes: 5 * GB, contact: 'suporte@acme.com', editable: opts.editable ?? true } }),
  );
  return { calls, posts };
}

test('Apps publicados: situação, backup agora e liga/desliga', async ({ page }) => {
  const { calls } = await setup(page, [app(), app({ appId: 'app2', appName: 'Portal', coverage: 'unmanaged', enabled: false, backups: [], volumesBytes: null })]);
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  await expect(page.getByRole('heading', { name: 'Apps publicados' })).toBeVisible();
  const row = page.getByRole('row', { name: /Orçamentos/ });
  await expect(row.getByText('Protegido')).toBeVisible();
  await expect(row.getByText('1 GB / 5 GB')).toBeVisible();
  await expect(page.getByRole('row', { name: /Portal/ }).getByText('Publicado fora do Averitor')).toBeVisible();
  await expect(page.getByRole('row', { name: /Portal/ }).getByRole('button', { name: 'Fazer backup agora' })).toHaveCount(0);

  await row.getByRole('button', { name: 'Fazer backup agora' }).click();
  await expect(page.getByText('Backup de “Orçamentos” iniciado.')).toBeVisible();
  expect(calls).toContain('backup:app1');
  await expect(row.getByText(/Fazendo backup/)).toBeVisible();
});

test('Apps publicados: desligar o backup mostra "Sem cobertura" com o motivo', async ({ page }) => {
  const { calls } = await setup(page, [app()]);
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  await page.getByRole('switch', { name: 'Backup automático de Orçamentos' }).click();
  await expect(page.getByText('Sem cobertura')).toBeVisible();
  await expect(page.getByText('Backup desligado para este app.')).toBeVisible();
  expect(calls).toContain('enabled:app1:false');
});

test('Apps publicados: a última falha e o limite excedido aparecem em texto', async ({ page }) => {
  await setup(page, [app({ lastError: 'destino indisponível', lastErrorAt: '2026-11-04T04:00:00Z', volumesBytes: 6 * GB, overLimit: true, band: 100 })]);
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  await expect(page.getByText(/destino indisponível/)).toBeVisible();
  await expect(page.getByText('6 GB / 5 GB')).toBeVisible();
  await expect(page.getByText(/acima do limite/i)).toBeVisible();
});

test('Apps publicados: restaurar mostra o plano sem valores e só restaura após confirmar', async ({ page }) => {
  const { posts } = await setup(page, [app()]);
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  const started = Date.now();
  await page.getByRole('button', { name: 'Orçamentos' }).click();
  await expect(page.getByRole('heading', { name: 'Histórico de execuções (90 dias)' })).toBeVisible();
  await expect(page.getByText('sem espaço no destino')).toBeVisible();
  await page.getByRole('button', { name: 'Restaurar' }).click();
  await expect(page.getByText(/Restaurar .+ para o backup de/)).toBeVisible();
  for (const n of ['NOVA_CHAVE', 'API_URL', 'ANTIGA', '/data']) await expect(page.getByText(n, { exact: false }).first()).toBeVisible();
  expect(posts).toHaveLength(1); // só o plano; nada foi restaurado
  await page.getByRole('button', { name: 'Restaurar', exact: true }).last().click();
  await expect(page.getByText(/Restauração de “.+” iniciada\./)).toBeVisible();
  expect(posts).toEqual([{ dryRun: true }, { confirm: true }]);
  expect(Date.now() - started).toBeLessThan(5 * 60_000); // SC-002
});

test('Apps publicados: o plano bloqueia a restauração quando faltam as pastas de dados', async ({ page }) => {
  await setup(page, [app()]);
  await page.route('**/api/v1/apps/*/published-backups/*/restore', (r) =>
    r.fulfill({ json: { backup: app().backups[0], mounts: [{ mount: '/data', bytes: 10, match: 'missing' }], envAdd: [], envChange: [], envRemove: [], overLimit: false, canStop: true } }),
  );
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  await page.getByRole('button', { name: 'Orçamentos' }).click();
  await page.getByRole('button', { name: 'Restaurar' }).click();
  await expect(page.getByText(/não tem mais todas as pastas de dados/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Restaurar', exact: true }).last()).toBeDisabled();
});

test('Limite de tamanho: no standalone o admin edita; no tenant só vê e sabe a quem pedir', async ({ page }) => {
  await setup(page, [app()], { editable: false });
  await page.goto('/admin/settings?tab=backups');
  await expect(page.getByRole('heading', { name: 'Limite de tamanho dos dados dos apps' })).toBeVisible();
  await expect(page.getByText('Para aumentar o limite, fale com suporte@acme.com.')).toBeVisible();
  await expect(page.getByLabel('Limite padrão por app (GB)')).toHaveCount(0);
});

test('Limite de tamanho: o admin do standalone salva o padrão e o contato', async ({ page }) => {
  await setup(page, [app()]);
  let saved: unknown;
  await page.route('**/api/v1/volume-limits', (r) => {
    if (r.request().method() === 'PUT') {
      saved = r.request().postDataJSON();
      return r.fulfill({ json: { defaultBytes: 8 * GB, tenantBytes: null, effectiveBytes: 8 * GB, contact: 'ti@acme.com', editable: true } });
    }
    return r.fulfill({ json: { defaultBytes: 5 * GB, tenantBytes: null, effectiveBytes: 5 * GB, contact: '', editable: true } });
  });
  await page.goto('/admin/settings?tab=backups');
  await page.getByLabel('Limite padrão por app (GB)').fill('8');
  await page.getByLabel('Quem procurar para aumentar o limite').fill('ti@acme.com');
  await page.getByRole('button', { name: 'Aplicar limite' }).click();
  await expect.poll(() => saved).toEqual({ defaultBytes: 8 * GB, contact: 'ti@acme.com' });
});

test('Publicação: republicar acima do limite mostra tamanho, limite e a quem pedir', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps/app1/publication/deploy', (r) =>
    r.fulfill({ status: 422, json: { error: { code: 'volume_limit_exceeded', params: { usedBytes: 6 * GB, limitBytes: 5 * GB, contact: 'suporte@acme.com' } } } }),
  );
  await page.goto('/apps/app1/publication');
  await page.getByRole('button', { name: 'Republicar' }).click();
  await expect(page.getByRole('alert').filter({ hasText: 'ocupam 6 GB e o limite é 5 GB' })).toContainText('suporte@acme.com');
});

test('Apps publicados: a lista e a página de backups do app passam na checagem de acessibilidade (WCAG 2.1 AA)', async ({ page }) => {
  await setup(page, [app({ lastError: 'falhou', lastErrorAt: '2026-11-04T04:00:00Z' })]);
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  await expect(page.getByRole('row', { name: /Orçamentos/ })).toBeVisible();
  const tags = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'];
  expect((await new AxeBuilder({ page }).withTags(tags).analyze()).violations).toEqual([]);
  await page.getByRole('button', { name: 'Orçamentos' }).click();
  await expect(page.getByRole('heading', { name: 'Backups', exact: true })).toBeVisible();
  expect((await new AxeBuilder({ page }).withTags(tags).analyze()).violations).toEqual([]);
});

test('Backups: abas separam os ambientes dos apps publicados e funcionam pelo teclado', async ({ page }) => {
  await setup(page, [app()]);
  await page.goto('/admin/backups');
  const envTab = page.getByRole('tab', { name: 'Ambientes' });
  const pubTab = page.getByRole('tab', { name: 'Apps publicados' });
  await expect(envTab).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('button', { name: 'Fazer backup de tudo agora' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Apps publicados' })).toHaveCount(0);
  await envTab.focus();
  await page.keyboard.press('ArrowRight');
  await expect(pubTab).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('heading', { name: 'Apps publicados' })).toBeVisible();
  await expect(page.getByText('Destino dos backups')).toBeVisible();
  await pubTab.click();
  await envTab.click();
  await expect(page.getByRole('button', { name: 'Fazer backup de tudo agora' })).toBeVisible();
});

test('Apps publicados: cards de quantidade e espaço e o backup de tudo', async ({ page }) => {
  await setup(page, [
    app({ backups: [
      { name: 'a.avpub', kind: 'auto', at: '2026-11-04T03:00:00Z', bytes: 3 * 1024 * 1024, local: true, external: false },
      { name: 'b.avpub', kind: 'manual', at: '2026-11-03T03:00:00Z', bytes: 1024 * 1024, local: true, external: false },
    ] }),
    app({ appId: 'app3', appName: 'Outro', backups: [{ name: 'c.avpub', kind: 'auto', at: '2026-11-04T03:00:00Z', bytes: 2 * 1024 * 1024, local: true, external: false }] }),
    app({ appId: 'app2', appName: 'Por-fora', coverage: 'unmanaged', enabled: false, backups: [] }),
  ]);
  let all = 0;
  await page.route('**/api/v1/published-backups', (r) => {
    if (r.request().method() === 'POST') {
      all++;
      return r.fulfill({ status: 202, json: { started: 2, skipped: 0 } });
    }
    return r.fallback();
  });
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  const stat = (label: string) => page.locator('published-backups-panel .stat', { hasText: label });
  await expect(stat('Apps')).toContainText('2');
  await expect(stat('Backups')).toContainText('3');
  await expect(stat('Averitor Padrão')).toContainText('6 MB');
  page.once('dialog', (d) => void d.accept());
  await page.getByRole('button', { name: 'Fazer backup de tudo agora' }).click();
  await expect(page.getByText('Backup iniciado em 2 apps')).toBeVisible();
  expect(all).toBe(1);
});

test('Apps publicados: backups nulos vindos da API não quebram a tela', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(e.message));
  await setup(page, [app({ backups: null as unknown as [] }), app({ appId: 'app2', appName: 'Outro', backups: null as unknown as [], coverage: 'unmanaged' })]);
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  await expect(page.getByRole('row', { name: /Orçamentos/ })).toBeVisible();
  await page.route('**/api/v1/apps/*/published-backups', (r) => r.fulfill({ json: { ...detail(app()), backups: null } }));
  await page.getByRole('button', { name: 'Orçamentos' }).click();
  await expect(page.getByText('Ainda não há backups deste app.')).toBeVisible();
  expect(errors).toEqual([]);
});

test('Backups (standalone): a aba Averitor separa o backup do Averitor dos ambientes e dos apps publicados', async ({ page }) => {
  await setup(page, [app()]);
  await page.route('**/api/v1/instance-backups', (r) =>
    r.fulfill({ json: { backups: [], busy: false, storage: 'local', externalName: '', externalError: false, localBytes: 0, externalBytes: 0, retentionDays: 7, hour: 3, lastError: '', lastErrorAt: '' } }),
  );
  await page.goto('/admin/backups');
  await expect(page.getByRole('tab')).toHaveText(['Ambientes', 'Apps publicados', 'Averitor']);
  await expect(page.getByRole('heading', { name: 'Backup do Averitor' })).toHaveCount(0);
  await page.getByRole('tab', { name: 'Ambientes' }).focus();
  await page.keyboard.press('End');
  await expect(page.getByRole('tab', { name: 'Averitor', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('heading', { name: 'Backup do Averitor' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Fazer backup de tudo agora' })).toHaveCount(0);
  await expect(page.locator('published-backups-panel')).toHaveCount(0);
  await page.getByRole('tab', { name: 'Ambientes' }).click();
  await expect(page.getByRole('heading', { name: 'Backup do Averitor' })).toHaveCount(0);
});

test('Apps publicados: o nome do app abre a página de backups do app, na aba Apps publicados', async ({ page }) => {
  await setup(page, [app(), app({ appId: 'app2', appName: 'Por-fora', coverage: 'unmanaged', enabled: false, backups: [] })]);
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  await expect(page.getByRole('button', { name: 'Por-fora' })).toHaveCount(0); // fora do Averitor: sem página de backups
  await page.getByRole('button', { name: 'Orçamentos' }).click();
  await expect(page).toHaveURL(/\/admin\/apps\/app1\/backups\?tab=published$/);
  await expect(page.getByRole('tab')).toHaveText(['Ambientes', 'Apps publicados']);
  await expect(page.getByRole('tab', { name: 'Apps publicados' })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('heading', { name: 'Histórico de execuções (90 dias)' })).toBeVisible();
  await expect(page.locator('published-app-backups')).toHaveCount(1);
  await page.getByRole('tab', { name: 'Ambientes' }).click();
  await expect(page.getByRole('heading', { name: 'Histórico de execuções (90 dias)' })).toHaveCount(0);
  await expect(page.locator('published-app-backups')).toHaveCount(0);
  await page.getByRole('tab', { name: 'Ambientes' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('tab', { name: 'Apps publicados' })).toHaveAttribute('aria-selected', 'true');
});

test('Página de backups do app: sem a aba Apps publicados quando o app não é publicado pelo Averitor ou para quem não é admin', async ({ page }) => {
  await setup(page, [app()]);
  await page.route('**/api/v1/apps/app1/published-backups', (r) => r.fulfill({ json: { ...detail(app()), coverage: 'unmanaged', enabled: false } }));
  await page.goto('/admin/apps/app1/backups');
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(page.getByRole('tab')).toHaveCount(0);
  await page.route('**/api/v1/apps/app1/published-backups', (r) => r.fulfill({ status: 403, json: { error: { code: 'forbidden' } } }));
  await page.goto('/admin/apps/app1/backups?tab=published');
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(page.getByRole('tab')).toHaveCount(0);
  await expect(page.locator('published-app-backups')).toHaveCount(0);
});

test('Configurações → Backups: configuração própria dos apps publicados, separada da dos ambientes', async ({ page }) => {
  await setup(page, [app()]);
  let saved: Record<string, unknown> | undefined;
  await page.route('**/api/v1/published-backups/config', (r) => {
    if (r.request().method() === 'PUT') {
      saved = r.request().postDataJSON() as Record<string, unknown>;
      return r.fulfill({ json: { ...saved, custom: true } });
    }
    return r.fulfill({ json: { retentionDays: 7, hour: 3, storage: 'local', connectionId: '', custom: false } });
  });
  await page.goto('/admin/settings?tab=backups');
  await expect(page.getByRole('heading', { name: 'Backup dos ambientes de edição' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Backup dos apps publicados' })).toBeVisible();
  await expect(page.getByText(/Ainda sem configuração própria/)).toBeVisible();
  const block = page.locator('published-backup-settings');
  await block.getByLabel('Guardar backups').fill('30');
  await block.getByLabel('Hora do backup diário').fill('22');
  await block.getByRole('button', { name: 'Aplicar aos apps publicados' }).click();
  await expect(block.getByText('Salvo')).toBeVisible();
  expect(saved).toEqual({ retentionDays: 30, hour: 22, storage: 'local', connectionId: '' });
  await expect(page.getByText(/Ainda sem configuração própria/)).toHaveCount(0);
});
