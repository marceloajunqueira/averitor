import { expect, test } from '@playwright/test';

// A prévia roda sob /w/{slug}/preview/ com a CSP "sandbox" (sem allow-same-origin) que o proxy aplica (cabeçalhos
// conferidos em tests/integration/proxy_preview_test.go). Aqui o navegador de verdade confirma o efeito (FR-022):
// a página não lê a resposta da API, não alcança o armazenamento da SPA e todo pedido dela sai com "Origin: null",
// que a API recusa nas rotas autenticadas (internal/api/crossorigin_test.go). O cookie de sessão é do mesmo site e o
// navegador o envia; por isso a recusa por Origin é parte do isolamento.
const PREVIEW_CSP = 'sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads';

test('dentro da prévia, o app não lê a API do Craftero nem o armazenamento da SPA', async ({ page, context }) => {
  await context.addCookies([{ name: 'craftero_session', value: 'segredo-da-sessao', url: 'http://localhost:4173' }]);
  await page.route('**/api/v1/me', (r) => {
    return r.fulfill({ json: { user: { email: 'maria@acme.com' } }, headers: { 'access-control-allow-origin': '*' } });
  });
  await page.route('**/w/orcamento/preview/', (r) =>
    r.fulfill({
      contentType: 'text/html',
      headers: { 'content-security-policy': PREVIEW_CSP, 'access-control-allow-origin': '*' },
      body: `<html><body><pre id="out">...</pre><script>
        (async () => {
          const out = {};
          try { const r = await fetch('/api/v1/me', { credentials: 'include' }); out.fetch = 'ok:' + r.status; }
          catch (e) { out.fetch = 'blocked'; }
          try { out.storage = String(localStorage.length); } catch (e) { out.storage = 'blocked'; }
          try { out.cookie = document.cookie; } catch (e) { out.cookie = 'blocked'; }
          out.origin = String(window.origin);
          document.getElementById('out').textContent = JSON.stringify(out);
          window.__done = true;
        })();
      </script></body></html>`,
    }),
  );
  // a SPA do Craftero guarda coisas no armazenamento da própria origem
  await page.goto('/');
  await page.evaluate(() => localStorage.setItem('segredo-da-spa', '1'));

  await page.goto('/w/orcamento/preview/');
  await page.waitForFunction(() => (window as unknown as { __done?: boolean }).__done === true);
  const out = JSON.parse((await page.locator('#out').textContent()) ?? '{}');
  expect(out.fetch, 'fetch com credenciais para a API do Craftero').toBe('blocked');
  expect(out.storage, 'armazenamento da SPA').toBe('blocked');
  expect(out.cookie).toBe('blocked');
  expect(out.origin).toBe('null');
});

test('um POST à API feito pela prévia sai com Origin: null', async ({ page, context }) => {
  await context.addCookies([{ name: 'craftero_session', value: 'segredo-da-sessao', url: 'http://localhost:4173' }]);
  let origin: string | undefined;
  await page.route('**/api/v1/apps', (r) => {
    origin = r.request().headers()['origin'];
    return r.fulfill({ json: {}, headers: { 'access-control-allow-origin': '*' } });
  });
  await page.route('**/w/orcamento/preview/', (r) =>
    r.fulfill({
      contentType: 'text/html',
      headers: { 'content-security-policy': PREVIEW_CSP },
      body: `<html><body><script>
        fetch('/api/v1/apps', { method: 'POST', body: '{}', headers: { 'content-type': 'text/plain' } }).catch(() => {}).finally(() => { window.__done = true; });
      </script></body></html>`,
    }),
  );
  await page.goto('/w/orcamento/preview/');
  await page.waitForFunction(() => (window as unknown as { __done?: boolean }).__done === true);
  expect(origin).toBe('null');
});
