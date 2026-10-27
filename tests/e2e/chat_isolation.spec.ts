import { spawn, type ChildProcess } from 'node:child_process';
import { createServer, request } from 'node:http';
import type { AddressInfo } from 'node:net';
import { mkdtempSync, mkdirSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test, type Page } from '@playwright/test';

// Todos os ambientes de um portal vivem na mesma origem, sob /w/{slug}/. O navegador separa o armazenamento por origem,
// então o shim do agente de conversa (internal/proxy/chatshim.js) separa localStorage, sessionStorage e IndexedDB por
// app: a conversa (e qualquer estado da interface) de um ambiente não pode aparecer em outro. A reescrita abaixo repete
// a de internal/proxy/chat.go (rewriteChat), coberta lá pelos testes Go.
const here = dirname(fileURLToPath(import.meta.url));
const shimSrc = readFileSync(join(here, '../../internal/proxy/chatshim.js'), 'utf8');

function rewriteHTML(body: string, prefix: string, appID: string): string {
  const shim = '<script>' + shimSrc.replaceAll('__PREFIX__', prefix).replaceAll('"__APP__"', JSON.stringify(appID)) + '</script>';
  body = body.replace(/(\s(?:src|href))="\/([^/"])/g, `$1="${prefix}/$2`);
  const m = /<head[^>]*>/i.exec(body);
  return m ? body.slice(0, m.index + m[0].length) + shim + body.slice(m.index + m[0].length) : shim + body;
}

interface Upstream {
  slug: string;
  appID: string;
  base: string; // http://127.0.0.1:porta, ou '' para a página falsa
  page?: string;
}

