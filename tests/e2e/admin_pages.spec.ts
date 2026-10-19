import { expect, test } from '@playwright/test';
import { admin, mockApi, state } from './support';

const readyApp = {
  id: 'app1',
  name: 'orcamento',
  areaId: 'a1',
  areaName: 'Financeiro',
  recipeId: 'r1',
  publicUrl: 'https://orcamento.apps.acme.com',
  terminalEnabled: false,
  aiKeyId: 'k1',
  workspaceState: 'stopped',
  lastPublicationStatus: 'success',
  createdAt: '2026-01-01T00:00:00Z',
};

test.describe('Apps', () => {
  test('criar app é um botão de ícone no topo e a linha do app tem ações em ícones', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await mockApi(page, state(admin));
    await page.route('**/api/v1/apps', (r) => r.fulfill({ json: [readyApp] }));
    await page.goto('/admin/apps');
    const create = page.getByRole('button', { name: 'Criar app' });
    await expect(create).toBeVisible();
    const box = await create.boundingBox();
    expect(box!.x).toBeGreaterThan(700); // canto direito
    expect(box!.y).toBeLessThan(160);
    await expect(page.getByText('orcamento', { exact: true })).toBeVisible();
    // as ações principais ficam em ícones; Editar e Excluir ficam no menu de três pontos
    await expect(page.getByRole('button', { name: 'Abrir editor' })).toBeVisible();
    await page.getByRole('button', { name: 'Mais ações' }).click();
    await expect(page.getByRole('menuitem', { name: 'Editar' })).toBeVisible();
    await expect(page.getByRole('menuitem', { name: 'Excluir' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('combobox', { name: 'Filtrar por área' })).toBeVisible();
    await create.click();
    await expect(page).toHaveURL(/\/admin\/apps\/new$/);
  });

  test('o filtro por área esconde apps de outras áreas', async ({ page }) => {
    await mockApi(page, state(admin));
    await page.route('**/api/v1/areas', (r) =>
      r.fulfill({
        json: [
          { id: 'a1', name: 'Financeiro', slug: 'financeiro', members: 1 },
          { id: 'a2', name: 'RH', slug: 'rh', members: 0 },
        ],
      }),
    );
    await page.route('**/api/v1/apps', (r) => r.fulfill({ json: [readyApp] }));
    await page.goto('/admin/apps');
    await expect(page.getByText('1 apps')).toBeVisible();
    await page.getByRole('combobox', { name: 'Filtrar por área' }).selectOption({ label: 'RH' });
    await expect(page.getByText('Nenhum app com esses filtros.')).toBeVisible();
  });

  test('Editar abre o formulário com área, pasta e chave de IA', async ({ page }) => {
    await mockApi(page, state(admin));
    await page.route('**/api/v1/apps', (r) => r.fulfill({ json: [readyApp] }));
    await page.goto('/admin/apps');
    await page.getByRole('button', { name: 'Mais ações' }).click();
    await page.getByRole('menuitem', { name: 'Editar' }).click();
    await expect(page.getByRole('button', { name: 'Salvar' })).toBeVisible();
    await expect(page.getByText('Terminal liberado para a área')).toBeVisible();
  });
});

test('Apps: filtra por ligados e pausados e mostra quem está com o editor aberto', async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) =>
    r.fulfill({
      json: [
        { ...readyApp, workspaceState: 'running', inUseBy: 'João Souza' },
        {
          ...readyApp,
          id: 'app2',
          name: 'relatorio',
          workspaceState: 'stopped',
        },
      ],
    }),
  );
  await page.goto('/admin/apps');
  await expect(page.getByText('Em uso por João Souza')).toBeVisible();
  const filter = page.getByRole('combobox', { name: 'Filtrar por situação' });
  await filter.selectOption({ label: 'Ligados' });
  await expect(page.getByText('2 apps')).toHaveCount(0);
  await expect(page.getByText('1 apps')).toBeVisible();
  await expect(page.getByText('orcamento', { exact: true })).toBeVisible();
  await expect(page.getByText('relatorio', { exact: true })).toHaveCount(0);
  await filter.selectOption({ label: 'Em pausa' });
  await expect(page.getByText('relatorio', { exact: true })).toBeVisible();
  await expect(page.getByText('orcamento', { exact: true })).toHaveCount(0);
  await filter.selectOption({ label: 'Com editor aberto' });
  await expect(page.getByText('orcamento', { exact: true })).toBeVisible();
  await expect(page.getByText('relatorio', { exact: true })).toHaveCount(0);
});

