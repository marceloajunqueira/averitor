import { expect, test } from '@playwright/test';
import { FakeCentral } from './central_support';
import { admin, mockApi, state } from './support';

const listing = (over: Record<string, unknown> = {}) => ({
  backups: [
    { name: 'averitor-20261104-030000-auto.tar.gz.enc', kind: 'auto', createdAt: '2026-11-04T03:00:00Z', sizeBytes: 3 * 1024 * 1024, local: true, external: false },
  ],
  busy: false, storage: 'local', externalName: '', externalError: false, localBytes: 3 * 1024 * 1024, externalBytes: 0,
  retentionDays: 7, hour: 3, lastError: '', lastErrorAt: '', ...over,
});

test('Backups (standalone): o backup do Averitor aparece e "fazer agora" chama o servidor', async ({ page }) => {
  await mockApi(page, state(admin));
  let posts = 0;
  await page.route('**/api/v1/instance-backups', (r) => {
    if (r.request().method() === 'POST') {
      posts++;
      return r.fulfill({ status: 202, json: {} });
    }
    return r.fulfill({ json: listing() });
  });
  await page.goto('/admin/backups');
  await page.getByRole('tab', { name: 'Averitor', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Backup do Averitor' })).toBeVisible();
  await expect(page.getByText('Automático')).toBeVisible();
  page.once('dialog', (d) => void d.accept());
  await page.getByRole('button', { name: 'Fazer backup do Averitor agora' }).click();
  await expect(page.getByText('Backup do Averitor iniciado.')).toBeVisible();
  expect(posts).toBe(1);
});

test('Backups (multi-tenant): sem a rota do portal, o cartão do Averitor não aparece', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/instance-backups', (r) => r.fulfill({ status: 404, json: { error: { code: 'not_found' } } }));
  await page.goto('/admin/backups');
  await expect(page.getByRole('heading', { name: 'Backups dos apps' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Backup do Averitor' })).toHaveCount(0);
  await expect(page.getByRole('tab', { name: 'Averitor', exact: true })).toHaveCount(0); // multi-tenant: só as duas abas
  await expect(page.getByRole('tab')).toHaveCount(2);
});

test('Central: menu Backup salva a configuração própria e faz o backup agora', async ({ page }) => {
  const c = new FakeCentral();
  c.authed = true;
  await c.install(page);
  const drive = { id: 'd1', kind: 'backup', provider: 's3', name: 'B2 da central', config: { bucket: 'bkt', endpoint: 'https://s3.exemplo.com' }, credentialsSet: true };
  const puts: Record<string, unknown>[] = [];
  let runs = 0;
  const defaults: Record<string, unknown>[] = [];
  let standard = { connectionId: '' };
  let settings = { backupRetentionDays: 7, backupHour: 3, backupStorage: 'local', backupConnectionId: '' };
  await page.route('**/api/v1/central/backup', (r) => r.fulfill({ json: { settings, default: standard, listing: listing() } }));
  await page.route('**/api/v1/central/backup/default', (r) => {
    standard = r.request().postDataJSON() as typeof standard;
    defaults.push(standard);
    return r.fulfill({ json: standard });
  });
  await page.route('**/api/v1/central/backup/connections', (r) => r.fulfill({ json: [drive] }));
  await page.route('**/api/v1/central/backup/settings', (r) => {
    settings = r.request().postDataJSON() as typeof settings;
    puts.push(settings);
    return r.fulfill({ json: settings });
  });
  await page.route('**/api/v1/central/backup/run', (r) => {
    runs++;
    return r.fulfill({ status: 202, json: {} });
  });
  await page.goto('/');
  await page.getByRole('navigation', { name: 'Seções da central' }).getByRole('link', { name: 'Backup' }).click();
  await expect(page).toHaveURL(/#\/backup$/);
  await expect(page.getByRole('heading', { name: 'Backup do Averitor', level: 1 })).toBeVisible();
  const tab = (name: string) => page.getByRole('tab', { name, exact: true });
  await expect(page.getByRole('tab')).toHaveText(['Averitor Padrão', 'Backup da central', 'Integrações', 'Backups', 'Limite dos apps']);
  await expect(tab('Averitor Padrão')).toHaveAttribute('aria-selected', 'true');

  // aba Integrações: as da central
  await tab('Integrações').click();
  await expect(page.getByRole('heading', { name: 'B2 da central' })).toBeVisible();

  // aba Averitor Padrão: pasta do servidor por padrão; escolhe a integração do Drive/S3 da central
  await tab('Averitor Padrão').click();
  await page.getByRole('combobox', { name: 'Onde guardar o Averitor Padrão' }).click();
  await page.getByRole('option', { name: 'B2 da central' }).click();
  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect(page.getByText('Salvo')).toBeVisible();
  expect(defaults[0]).toEqual({ connectionId: 'd1' });

  // aba Backup da central: retenção, horário e destino do backup do próprio Averitor
  await tab('Backup da central').click();
  await page.getByRole('checkbox', { name: 'Backup externo' }).check();
  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect(page.getByText('Salvo')).toBeVisible();
  expect(puts[0]).toMatchObject({ backupStorage: 'both', backupConnectionId: 'd1', backupRetentionDays: 7 });

  // aba Backups: a lista e o backup agora
  await tab('Backups').click();
  page.once('dialog', (d) => void d.accept());
  await page.getByRole('button', { name: 'Fazer backup do Averitor agora' }).click();
  await expect(page.getByText('Backup do Averitor iniciado.')).toBeVisible();
  expect(runs).toBe(1);
});
