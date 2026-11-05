import { expect, test } from '@playwright/test';
import { admin, mockApi, sampleBackupListing, sampleBackupOverview, state } from './support';

const drive = {
  id: 'c9',
  kind: 'backup',
  provider: 'gdrive',
  name: 'Drive da empresa',
  config: { folderId: '1AbC_dEf-GhIj' },
  credentialsSet: true,
};

test('Governança tem Backups: lista os apps e abre os backups do app clicado', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.goto('/admin/apps');
  await page.getByRole('link', { name: 'Backups' }).click();
  await expect(page.getByRole('heading', { name: 'Backups dos apps' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'orcamento' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'estoque' })).toBeVisible();
  await expect(page.getByText('Financeiro').first()).toBeVisible();
  // sem destino externo, não há cartão nem coluna do externo
  await expect(page.locator('.stat .label', { hasText: 'No backup externo' })).toHaveCount(0);

  await page.getByRole('button', { name: 'orcamento' }).click();
  await expect(page).toHaveURL(/\/admin\/apps\/app1\/backups$/);
  await expect(page.getByRole('heading', { name: 'Backups de orcamento' })).toBeVisible();
  await expect(page.getByText('Total ocupado')).toBeVisible();
  await expect(page.getByText('Espaço em disco')).toBeVisible();
  await expect(page.locator('tbody tr')).toHaveCount(2);

  // veio da página central: o botão volta para ela
  await page.getByRole('button', { name: 'Voltar aos backups' }).click();
  await expect(page.getByRole('heading', { name: 'Backups dos apps' })).toBeVisible();
});

test('Configurações → Backups: escolher onde guardar com caixas de seleção e escolher a integração', async ({ page }) => {
  await mockApi(page, state(admin));
  const settings = {
    ttlMinutes: 240, windowIdleMinutes: 60, graceMinutes: 5, maxRunning: 20, auditRetentionMonths: 12, metricsRetentionDays: 7,
    appLoginConnectionId: '', appSessionHours: 8, revocationMinutes: 5, publicationLogRetentionDays: 30, publicationLogMaxKB: 256,
    publicationsPerApp: 50, backupRetentionDays: 7, backupHour: 3, language: 'pt-BR', defaultMemoryMB: 2048, defaultCpus: 1, defaultDiskMB: 2048,
    backupStorage: 'local', backupConnectionId: '',
  };
  const puts: Record<string, unknown>[] = [];
  await page.route('**/api/v1/settings', (r) => {
    if (r.request().method() === 'PUT') {
      const body = r.request().postDataJSON() as typeof settings;
      puts.push(body);
      return r.fulfill({ json: body });
    }
    return r.fulfill({ json: settings });
  });
  await page.route('**/api/v1/connections', (r) => r.fulfill({ json: [drive] }));

  await page.goto('/admin/settings?tab=backups');
  const server = page.getByRole('checkbox', { name: /Averitor Padrão/ }).first();
  const external = page.getByRole('checkbox', { name: /Backup externo \(integração\)/ }).first();
  await expect(server).toBeChecked();
  await expect(external).not.toBeChecked();
  // a única caixa marcada não pode ser desmarcada: sempre há um destino
  await expect(server).toBeDisabled();
  await expect(page.getByRole('combobox', { name: 'Integração de backup externo' })).toHaveCount(0);

  await external.check();
  await expect(page.getByRole('combobox', { name: 'Integração de backup externo' })).toBeVisible();
  await server.uncheck(); // só no externo: o arquivo local é apagado depois do envio
  await expect(external).toBeDisabled();
  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect.poll(() => puts.length).toBe(1);
  expect(puts[0]).toMatchObject({ backupStorage: 'external', backupConnectionId: 'c9', backupRetentionDays: 7 });
});

test('sem integração de backup, marcar o backup externo manda cadastrar uma e não deixa salvar', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.goto('/admin/settings?tab=backups');
  await page.getByRole('checkbox', { name: /Backup externo \(integração\)/ }).first().check();
  await expect(page.getByText('Nenhuma integração de backup externo cadastrada')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Salvar' })).toBeDisabled();
  await page.getByRole('button', { name: 'Abrir Integrações' }).click();
  await expect(page).toHaveURL(/\/admin\/integrations$/);
});

