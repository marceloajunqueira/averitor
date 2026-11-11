import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import type { ChatBar } from '../src/components/ChatBar';
import type { PreviewPage } from '../src/pages/PreviewPage';
import { setLocale } from '../src/i18n';

// o jsdom não implementa ElementInternals por inteiro, que os botões e campos Material usam
let ChatBarRef: typeof import('../src/components/ChatBar').ChatBar;
beforeAll(async () => {
  HTMLElement.prototype.attachInternals = function () {
    return {
      setFormValue() {},
      setValidity() {},
      checkValidity: () => true,
      reportValidity: () => true,
      form: null,
      labels: [],
      states: new Set<string>(),
    } as unknown as ElementInternals;
  };
  setLocale('pt-BR');
  ChatBarRef = (await import('../src/components/ChatBar')).ChatBar;
  ChatBarRef.pollMs = 50;
  await import('../src/components/ChatBar');
  await import('../src/pages/PreviewPage');
});

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

type Route = { status?: number; body: unknown };

function mockFetch(routes: Record<string, Route | (() => Route)>) {
  const calls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      const key = `${init?.method ?? 'GET'} ${String(url).split('?')[0]}`;
      calls.push(key);
      const r = routes[key];
      const route = typeof r === 'function' ? r() : r;
      if (!route) return new Response('{"error":{"code":"not_found"}}', { status: 404 });
      return new Response(JSON.stringify(route.body), { status: route.status ?? 200 });
    }),
  );
  return calls;
}

const base = '/api/v1/my/apps/app1';
const changes = {
  files: [
    { path: 'app.py', status: 'modified' },
    { path: 'novo.py', status: 'added' },
  ],
  count: 2,
  ahead: 0,
  notice: '',
};

async function mountBar(): Promise<ChatBar> {
  const el = document.createElement('chat-bar') as ChatBar;
  el.appId = 'app1';
  document.body.append(el);
  await el.updateComplete;
  return el;
}

const text = (el: Element) => el.shadowRoot?.textContent?.replace(/\s+/g, ' ') ?? '';
const click = async (el: Element, label: string) => {
  const btn = [
    ...(el.shadowRoot?.querySelectorAll('md-text-button,md-filled-button,md-outlined-button') ??
      []),
  ].find((b) => b.textContent?.trim() === label) as HTMLElement | undefined;
  expect(btn, `botão ${label}`).toBeTruthy();
  btn!.click();
};

