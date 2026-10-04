import { expect, test } from '@playwright/test';
// @ts-expect-error módulo .mjs sem tipos
import { lintHardcoded, lintKeys } from '../../web/scripts/i18n-lint.mjs';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { admin, adminRoutes, mockApi, state, user, userRoutes, visibleText } from './support';

const src = fileURLToPath(new URL('../../web/src', import.meta.url));

test('nenhum texto de interface fora do catálogo i18n (análise estática)', () => {
  const catalog = JSON.parse(readFileSync(resolve(src, 'i18n/pt-BR.json'), 'utf8'));
  expect([...lintHardcoded(src), ...lintKeys(src, catalog)]).toEqual([]);
});

// Em tempo de execução, uma chave sem tradução aparece na tela como a própria chave (por exemplo, "apps.title").
const RAW_KEY = /^[a-z][a-z0-9_]*(\.[a-z0-9_]+)+$/;

test('nenhuma chave de tradução crua aparece nas telas', async ({ page }) => {
  await mockApi(page, state(admin));
  for (const route of adminRoutes) {
    await page.goto(route);
    await page.waitForLoadState('networkidle');
    const raw = (await visibleText(page)).filter((t) => RAW_KEY.test(t) && !t.endsWith('.apps.acme.com'));
    expect(raw, `${route}: ${raw.join(', ')}`).toEqual([]);
  }
  await mockApi(page, state(user));
  for (const route of userRoutes) {
    await page.goto(route);
    await page.waitForLoadState('networkidle');
    const raw = (await visibleText(page)).filter((t) => RAW_KEY.test(t) && !t.endsWith('.apps.acme.com'));
    expect(raw, `${route}: ${raw.join(', ')}`).toEqual([]);
  }
});