test('a página Backups mostra o tamanho no externo e o destino atual, sem seleção', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/backups', (r) =>
    r.fulfill({
      json: {
        ...sampleBackupOverview,
        storage: 'both',
        externalName: 'Drive da empresa',
        externalBytes: 4 * 1024 ** 2,
        apps: sampleBackupOverview.apps.map((a) => ({ ...a, externalBytes: 2 * 1024 ** 2 })),
      },
    }),
  );
  await page.goto('/admin/backups');
  await expect(page.getByText('Destino dos backups: No Averitor Padrão e no backup externo (Drive da empresa).')).toBeVisible();
  await expect(page.locator('md-outlined-select')).toHaveCount(0);
  await expect(page.locator('.stat .label', { hasText: 'No backup externo' })).toBeVisible();
  await expect(page.getByRole('columnheader', { name: 'No externo' })).toBeVisible();
  await page.getByRole('button', { name: 'Alterar em Configurações' }).click();
  await expect(page).toHaveURL(/\/admin\/settings\?tab=backups$/);
  await expect(page.getByRole('tab', { name: 'Backups' })).toHaveAttribute('aria-selected', 'true');
});

test('o backup externo avisa quando a integração não responde', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps/app1/backups', (r) =>
    r.fulfill({ json: { ...sampleBackupListing, storage: 'external', externalName: 'Drive da empresa', externalError: true } }),
  );
  await page.goto('/admin/apps/app1/backups');
  await expect(page.getByRole('alert').filter({ hasText: 'Drive da empresa não respondeu' })).toBeVisible();
});

test('Configurações tem abas; Backups leva ao destino', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.goto('/admin/settings');
  for (const name of ['Geral', 'Ambientes', 'Backups', 'Acesso e publicação', 'Personalização', 'Sistema'])
    await expect(page.getByRole('tab', { name, exact: true })).toBeVisible();
  await expect(page.getByRole('tab', { name: 'Geral' })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('heading', { name: 'Tempos e limites' })).toHaveCount(0);

  await page.getByRole('tab', { name: 'Ambientes' }).click();
  await expect(page.getByRole('heading', { name: 'Tempos e limites' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Backup dos ambientes de edição' })).toHaveCount(0);
  await expect(page).toHaveURL(/tab=environments/);

  // as setas trocam de aba
  await page.getByRole('tab', { name: 'Ambientes' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('tab', { name: 'Backups' })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('heading', { name: 'Backup dos ambientes de edição' })).toBeVisible();
  await expect(page.getByRole('checkbox', { name: /Averitor Padrão/ }).first()).toBeChecked();
  await page.getByRole('button', { name: 'Ver os backups' }).click();
  await expect(page).toHaveURL(/\/admin\/backups$/);
});

test('Integrações: o Drive conecta com o login do Google e leva à autorização depois de salvar', async ({ page }) => {
  await mockApi(page, state(admin));
  const posts: Record<string, unknown>[] = [];
  await page.route('**/api/v1/connections', (r) => {
    if (r.request().method() === 'POST') {
      posts.push(r.request().postDataJSON() as Record<string, unknown>);
      return r.fulfill({ status: 201, json: { ...drive, config: { mode: 'google', clientId: 'x.apps.googleusercontent.com' } } });
    }
    return r.fallback();
  });
  let authorize = '';
  await page.route('**/api/v1/connections/c9/google/authorize', (r) => {
    authorize = r.request().url();
    return r.fulfill({ contentType: 'text/html', body: '<h1>Google</h1>' });
  });
  await page.goto('/admin/integrations');
  await page.getByRole('tab', { name: 'Backup externo' }).click();
  await page.locator('button.tile', { hasText: 'Google Drive' }).click();
  await expect(page.getByLabel('ID do cliente OAuth')).toBeVisible();
  await expect(page.getByText('/api/v1/google-drive/callback')).toBeVisible();
  await expect(page.getByLabel('Credenciais do Google')).toHaveCount(0);
  const login = page.getByRole('button', { name: 'Salvar e entrar com o Google' });
  await expect(login).toBeDisabled();
  await page.getByLabel('ID do cliente OAuth').fill('x.apps.googleusercontent.com');
  await page.getByLabel('Chave secreta do cliente OAuth').fill('segredo');
  await page.getByLabel('Pasta do Drive (opcional)').fill('1AbC_dEf-GhIj');
  await login.click();
  await expect.poll(() => posts.length).toBe(1);
  expect(posts[0]).toMatchObject({
    kind: 'backup',
    provider: 'gdrive',
    name: 'Google Drive',
    config: { mode: 'google', clientId: 'x.apps.googleusercontent.com', folderId: '1AbC_dEf-GhIj' },
    credentials: 'segredo',
  });
  await expect.poll(() => authorize).toContain('/api/v1/connections/c9/google/authorize');
});

test('Integrações: a conexão mostra a conta conectada, e sem login mostra o aviso', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/connections', (r) =>
    r.fulfill({
      json: [
        { ...drive, config: { mode: 'google', clientId: 'x', connected: true, account: 'ana@gmail.com' } },
        { ...drive, id: 'c10', name: 'Drive novo', config: { mode: 'google', clientId: 'x' } },
      ],
    }),
  );
  await page.goto('/admin/integrations?google_drive=connected');
  await expect(page.getByText('Conta Google conectada')).toBeVisible();
  await expect(page.getByText('Conectado: ana@gmail.com')).toBeVisible();
  await expect(page.getByText('Falta entrar com o Google')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Entrar de novo com o Google' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Entrar com o Google', exact: true })).toBeVisible();
});

