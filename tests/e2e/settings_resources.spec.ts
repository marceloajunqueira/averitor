import { expect, test } from '@playwright/test';
import { admin, mockApi, state } from './support';

// Recursos padrão dos ambientes: valem para as Receitas que deixam memória, CPU ou disco em branco.
test('Configurações: os recursos padrão aparecem, são gravados e os mínimos são apontados', async ({ page }) => {
  await mockApi(page, state(admin));
  const settings = {
    ttlMinutes: 240, windowIdleMinutes: 60, graceMinutes: 5, maxRunning: 20, auditRetentionMonths: 12, metricsRetentionDays: 7,
    appLoginConnectionId: '', appSessionHours: 8, revocationMinutes: 5, publicationLogRetentionDays: 30, publicationLogMaxKB: 256,
    publicationsPerApp: 50, backupRetentionDays: 7, backupHour: 3, language: 'pt-BR',
    defaultMemoryMB: 2048, defaultCpus: 1, defaultDiskMB: 2048,
  };
  const puts: Record<string, unknown>[] = [];
  await page.route('**/api/v1/settings', (r) => {
    if (r.request().method() === 'PUT') {
      const body = r.request().postDataJSON() as Record<string, number>;
      puts.push(body);
      if (body.defaultMemoryMB < 256) {
        return r.fulfill({ status: 400, json: { error: { code: 'settings.invalid', params: { field: 'defaultMemoryMB' } } } });
      }
      return r.fulfill({ json: body });
    }
    return r.fulfill({ json: settings });
  });
  await page.goto('/admin/settings?tab=environments');

  await expect(page.getByRole('heading', { name: 'Recursos padrão dos ambientes' })).toBeVisible();
  const memory = page.getByRole('spinbutton', { name: 'Memória padrão' });
  const cpus = page.getByRole('spinbutton', { name: 'CPUs padrão' });
  await expect(memory).toHaveValue('2048');
  await expect(cpus).toHaveValue('1');
  await expect(page.getByRole('spinbutton', { name: 'Disco padrão' })).toHaveValue('2048');

  await memory.fill('4096');
  await cpus.fill('2');
  const section = page.locator('section', { has: page.getByRole('heading', { name: 'Recursos padrão dos ambientes' }) });
  await section.getByRole('button', { name: 'Salvar' }).click();
  await expect.poll(() => puts.length).toBe(1);
  expect(puts[0]).toMatchObject({ defaultMemoryMB: 4096, defaultCpus: 2, defaultDiskMB: 2048 });

  await memory.fill('100'); // abaixo do mínimo: o servidor recusa
  await section.getByRole('button', { name: 'Salvar' }).click();
  await expect.poll(() => puts.length).toBe(2);
  await expect(page.getByRole('alert')).toBeVisible();
});
