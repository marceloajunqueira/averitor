import { expect, test, type Page } from '@playwright/test';

const admin = {
  user: { id: 'u0', email: 'admin@acme.com', name: 'Ana Admin', role: 'admin' },
  areas: [{ id: 'a1', name: 'Financeiro', slug: 'financeiro' }],
};

const settings = {
  ttlMinutes: 240, windowIdleMinutes: 60, graceMinutes: 5, maxRunning: 20, auditRetentionMonths: 12, metricsRetentionDays: 7,
  appLoginConnectionId: '', appSessionHours: 8, revocationMinutes: 5, publicationLogRetentionDays: 30, publicationLogMaxKB: 256, publicationsPerApp: 50,
};

/**
 * Servidor falso. O idioma do sistema (Configurações) é só o padrão de quem ainda não escolheu o próprio; o idioma
 * de cada pessoa fica no perfil (PUT /api/v1/me/language) e vale para a interface e para o editor.
 */
async function mockApi(page: Page, audit: { from: string; to: string }[]) {
  let systemLanguage = 'pt-BR';
  let own: string | null = null;
  await page.route('**/api/v1/**', (r) => r.fulfill({ json: [] }));
  await page.route('**/api/v1/me', (r) =>
    r.fulfill({ json: { ...admin, language: own ?? systemLanguage, languageSet: own !== null } }),
  );
  await page.route('**/api/v1/me/language', (r) => {
    own = (r.request().postDataJSON() as { language: string }).language;
    return r.fulfill({ status: 204 });
  });
  await page.route('**/api/v1/branding', (r) => r.fulfill({ json: { primaryColor: '#7fd6c9', logoUrl: '' } }));
  await page.route('**/api/v1/gateway/status', (r) => r.fulfill({ json: { enabled: false } }));
  await page.route('**/api/v1/settings', async (r) => {
    if (r.request().method() === 'PUT') {
      const body = r.request().postDataJSON() as { language: string };
      if (body.language !== systemLanguage) audit.push({ from: systemLanguage, to: body.language });
      systemLanguage = body.language;
    }
    return r.fulfill({ json: { ...settings, language: systemLanguage } });
  });
}

test('o idioma do sistema é só o padrão; cada pessoa troca o seu no menu lateral', async ({ page }) => {
  const audit: { from: string; to: string }[] = [];
  await mockApi(page, audit);
  await page.goto('/admin/settings');
  await expect(page.getByRole('heading', { name: 'Configurações' })).toBeVisible();

  // trocar o padrão grava e audita, mas não muda a tela de quem já tem o próprio idioma
  await page.getByRole('combobox', { name: 'Idioma', exact: true }).click();
  await page.getByRole('option', { name: 'English (US)' }).click();
  await page.getByRole('button', { name: 'Salvar' }).first().click();
  await expect.poll(() => audit.length).toBe(1);
  await expect(page.getByRole('heading', { name: 'Configurações' })).toBeVisible();

  // o seletor do menu lateral troca a interface desta pessoa
  await page.getByLabel('Idioma do sistema').selectOption('en-US');
  await expect(page.getByRole('heading', { name: 'Settings' })).toBeVisible();
  await expect(page.getByRole('tab', { name: 'Workspaces' })).toBeVisible();

  await page.getByRole('combobox', { name: 'Language', exact: true }).click();
  await page.getByRole('option', { name: 'Português (Brasil)' }).click();
  await page.getByRole('button', { name: 'Save' }).first().click();
  await expect.poll(() => audit.length).toBe(2);

  expect(audit).toEqual([
    { from: 'pt-BR', to: 'en-US' },
    { from: 'en-US', to: 'pt-BR' },
  ]);
});

test('o editor abre com o idioma escolhido no menu lateral', async ({ page }) => {
  await mockApi(page, []);
  await page.route('**/api/v1/my/apps/app1/open', (r) => r.fulfill({ json: { url: '/w/orcamento/', windowId: 'w1', started: false } }));
  await page.route('**/api/v1/my/apps/app1/status', (r) => r.fulfill({ json: { state: 'running' } }));
  await page.route('**/w/orcamento/_ready', (r) => r.fulfill({ json: { ready: true } }));
  await page.route('**/w/orcamento/_heartbeat', (r) => r.fulfill({ json: { open: true } }));
  await page.route('**/w/orcamento/_close', (r) => r.fulfill({ status: 204 }));
  let editorUrl = '';
  await page.route(/\/w\/orcamento\/(\?.*)?$/, (r) => {
    editorUrl = r.request().url();
    return r.fulfill({ contentType: 'text/html', body: '<html><body><h1>code-server</h1></body></html>' });
  });

  await page.goto('/admin/settings');
  await page.getByLabel('Idioma do sistema').selectOption('en-US');
  await expect(page.getByRole('heading', { name: 'Settings' })).toBeVisible();

  await page.goto('/open/app1'); // recarrega: o idioma vem do perfil
  await expect(page.frameLocator('iframe[title="Editor"]').getByRole('heading', { name: 'code-server' })).toBeVisible({ timeout: 15_000 });
  expect(editorUrl).toContain('lang=en');
});
