import { expect, test } from '@playwright/test';
import { admin, mockApi, state } from './support';

const GB = 1024 ** 3;

const row = (over: Record<string, unknown>) => ({
  appId: 'x', appName: 'x', areaName: 'Comercial', enabled: true, coverage: 'full', coverageReason: '', lastOkAt: new Date().toISOString(),
  lastError: '', lastErrorAt: '', volumesBytes: GB, measuredAt: '2026-11-04T03:00:00Z', limitBytes: 5 * GB, limitSource: 'default', overLimit: false,
  band: 0, busy: '', step: '', done: 0, total: 0, backups: [], ...over,
});

test('Cobertura: cada situação aparece com selo, motivo e como resolver; ninguém fica "protegido" sem backup recente', async ({ page }) => {
  await mockApi(page, state(admin));
  const apps = [
    row({ appId: 'a1', appName: 'Protegido-ok' }),
    row({ appId: 'a2', appName: 'Outro-servidor', coverage: 'only_env', coverageReason: 'not_found_here' }),
    row({ appId: 'a3', appName: 'Acima-do-limite', coverage: 'only_env', coverageReason: 'over_limit', volumesBytes: 6 * GB, overLimit: true, band: 100 }),
    row({ appId: 'a4', appName: 'Desligado', enabled: false, coverage: 'none', coverageReason: 'disabled' }),
    row({ appId: 'a5', appName: 'Sem-suporte', coverage: 'none', coverageReason: 'publisher_unsupported' }),
    row({ appId: 'a6', appName: 'Por-fora', coverage: 'unmanaged', enabled: false, volumesBytes: null }),
    row({ appId: 'a7', appName: 'Novo', coverage: 'pending', lastOkAt: '' }),
    row({ appId: 'a8', appName: 'Velho', coverage: 'stale' }),
  ];
  await page.route('**/api/v1/published-backups', (r) => r.fulfill({ json: { storage: 'local', destination: '', contact: 'suporte@acme.com', apps } }));
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Apps publicados' }).click();
  const cell = (name: string) => page.getByRole('row', { name: new RegExp(name) });

  await expect(cell('Protegido-ok').getByText('Protegido', { exact: true })).toBeVisible();
  await expect(cell('Protegido-ok').getByText(/Ligue|Reduza|Para entrar|Para guardar/)).toHaveCount(0);

  await expect(cell('Outro-servidor').getByText('Só variáveis')).toBeVisible();
  await expect(cell('Outro-servidor').getByText('O app não está neste servidor.')).toBeVisible();
  await expect(cell('Outro-servidor').getByText(/Coolify precisa estar no mesmo servidor/)).toBeVisible();
  await expect(cell('Outro-servidor').getByText('Protegido', { exact: true })).toHaveCount(0); // SC-007

  await expect(cell('Acima-do-limite').getByText('Só variáveis')).toBeVisible();
  await expect(cell('Acima-do-limite').getByText(/peça aumento do limite a suporte@acme.com/)).toBeVisible();

  await expect(cell('Desligado').getByText('Sem cobertura')).toBeVisible();
  await expect(cell('Desligado').getByText(/Ligue o backup deste app/)).toBeVisible();

  await expect(cell('Sem-suporte').getByText('Sem cobertura')).toBeVisible();
  await expect(cell('Sem-suporte').getByText(/não oferece essa função/)).toBeVisible();

  await expect(cell('Por-fora').getByText('Publicado fora do Averitor')).toBeVisible();
  await expect(cell('Por-fora').getByText(/publique o app pelo Averitor/)).toBeVisible();
  await expect(cell('Por-fora').getByRole('button', { name: 'Fazer backup agora' })).toHaveCount(0);

  await expect(cell('Novo').getByText('Aguardando o primeiro backup')).toBeVisible();
  await expect(cell('Novo').getByText('Protegido', { exact: true })).toHaveCount(0); // SC-004
  await expect(cell('Velho').getByText('Backup desatualizado')).toBeVisible();
  await expect(cell('Velho').getByText('Protegido', { exact: true })).toHaveCount(0);
});