describe('barra do agente de conversa', () => {
  it('mostra as duas ações e o estado da publicação', async () => {
    mockFetch({
      [`GET ${base}/changes`]: { body: { ...changes, files: [], count: 0 } },
      [`GET ${base}/publication`]: { body: { state: 'live' } },
    });
    const el = await mountBar();
    await vi.waitFor(() => expect(text(el)).toContain('Publicação: no ar'));
    expect(text(el)).toContain('Pré-visualizar');
    expect(text(el)).toContain('Publicar alterações');
  });

  it('mostra o balão de consumo (memória e disco) antes do Pré-visualizar', async () => {
    mockFetch({
      [`GET ${base}/changes`]: { body: { ...changes, files: [], count: 0 } },
      [`GET ${base}/usage`]: {
        body: { state: 'running', memBytes: 512 * 1024 ** 2, memLimitBytes: 2048 * 1024 ** 2, diskBytes: 100 * 1024 ** 2, diskLimitBytes: 1024 * 1024 ** 2 },
      },
    });
    const el = await mountBar();
    await vi.waitFor(() => expect(el.shadowRoot!.querySelector('.usage')).toBeTruthy());
    const t = el.shadowRoot!.textContent!.replace(/\s+/g, ' ');
    expect(t).toContain('512 MB / 2048 MB');
    expect(t).toContain('100 MB / 1024 MB');
    expect(t.indexOf('512 MB')).toBeLessThan(t.indexOf('Pré-visualizar'));
    const bars = [...el.shadowRoot!.querySelectorAll('.usage [role=meter]')].map((b) => b.getAttribute('aria-valuenow'));
    expect(bars).toEqual(['25', '10']);
  });

  it('ambiente desligado mostra só o disco medido, sem memória atual', async () => {
    mockFetch({
      [`GET ${base}/changes`]: { body: { ...changes, files: [], count: 0 } },
      [`GET ${base}/usage`]: {
        body: { state: 'stopped', memBytes: 0, memLimitBytes: 2048 * 1024 ** 2, diskBytes: 100 * 1024 ** 2, diskLimitBytes: 1024 * 1024 ** 2 },
      },
    });
    const el = await mountBar();
    await vi.waitFor(() => expect(el.shadowRoot!.querySelector('.usage')).toBeTruthy());
    const u = el.shadowRoot!.querySelector('.usage')!.textContent!.replace(/\s+/g, ' ');
    expect(u).toContain('— / 2048 MB');
    expect(u).toContain('100 MB / 1024 MB');
  });

  it('sem leitura de consumo a barra segue sem o balão', async () => {
    mockFetch({ [`GET ${base}/changes`]: { body: { ...changes, files: [], count: 0 } } });
    const el = await mountBar();
    await new Promise((r) => setTimeout(r, 30));
    expect(el.shadowRoot!.querySelector('.usage')).toBeNull();
    expect(text(el)).toContain('Pré-visualizar');
  });

  it('avisa quando a conversa anterior não pôde ser recuperada', async () => {
    mockFetch({ [`GET ${base}/changes`]: { body: { ...changes, notice: 'state_reset' } } });
    const el = await mountBar();
    await vi.waitFor(() =>
      expect(text(el)).toContain('A conversa anterior não pôde ser recuperada'),
    );
    await click(el, 'Entendi');
    await vi.waitFor(() => expect(text(el)).not.toContain('A conversa anterior'));
  });

  it('mostra o resumo, salva e acompanha a publicação', async () => {
    let saved = false;
    const calls = mockFetch({
      [`GET ${base}/changes`]: { body: changes },
      [`POST ${base}/save`]: () => {
        saved = true;
        return { body: { result: 'pushed', commit: 'abc1234' } };
      },
      [`GET ${base}/publication`]: () => ({
        body: saved ? { state: 'building', id: 'p2' } : { state: 'live', id: 'p1' },
      }),
    });
    const el = await mountBar();
    await click(el, 'Publicar alterações');
    await vi.waitFor(() => expect(text(el)).toContain('Arquivos alterados (2)'));
    expect(text(el)).toContain('app.py');
    expect(text(el)).toContain('novo');
    await click(el, 'Publicar');
    await vi.waitFor(() => expect(text(el)).toContain('Trabalho salvo no repositório'));
    expect(calls).toContain(`POST ${base}/save`);
    await vi.waitFor(() => expect(text(el)).toContain('Publicação: publicando'));
  });

  it('não mostra a publicação anterior como resultado do envio', async () => {
    let latest = { state: 'live', id: 'p1' };
    let saved = false;
    mockFetch({
      [`GET ${base}/changes`]: { body: changes },
      [`POST ${base}/save`]: () => {
        saved = true;
        return { body: { result: 'pushed', commit: 'abc1234' } };
      },
      [`GET ${base}/publication`]: () => ({ body: latest }),
    });
    const el = await mountBar();
    await vi.waitFor(() => expect(text(el)).toContain('Publicação: no ar'));
    await click(el, 'Publicar alterações');
    await vi.waitFor(() => expect(text(el)).toContain('Arquivos alterados (2)'));
    await click(el, 'Publicar');
    await vi.waitFor(() => expect(saved).toBe(true));
    await vi.waitFor(() => expect(text(el)).toContain('Publicação: na fila'));
    await new Promise((r) => setTimeout(r, 200)); // várias consultas ainda devolvem a p1, no ar
    expect(text(el)).toContain('Publicação: na fila');
    expect(text(el)).not.toContain('Publicação: no ar');
    latest = { state: 'building', id: 'p2' };
    await vi.waitFor(() => expect(text(el)).toContain('Publicação: publicando'));
    latest = { state: 'live', id: 'p2' };
    await vi.waitFor(() => expect(text(el)).toContain('Publicação: no ar'));
  });

  it('avisa quando a publicação do envio não começa', async () => {
    ChatBarRef.startMaxMs = 100;
    try {
      mockFetch({
        [`GET ${base}/changes`]: { body: changes },
        [`POST ${base}/save`]: { body: { result: 'pushed', commit: 'abc1234' } },
        [`GET ${base}/publication`]: { body: { state: 'live', id: 'p1' } },
      });
      const el = await mountBar();
      await click(el, 'Publicar alterações');
      await vi.waitFor(() => expect(text(el)).toContain('Arquivos alterados (2)'));
      await click(el, 'Publicar');
      await vi.waitFor(() => expect(text(el)).toContain('Publicação: não começou'));
      const chip = el.shadowRoot?.querySelector('.chip') as HTMLElement;
      expect(chip.title).toContain('webhook');
    } finally {
      ChatBarRef.startMaxMs = 2 * 60 * 1000;
    }
  });

  it('resume os commits e deixa a lista de arquivos fechada', async () => {
    const subjects = [
      'Cria o relatório',
      'Adiciona o filtro',
      'Corrige o total',
      'Ajusta o layout',
      'Troca o ícone',
      'Remove o log',
      'Atualiza o texto',
    ];
    mockFetch({
      [`GET ${base}/changes`]: {
        body: { ...changes, ahead: 7, commits: subjects, loose: true },
      },
    });
    const el = await mountBar();
    await click(el, 'Publicar alterações');
    await vi.waitFor(() => expect(text(el)).toContain('Commits incluídos: 8'));
    expect(text(el)).toContain('Alterações ainda sem commit');
    expect(text(el)).toContain('Cria o relatório');
    expect(text(el)).toContain('Troca o ícone');
    expect(text(el)).not.toContain('Remove o log');
    expect(text(el)).toContain('… e mais 2');
    const details = el.shadowRoot?.querySelector('details') as HTMLDetailsElement;
    expect(details.open).toBe(false);
    expect(details.querySelector('summary')?.textContent).toContain('Arquivos alterados (2)');
  });

  it('sem commits da IA mostra só o commit das alterações soltas', async () => {
    mockFetch({ [`GET ${base}/changes`]: { body: { ...changes, commits: [], loose: true } } });
    const el = await mountBar();
    await click(el, 'Publicar alterações');
    await vi.waitFor(() => expect(text(el)).toContain('Commits incluídos: 1'));
    expect(text(el)).not.toContain('… e mais');
  });

  it('sem mudanças não pede confirmação', async () => {
    const calls = mockFetch({
      [`GET ${base}/changes`]: { body: { ...changes, files: [], count: 0 } },
    });
    const el = await mountBar();
    await click(el, 'Publicar alterações');
    await vi.waitFor(() => expect(text(el)).toContain('Não há nada novo para salvar'));
    expect(calls).not.toContain(`POST ${base}/save`);
  });

  it('no conflito oferece copiar o pedido para a IA', async () => {
    const writeText = vi.fn(async () => undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    mockFetch({
      [`GET ${base}/changes`]: { body: changes },
      [`POST ${base}/save`]: { status: 409, body: { error: { code: 'repo.conflict' } } },
    });
    const el = await mountBar();
    await click(el, 'Publicar alterações');
    await vi.waitFor(() => expect(text(el)).toContain('Arquivos alterados'));
    await click(el, 'Publicar');
    await vi.waitFor(() => expect(text(el)).toContain('O repositório mudou por outro caminho'));
    await click(el, 'Copiar pedido para a IA');
    expect(writeText).toHaveBeenCalledWith(expect.stringContaining('origin/main'));
  });
});

describe('página da prévia', () => {
  const mount = async (): Promise<PreviewPage> => {
    const el = document.createElement('preview-page') as PreviewPage;
    el.params = { id: 'app1' };
    document.body.append(el);
    await el.updateComplete;
    return el;
  };

  it('Receita sem comando de início explica o que fazer', async () => {
    mockFetch({ [`POST ${base}/preview`]: { body: { state: 'unconfigured' } } });
    const el = await mount();
    await vi.waitFor(() => expect(text(el)).toContain('Não encontrei um app rodando'));
  });

  it('app que escuta só em localhost explica o que pedir à IA', async () => {
    mockFetch({ [`POST ${base}/preview`]: { body: { state: 'local_only' } } });
    const el = await mount();
    await vi.waitFor(() => expect(text(el)).toContain('só aceita conexões de dentro do ambiente'));
  });

  it('falha ao abrir oferece tentar de novo', async () => {
    mockFetch({ [`POST ${base}/preview`]: { body: { state: 'failed' } } });
    const el = await mount();
    await vi.waitFor(() => expect(text(el)).toContain('O app não abriu a tempo'));
    expect(text(el)).toContain('Tentar de novo');
  });

  it('ambiente fechado manda abrir o editor antes', async () => {
    mockFetch({
      [`POST ${base}/preview`]: { status: 503, body: { error: { code: 'workspace.not_running' } } },
    });
    const el = await mount();
    await vi.waitFor(() => expect(text(el)).toContain('Abra o ambiente pelo editor'));
  });
});