test('Integrações: o S3 oferece os campos do bucket e envia a conexão do tipo backup', async ({ page }) => {
  await mockApi(page, state(admin));
  const posts: Record<string, unknown>[] = [];
  await page.route('**/api/v1/connections', (r) => {
    if (r.request().method() === 'POST') {
      posts.push(r.request().postDataJSON() as Record<string, unknown>);
      return r.fulfill({ status: 201, json: { ...drive, id: 'c11', provider: 's3', name: 'S3 compatível', config: { bucket: 'meu-bucket' } } });
    }
    return r.fallback();
  });
  await page.goto('/admin/integrations');
  await page.getByRole('tab', { name: 'Backup externo' }).click();
  await page.locator('button.tile', { hasText: 'S3 compatível' }).click();
  const save = page.getByRole('button', { name: 'Salvar' });
  await expect(save).toBeDisabled();
  await page.getByLabel('Endereço do serviço (endpoint)').fill('https://s3.us-west-004.backblazeb2.com');
  await page.getByLabel('Bucket', { exact: true }).fill('meu-bucket');
  await page.getByLabel('Pasta dentro do bucket (opcional)').fill('averitor');
  await page.getByLabel('ID da chave de acesso').fill('K0041234');
  await page.getByLabel('Chave secreta de acesso').fill('segredo');
  await expect(save).toBeEnabled();
  await save.click();
  await expect.poll(() => posts.length).toBe(1);
  expect(posts[0]).toMatchObject({
    kind: 'backup',
    provider: 's3',
    config: { endpoint: 'https://s3.us-west-004.backblazeb2.com', bucket: 'meu-bucket', prefix: 'averitor', accessKeyId: 'K0041234' },
    credentials: 'segredo',
  });
});

test('Integrações: o JSON de conta de serviço continua disponível', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.goto('/admin/integrations');
  await page.getByRole('tab', { name: 'Backup externo' }).click();
  await page.locator('button.tile', { hasText: 'Google Drive' }).click();
  await page.getByRole('combobox', { name: 'Como conectar' }).click();
  await page.getByRole('option', { name: /Colar as credenciais em JSON/ }).click();
  await expect(page.getByLabel('Credenciais do Google')).toBeVisible();
  await expect(page.getByLabel('ID do cliente OAuth')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Salvar e entrar com o Google' })).toHaveCount(0);
});

test('Backups: o botão de backup de tudo pede confirmação e dispara o backup geral', async ({ page }) => {
  await mockApi(page, state(admin));
  const posts: string[] = [];
  await page.route('**/api/v1/backups', (r) => {
    if (r.request().method() === 'POST') {
      posts.push(r.request().url());
      return r.fulfill({ status: 202, json: { started: 2, skipped: 0 } });
    }
    return r.fallback();
  });
  await page.goto('/admin/backups');
  page.once('dialog', (d) => void d.dismiss());
  await page.getByRole('button', { name: 'Fazer backup de tudo agora' }).click();
  expect(posts).toHaveLength(0);

  page.once('dialog', (d) => void d.accept());
  await page.getByRole('button', { name: 'Fazer backup de tudo agora' }).click();
  await expect.poll(() => posts.length).toBe(1);
  await expect(page.getByText('Backup iniciado em 2 apps')).toBeVisible();
});

test('a página do app mostra o andamento do envio e o motivo da última falha', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps/app1/backups', (r) =>
    r.fulfill({
      json: { ...sampleBackupListing, storage: 'external', externalName: 'Drive da empresa', busy: 'backup', step: 'upload', done: 5 * 1024 ** 2, total: 20 * 1024 ** 2 },
    }),
  );
  await page.goto('/admin/apps/app1/backups');
  await expect(page.getByText('Enviando ao Drive da empresa… 5 MB de 20 MB (25%)')).toBeVisible();

  await page.unroute('**/api/v1/apps/app1/backups');
  await page.route('**/api/v1/apps/app1/backups', (r) =>
    r.fulfill({
      json: { ...sampleBackupListing, storage: 'external', externalName: 'Drive da empresa', lastError: 'envio ao destino externo: cota', lastErrorAt: '2026-10-20T03:00:00Z' },
    }),
  );
  await page.reload();
  await expect(page.getByRole('alert').filter({ hasText: 'A última operação falhou' })).toContainText('cota');
});