test('Apps: Liberar bloqueio fica na linha, só vale com o editor em uso, e não existe Assumir', async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) =>
    r.fulfill({
      json: [
        { ...readyApp, workspaceState: 'running', inUseBy: 'João Souza' },
        {
          ...readyApp,
          id: 'app2',
          name: 'relatorio',
          workspaceState: 'running',
        },
      ],
    }),
  );
  await page.goto('/admin/apps');
  // Liberar bloqueio fica no menu de três pontos de cada linha: só vale com o editor em uso
  const more = page.getByRole('button', { name: 'Mais ações' });
  await expect(more).toHaveCount(2);
  const item = (app: string) => page.locator(`#more-${app}-menu md-menu-item`, { hasText: 'Liberar bloqueio' });
  await more.nth(1).click();
  await expect(item('app2')).toHaveAttribute('disabled', '');
  await page.keyboard.press('Escape');
  await more.first().click();
  await expect(item('app1')).not.toHaveAttribute('disabled', '');
  const req = page.waitForRequest(
    (r) => r.url().endsWith('/api/v1/apps/app1/workspace/lock/release') && r.method() === 'POST',
  );
  await page.getByRole('menuitem', { name: 'Liberar bloqueio' }).click();
  await req;
  await expect(page.getByRole('button', { name: 'Assumir' })).toHaveCount(0);
  await expect(page.getByRole('menuitem', { name: 'Assumir' })).toHaveCount(0);
});

test('Apps no celular: Liberar bloqueio, Editar, Depurar e Excluir ficam no menu de três pontos', async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) =>
    r.fulfill({
      json: [{ ...readyApp, workspaceState: 'running', inUseBy: 'João Souza' }],
    }),
  );
  await page.goto('/admin/apps');
  await expect(page.getByRole('button', { name: 'Abrir editor' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Editar' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Mais ações' }).click();
  for (const name of ['Liberar bloqueio', 'Editar', 'Depurar', 'Excluir'])
    await expect(page.getByRole('menuitem', { name })).toBeVisible();
  await page.getByRole('menuitem', { name: 'Editar' }).click();
  await expect(page.getByRole('button', { name: 'Salvar' })).toBeVisible();
});

test('Apps: ambiente em andamento mostra uma barra de progresso na linha', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) =>
    r.fulfill({
      json: [
        {
          ...readyApp,
          workspaceState: 'stopped',
          activity: { kind: 'start', queued: true, position: 2 },
        },
      ],
    }),
  );
  await page.goto('/admin/apps');
  await expect(
    page.getByRole('progressbar', { name: 'Na fila para ligar (posição 2)' }),
  ).toBeVisible();
});

test('Apps: selecionar todos e pausar, retomar ou excluir em lote', async ({ page }) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) =>
    r.fulfill({
      json: [
        { ...readyApp, id: 'a1', name: 'um', workspaceState: 'running' },
        { ...readyApp, id: 'a2', name: 'dois', workspaceState: 'stopped' },
        { ...readyApp, id: 'a3', name: 'tres', workspaceState: 'running' },
      ],
    }),
  );
  const calls: string[] = [];
  await page.route('**/api/v1/apps/*/workspace/*', (r) => {
    calls.push(`${r.request().method()} ${new URL(r.request().url()).pathname}`);
    return r.fulfill({ status: 204 });
  });
  await page.route('**/api/v1/apps/a*', (r) => {
    if (r.request().method() !== 'DELETE') return r.fallback();
    calls.push(`DELETE ${new URL(r.request().url()).pathname}`);
    return r.fulfill({ status: 202, json: {} });
  });
  await page.goto('/admin/apps');
  await expect(page.getByRole('button', { name: 'Pausar' })).toHaveCount(0);
  await page.getByRole('checkbox', { name: 'Selecionar todos' }).click();
  await expect(page.getByText('3 selecionados')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Pausar (2)' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Retomar (1)' })).toBeVisible();

  await page.getByRole('button', { name: 'Pausar (2)' }).click();
  await expect.poll(() => calls.filter((c) => c.endsWith('/stop')).length).toBe(2);
  await expect(page.getByText('3 selecionados')).toHaveCount(0); // a seleção é limpa depois da ação

  await page.getByRole('checkbox', { name: 'Selecionar um' }).click();
  await page.getByRole('checkbox', { name: 'Selecionar dois' }).click();
  await page.getByRole('button', { name: 'Retomar (1)' }).click();
  await expect.poll(() => calls.some((c) => c.endsWith('/a2/workspace/start'))).toBe(true);

  await page.getByRole('checkbox', { name: 'Selecionar todos' }).click();
  await page.getByRole('button', { name: 'Excluir (3)' }).click();
  const confirm = page.getByRole('button', { name: 'Excluir app' });
  await expect(confirm).toBeDisabled();
  await page.getByLabel('Digite excluir para confirmar').fill('excluir');
  await confirm.click();
  await expect.poll(() => calls.filter((c) => c.startsWith('DELETE')).length).toBe(3);
});

