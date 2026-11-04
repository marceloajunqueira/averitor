import { expect, test } from '@playwright/test';
import { FakeCentral } from './central_support';

const GB = 1024 ** 3;

test('Central: a aba "Limite dos apps" salva o padrão, a exceção do ambiente e a do app', async ({ page }) => {
  const c = new FakeCentral();
  c.authed = true;
  await c.install(page);
  let data = { defaultBytes: 5 * GB, contact: '', tenants: [{ tenantId: 't1', name: 'Acme', slug: 'acme', limitBytes: null as number | null, usedBytes: 2 * GB }] };
  const sent: string[] = [];
  await page.route('**/api/v1/central/backup', (r) =>
    r.fulfill({ json: { settings: { backupRetentionDays: 7, backupHour: 3, backupStorage: 'local', backupConnectionId: '' }, default: { connectionId: '' }, listing: {} } }),
  );
  await page.route('**/api/v1/central/backup/connections', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/v1/central/volume-limits', (r) => r.fulfill({ json: data }));
  await page.route('**/api/v1/central/volume-limits/default', (r) => {
    const b = r.request().postDataJSON() as { bytes: number; contact: string };
    sent.push(`default:${b.bytes}:${b.contact}`);
    data = { ...data, defaultBytes: b.bytes, contact: b.contact };
    return r.fulfill({ json: { defaultBytes: b.bytes, contact: b.contact } });
  });
  await page.route('**/api/v1/central/tenants/t1/volume-limit', (r) => {
    const b = r.request().postDataJSON() as { bytes: number | null };
    sent.push(`tenant:${b.bytes}`);
    data = { ...data, tenants: [{ ...data.tenants[0]!, limitBytes: b.bytes }] };
    return r.fulfill({ status: 204 });
  });
  await page.route('**/api/v1/central/tenants/t1/apps/*/volume-limit', (r) => {
    const b = r.request().postDataJSON() as { bytes: number | null };
    sent.push(`app:${new URL(r.request().url()).pathname.split('/')[7]}:${b.bytes}`);
    return r.fulfill({ status: 204 });
  });

  await page.goto('/#/backup');
  await page.getByRole('tab', { name: 'Limite dos apps', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Limite de tamanho dos dados dos apps publicados' })).toBeVisible();
  await expect(page.getByRole('row', { name: /Acme/ }).getByText('2 GB')).toBeVisible();

  await page.getByLabel('Limite padrão por app (GB)').first().fill('10');
  await page.getByLabel('Quem procurar para aumentar o limite').fill('central@averitor.com');
  await page.getByRole('button', { name: 'Salvar' }).first().click();
  await expect.poll(() => sent).toContain(`default:${10 * GB}:central@averitor.com`);

  await page.getByLabel('Limite de Acme (GB)').fill('20');
  await page.getByRole('row', { name: /Acme/ }).getByRole('button', { name: 'Salvar' }).click();
  await expect.poll(() => sent).toContain(`tenant:${20 * GB}`);
  await expect(page.getByRole('row', { name: /Acme/ }).getByText('20 GB')).toBeVisible();

  await page.getByRole('combobox', { name: 'Ambiente' }).click();
  await page.getByRole('option', { name: 'Acme' }).click();
  await page.getByLabel('Identificador do app').fill('app9');
  await page.getByLabel('Limite padrão por app (GB)').last().fill('30');
  await page.getByRole('button', { name: 'Salvar' }).last().click();
  await expect.poll(() => sent).toContain(`app:app9:${30 * GB}`);
});
