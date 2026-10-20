import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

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
  await import('../src/pages/AIUsagePage');
});

afterEach(() => {
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

const row = (over: Record<string, unknown>) => ({
  key: 'k',
  label: 'orcamento',
  calls: 3,
  errors: 1,
  tokensIn: 1500,
  tokensOut: 400,
  tokensCached: 0,
  costMicros: 12345,
  estimatedCalls: 0,
  avgLatencyMs: 420,
  peakConcurrent: 4,
  ...over,
});

function stub(body: unknown) {
  const urls: string[] = [];
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      urls.push(String(url));
      return new Response(JSON.stringify(body), { status: 200 });
    }),
  );
  return urls;
}

describe('consumo de IA', () => {
  it('mostra o consumo por app, o total e as últimas falhas com o motivo', async () => {
    const urls = stub({
      enabled: true,
      report: {
        groupBy: 'app',
        rows: [row({}), row({ key: 'b', label: 'estoque', errors: 0, costMicros: 500, estimatedCalls: 2 })],
        total: row({ label: 'total', calls: 6, errors: 1, costMicros: 12845, estimatedCalls: 2 }),
        failures: [
          { at: '2026-10-20T10:00:00Z', app: 'orcamento', user: 'Maria', model: 'gpt-x', path: '/v1/chat/completions', status: 429, latencyMs: 50, error: 'Rate limit reached for tokens per minute', requestBytes: 92160, maxTokens: 8192, messages: 14, tools: 6, concurrent: 3, limits: 'retry-after=11; x-ratelimit-remaining-tokens=0' },
          { at: '2026-10-20T09:00:00Z', app: 'estoque', model: 'gpt-x', path: '/v1/chat/completions', status: 0, latencyMs: 0, error: 'dial tcp: recusado', requestBytes: 0, maxTokens: 0, messages: 0, tools: 0, concurrent: 0 },
        ],
      },
    });
    const el = document.createElement('ai-usage-page');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('estoque'));
    const text = el.shadowRoot!.textContent!;
    expect(text).toContain('orcamento');
    expect(text).toContain('Rate limit reached');
    expect(text).toContain('Maria');
    expect(text).toContain('sem resposta');
    // o que explica um 429: o pedido, as simultâneas e os cabeçalhos de limite do provedor
    expect(text).toContain('90 KB');
    expect(text).toContain('14 mensagens');
    expect(text).toContain('6 ferramentas');
    expect(text).toContain('máx. 8.192 tokens de saída');
    expect(text).toContain('retry-after=11');
    expect(text).toContain('x-ratelimit-remaining-tokens=0');
    expect(text).not.toContain('desligado');
    expect(urls[0]).toMatch(/^\/api\/v1\/ai\/usage\?groupBy=app&from=\d{4}-\d{2}-\d{2}&to=\d{4}-\d{2}-\d{2}$/);
    // o botão de exportar leva o mesmo filtro
    const exp = el.shadowRoot!.querySelector('md-outlined-button')!;
    expect(exp.getAttribute('href')).toContain('/api/v1/ai/usage/export?groupBy=app');
  });

  it('com o proxy desligado explica como ligar e mostra o vazio', async () => {
    stub({ enabled: false, report: { groupBy: 'app', rows: [], total: row({ calls: 0, errors: 0, costMicros: 0 }), failures: [] } });
    const el = document.createElement('ai-usage-page');
    document.body.append(el);
    await vi.waitFor(() => expect(el.shadowRoot?.textContent).toContain('AI_PROXY=1'));
    expect(el.shadowRoot!.textContent).toContain('Nenhuma chamada de IA neste período.');
    expect(el.shadowRoot!.textContent).toContain('Nenhuma falha neste período.');
  });

  it('trocar o agrupamento consulta de novo com o novo filtro', async () => {
    const urls = stub({ enabled: true, report: { groupBy: 'user', rows: [], total: row({}), failures: [] } });
    const el = document.createElement('ai-usage-page');
    document.body.append(el);
    await vi.waitFor(() => expect(urls.length).toBe(1));
    const select = el.shadowRoot!.querySelector('select')!;
    select.value = 'user';
    select.dispatchEvent(new Event('change'));
    await vi.waitFor(() => expect(urls.length).toBe(2));
    expect(urls[1]).toContain('groupBy=user');
  });
});