// Faz o papel do proxy do Averitor numa origem própria: /w/{slug}/... vai para o agente do app (ou para a página falsa),
// com o HTML e o CSS reescritos e o resto (SSE inclusive) repassado em fluxo.
async function startProxy(ups: Upstream[]): Promise<{ origin: string; close: () => Promise<void> }> {
  const server = createServer((req, res) => {
    const url = new URL(req.url ?? '/', 'http://x');
    const up = ups.find((u) => url.pathname === '/w/' + u.slug || url.pathname.startsWith('/w/' + u.slug + '/'));
    if (!up) {
      res.writeHead(200, { 'content-type': 'text/html' }).end('<html><body>SPA</body></html>');
      return;
    }
    const prefix = '/w/' + up.slug;
    if (!up.base) {
      res.writeHead(200, { 'content-type': 'text/html' }).end(rewriteHTML(up.page ?? '', prefix, up.appID));
      return;
    }
    const target = new URL(up.base);
    const headers = { ...req.headers, host: target.host, 'accept-encoding': 'identity' };
    const out = request(
      { host: target.hostname, port: target.port, method: req.method, path: (url.pathname.slice(prefix.length) || '/') + url.search, headers },
      (ur) => {
        const ct = String(ur.headers['content-type'] ?? '');
        const h = { ...ur.headers };
        delete h['content-security-policy'];
        if (ur.statusCode !== 200 || !(ct.startsWith('text/html') || ct.startsWith('text/css'))) {
          res.writeHead(ur.statusCode ?? 502, h);
          ur.pipe(res);
          return;
        }
        const chunks: Buffer[] = [];
        ur.on('data', (c: Buffer) => chunks.push(c));
        ur.on('end', () => {
          let body = Buffer.concat(chunks).toString('utf8');
          body = ct.startsWith('text/html')
            ? rewriteHTML(body, prefix, up.appID)
            : body.replace(/url\((['"]?)\/([^/'")])/g, `url($1${prefix}/$2`);
          delete h['content-length'];
          delete h['etag'];
          res.writeHead(200, h).end(body);
        });
      },
    );
    out.on('error', () => res.writeHead(502).end());
    req.pipe(out);
  });
  await new Promise<void>((ok) => server.listen(0, '127.0.0.1', ok));
  const port = (server.address() as AddressInfo).port;
  return {
    origin: `http://127.0.0.1:${port}`,
    close: () => new Promise((ok) => { server.closeAllConnections(); server.close(() => ok()); }),
  };
}

const probe = `<html><head></head><body><pre id="out">...</pre><script>
  (async () => {
    const before = { local: localStorage.getItem('chave'), session: sessionStorage.getItem('chave'), keys: Object.keys(localStorage) };
    const dbs = await new Promise((ok) => {
      const r = indexedDB.open('opencode-drafts', 1);
      r.onupgradeneeded = () => r.result.createObjectStore('documents');
      r.onsuccess = () => {
        const db = r.result;
        const get = db.transaction('documents').objectStore('documents').get('rascunho');
        get.onsuccess = () => { const v = get.result ?? null; db.close(); ok(v); };
      };
    });
    localStorage.setItem('chave', location.pathname);
    sessionStorage.setItem('chave', location.pathname);
    await new Promise((ok) => {
      const r = indexedDB.open('opencode-drafts', 1);
      r.onsuccess = () => {
        const tx = r.result.transaction('documents', 'readwrite');
        tx.objectStore('documents').put(location.pathname, 'rascunho');
        tx.oncomplete = () => { r.result.close(); ok(); };
      };
    });
    document.getElementById('out').textContent = JSON.stringify({ before, draft: dbs, length: localStorage.length });
    window.__done = true;
  })();
</script></body></html>`;

async function readProbe(page: Page, url: string) {
  await page.goto(url);
  await page.waitForFunction(() => (window as unknown as { __done?: boolean }).__done === true);
  return JSON.parse((await page.locator('#out').textContent()) ?? '{}');
}

test('o armazenamento do navegador de um ambiente não aparece em outro', async ({ page, context }) => {
  const proxy = await startProxy([
    { slug: 'vendas', appID: 'app-vendas', base: '', page: probe },
    { slug: 'compras', appID: 'app-compras', base: '', page: probe },
  ]);
  const o = proxy.origin;
  // a SPA do Averitor (mesma origem) também não vê nem perde o que é dela
  await page.goto(o + '/');
  await page.evaluate(() => localStorage.setItem('averitor-spa', '1'));

  // o shim grava o tema (opencode-color-scheme) no espaço do app antes da página rodar
  const a1 = await readProbe(page, o + '/w/vendas/');
  expect(a1.before).toEqual({ local: null, session: null, keys: ['opencode-color-scheme'] });
  expect(a1.draft).toBeNull();

  const b1 = await readProbe(page, o + '/w/compras/');
  expect(b1.before, 'o segundo ambiente começa limpo').toEqual({ local: null, session: null, keys: ['opencode-color-scheme'] });
  expect(b1.draft, 'rascunho (IndexedDB) do primeiro ambiente').toBeNull();

  // a memória de cada ambiente continua lá quando a pessoa volta (outra aba, outro dia)
  const again = await context.newPage();
  const a2 = await readProbe(again, o + '/w/vendas/');
  expect(a2.before.local).toBe('/');
  expect(a2.before.keys.sort()).toEqual(['chave', 'opencode-color-scheme']);
  expect(a2.draft).toBe('/');
  expect(a2.length).toBe(2);

  await page.goto(o + '/');
  expect(await page.evaluate(() => localStorage.getItem('averitor-spa'))).toBe('1');
  await proxy.close();
});

// Com o OpenCode de verdade (OPENCODE_BIN=/caminho/do/opencode, a mesma versão do Dockerfile.opencode): dois agentes,
// cada um com a própria pasta e o próprio estado, atrás do mesmo prefixo que o proxy usa.
test.describe('OpenCode real', () => {
  const bin = process.env.OPENCODE_BIN;
  test.skip(!bin, 'defina OPENCODE_BIN para rodar com o OpenCode de verdade');
  // a tela da sessão do OpenCode é pesada: numa máquina carregada leva dezenas de segundos para desenhar
  test.setTimeout(900_000);

  const procs: ChildProcess[] = [];
  let root = '';
  const ups: Upstream[] = [];

  test.beforeAll(async () => {
    test.setTimeout(120_000); // a primeira subida do OpenCode cria o banco
    root = mkdtempSync(join(tmpdir(), 'oc-iso-'));
    for (const [i, slug] of ['vendas', 'compras'].entries()) {
      const home = join(root, slug);
      const dir = join(home, slug);
      mkdirSync(dir, { recursive: true });
      const port = 14600 + i + Math.floor(Math.random() * 300);
      const p = spawn(bin!, ['web', '--hostname', '127.0.0.1', '--port', String(port)], {
        cwd: dir,
        env: { ...process.env, HOME: home, XDG_DATA_HOME: join(home, '.local/share'), XDG_CONFIG_HOME: join(home, '.config'),
          XDG_STATE_HOME: join(home, '.local/state'), XDG_CACHE_HOME: join(home, '.cache'),
          OPENCODE_DISABLE_AUTOUPDATE: '1', OPENCODE_DISABLE_SHARE: '1', OPENCODE_DISABLE_MODELS_FETCH: '1', OPENCODE_DISABLE_LSP_DOWNLOAD: '1', BROWSER: '/bin/true' },
        stdio: process.env.OPENCODE_LOGS ? 'inherit' : 'ignore',
      });
      procs.push(p);
      const base = `http://127.0.0.1:${port}`;
      for (let t = 0; t < 200; t++) {
        try {
          if ((await fetch(base + '/global/health', { signal: AbortSignal.timeout(2000) })).ok) break;
        } catch {
          /* ainda subindo */
        }
        await new Promise((ok) => setTimeout(ok, 500));
      }
      ups.push({ slug, appID: 'app-' + slug, base });
    }
  });

  test.afterAll(() => {
    procs.forEach((p) => p.kill());
    if (root) rmSync(root, { recursive: true, force: true });
  });

  test('a conversa do primeiro ambiente não aparece no segundo e continua no primeiro', async ({ page, context }) => {
    const [vendas] = ups;
    const created = await (
      await fetch(vendas.base + '/session', { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ title: 'Conversa secreta de vendas' }) })
    ).json();
    expect(created.id).toBeTruthy();
    const proxy = await startProxy(ups);
    const o = proxy.origin;

    await page.goto(o + '/w/vendas/');
    await expect(page.getByText('Conversa secreta de vendas').first()).toBeVisible({ timeout: 240_000 });
    expect(page.url()).toContain(created.id);
    await page.waitForTimeout(1500); // a interface grava projetos e a última sessão no armazenamento

    await page.goto(o + '/w/compras/');
    await expect(page.locator('[data-component="prompt-input"], textarea, [contenteditable="true"]').first()).toBeVisible({ timeout: 240_000 });
    await page.waitForTimeout(3000);
    await expect(page.getByText('Conversa secreta de vendas')).toHaveCount(0);
    expect(page.url()).not.toContain(created.id);
    const leaked = await page.evaluate(() => {
      const out: string[] = [];
      for (let i = 0; i < localStorage.length; i++) out.push(String(localStorage.key(i)) + '=' + localStorage.getItem(String(localStorage.key(i))));
      return out.filter((s) => s.includes('vendas'));
    });
    expect(leaked, 'estado do ambiente vendas visível no ambiente compras').toEqual([]);

    // no dia seguinte, a pessoa volta ao primeiro ambiente e a conversa está lá
    const again = await context.newPage();
    await again.goto(o + '/w/vendas/');
    await expect(again.getByText('Conversa secreta de vendas').first()).toBeVisible({ timeout: 240_000 });
    await context.close();
    await proxy.close();
  });
});