test.describe('Operação', () => {
  test('mostra três cartões (servidor, ambientes e filas) e os ambientes em cartões compactos', async ({ page }) => {
    await mockApi(page, state(admin));
    await page.goto('/admin/operations');
    await expect(page.getByRole('heading', { name: 'Servidor' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Ambientes', exact: true })).toBeVisible();
    await expect(page.getByText('1/20')).toBeVisible();
    await expect(page.getByText('orcamento')).toBeVisible();
    // memória da máquina (em uso / total); a do processo do Averitor fica numa linha à parte
    await expect(page.getByText('16 / 22 GB')).toBeVisible();
    await expect(page.getByText('Averitor: 90 MB de memória · 0,5% de CPU')).toBeVisible();
    // CPU em %: da máquina e de cada ambiente em relação ao limite dele
    await expect(page.getByText('12,5%')).toBeVisible();
    await expect(page.getByText('10% / 1 CPU')).toBeVisible();
    await expect(page.getByText('40% / 1 CPU')).toBeVisible();
    // memória e disco de cada ambiente: uso / limite da Receita, cada um com a sua barra
    await expect(page.getByText('300 MB / 2048 MB')).toBeVisible();
    await expect(page.getByText('600 MB / 2048 MB')).toBeVisible();
    await expect(page.getByRole('meter', { name: 'Memória' }).first()).toHaveAttribute('aria-valuenow', '15');
    await expect(page.getByRole('meter', { name: 'CPU' }).nth(1)).toHaveAttribute('aria-valuenow', '40');
    // disco do servidor e totais dos ambientes (memória, CPU e disco somados)
    await expect(page.getByText('180 / 500 GB')).toBeVisible();
    await expect(page.getByText('900 MB', { exact: true })).toBeVisible();
    await expect(page.getByText('6,3%', { exact: true })).toBeVisible();
    await expect(page.getByText('60 MB', { exact: true })).toBeVisible();
    const queue = page.getByRole('group', { name: 'Filas' });
    await expect(queue).toContainText('Criação de apps');
    await expect(queue).toContainText('1/2');
  });

  test('ordena os ambientes por memória, disco e CPU', async ({ page }) => {
    await mockApi(page, state(admin));
    await page.goto('/admin/operations');
    const names = page.locator('.ws-title strong');
    await expect(names).toHaveText(['orcamento', 'relatorio']);
    const sort = page.getByRole('combobox', { name: 'Ordenar os ambientes' });
    await sort.selectOption({ label: 'Maior consumo de memória' });
    await expect(names).toHaveText(['relatorio', 'orcamento']);
    await sort.selectOption({ label: 'Maior espaço em disco' });
    await expect(names).toHaveText(['orcamento', 'relatorio']);
    await sort.selectOption({ label: 'Maior uso de CPU' });
    await expect(names).toHaveText(['relatorio', 'orcamento']);
  });
});

test.describe('Auditoria', () => {
  test('o alvo mostra o nome do app e não o id', async ({ page }) => {
    await mockApi(page, state(admin));
    await page.goto('/admin/audit');
    await expect(page.getByRole('cell', { name: 'App: orcamento' })).toBeVisible();
    await expect(page.getByText('app1-aaa')).toHaveCount(0);
  });

  test('é uma tabela ordenável com filtros', async ({ page }) => {
    await mockApi(page, state(admin));
    await page.goto('/admin/audit');
    const rows = page.locator('tbody tr');
    await expect(rows).toHaveCount(3);
    await expect(rows.first()).toContainText('maria@acme.com'); // mais recente primeiro
    await page.getByRole('button', { name: 'Ordenar por Pessoa' }).click();
    await expect(rows.first()).toContainText('ana@acme.com');
    await page.getByRole('combobox', { name: 'Pessoa' }).selectOption('maria@acme.com');
    await expect(rows).toHaveCount(1);
    await expect(page.getByText('1 de 3 registros')).toBeVisible();
    await page.getByRole('button', { name: 'Limpar filtros' }).click();
    await expect(rows).toHaveCount(3);
    await page.getByRole('searchbox', { name: 'Buscar nos registros' }).fill('orcamento');
    await expect(rows).toHaveCount(1);
  });

  test('mostra os envios ao repositório e o resultado das publicações com os selos', async ({
    page,
  }) => {
    await mockApi(page, state(admin));
    let query = '';
    await page.route('**/api/v1/audit**', (r) => {
      query = new URL(r.request().url()).search;
      return r.fulfill({
        json: [
          {
            id: 'e4',
            ts: '2026-01-03T11:00:00Z',
            action: 'repo.push',
            targetType: 'app',
            targetId: 'app1',
            details: {
              branch: 'main',
              sha: 'bbbb2222',
              message: 'ajusta o relatório',
              pusher: 'carlos',
              origin: 'external',
              outsideAveritor: true,
            },
          },
          {
            id: 'e5',
            ts: '2026-01-03T11:02:00Z',
            action: 'publication.finished',
            targetType: 'app',
            targetId: 'app1',
            details: {
              result: 'failed',
              failedStage: 'building',
              publicationId: 'p0',
            },
          },
        ],
      });
    });
    await page.goto('/admin/audit?app=app1');
    await expect.poll(() => query).toContain('app=app1');
    const push = page.locator('tbody tr', { hasText: 'Envio ao repositório' });
    await expect(push).toContainText('ramo main');
    await expect(push).toContainText('bbbb2222');
    await expect(push).toContainText('fora do Averitor');
    await expect(push).toContainText('fora do ambiente de edição');
    const done = page.locator('tbody tr', { hasText: 'Publicação concluída' });
    await expect(done).toContainText('falhou');
    await expect(done.getByRole('link', { name: 'Ver publicação' })).toBeVisible();
  });
});

test('Apps: o erro ao retomar um ambiente aparece no card do app (limite atingido)', async ({
  page,
}) => {
  await mockApi(page, state(admin));
  await page.route('**/api/v1/apps', (r) =>
    r.fulfill({
      json: [
        { ...readyApp, workspaceState: 'stopped' },
        {
          ...readyApp,
          id: 'app2',
          name: 'relatorio',
          workspaceState: 'stopped',
        },
      ],
    }),
  );
  await page.route('**/api/v1/apps/app2/workspace/start', (r) =>
    r.fulfill({
      status: 503,
      json: { error: { code: 'capacity.full' } },
    }),
  );
  await page.goto('/admin/apps');
  await page.getByRole('button', { name: 'Retomar' }).nth(1).click();
  const alert = page.getByRole('alert').filter({ hasText: 'limite de ambientes ligados' });
  await expect(alert).toBeVisible();
  // a mensagem fica dentro do card do app que falhou
  await expect(
    page.locator('.app').filter({ hasText: 'relatorio' }).getByRole('alert'),
  ).toBeVisible();
});

test.describe('Segurança', () => {
  test('mostra estatísticas, linhas finas e o botão Escanear todos', async ({ page }) => {
    let queued = 0;
    await mockApi(page, state(admin));
    await page.route('**/api/v1/security/scan', (r) => {
      queued++;
      return r.fulfill({ status: 202, json: { queued: 3 } });
    });
    await page.goto('/admin/security');
    await expect(page.getByText('Vulnerabilidades detectadas')).toBeVisible();
    await expect(page.getByText('em 1 apps')).toBeVisible();
    await expect(page.getByText('de 3 apps')).toBeVisible();
    await expect(page.getByText('1 em análise agora')).toBeVisible();
    await expect(page.getByText('aws-key', { exact: true })).toBeVisible();
    // linhas finas: o card de cada app não passa de 80px de altura
    const row = page.locator('.app').first();
    expect((await row.boundingBox())!.height).toBeLessThan(80);
    await expect(page.getByRole('progressbar', { name: 'Analisando' })).toBeVisible();

    await page.getByRole('button', { name: 'Ver achados' }).click();
    await expect(page.getByText('Arquivo app.py, linha 12')).toBeVisible();

    await page
      .getByRole('combobox', { name: 'Filtrar por situação' })
      .selectOption({ label: 'Sem alertas' });
    await expect(page.locator('.app')).toHaveCount(1);

    await page.getByRole('button', { name: 'Escanear todos' }).click();
    await expect(page.getByText('3 apps na fila para análise.')).toBeVisible();
    expect(queued).toBe(1);
  });
});
