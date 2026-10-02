import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';
// @ts-expect-error módulo .mjs sem tipos
import { htmlTemplates, lintHardcoded, lintKeys } from '../scripts/i18n-lint.mjs';

const src = resolve(process.cwd(), 'src');

describe('i18n', () => {
  it('nenhum texto de interface fora do catálogo', () => {
    expect(lintHardcoded(src)).toEqual([]);
  });

  it('toda chave usada existe no catálogo pt-BR', () => {
    const catalog = JSON.parse(readFileSync(`${src}/i18n/pt-BR.json`, 'utf8'));
    expect(lintKeys(src, catalog)).toEqual([]);
  });

  it('o lint detecta texto fixo em templates e atributos', () => {
    const bad =
      'render() { return html`<p class="x">Olá mundo</p><button aria-label="Fechar">${t("x")}</button>`; }';
    const parts = htmlTemplates(bad)
      .map((p: { text: string }) => p.text)
      .join('');
    expect(parts).toContain('Olá mundo');
    expect(/aria-label="Fechar"/.test(parts)).toBe(true);
  });

  it('o catálogo não tem valores vazios', () => {
    const catalog = JSON.parse(readFileSync(`${src}/i18n/pt-BR.json`, 'utf8')) as Record<
      string,
      string
    >;
    for (const [k, v] of Object.entries(catalog)) expect(v.trim(), k).not.toBe('');
  });
});

describe('códigos de erro da API', () => {
  it('todo código do servidor tem mensagem traduzida', () => {
    const go = readFileSync(resolve(process.cwd(), '../internal/api/apierr/apierr.go'), 'utf8');
    const codes = [...go.matchAll(/=\s*"([a-z_]+(?:\.[a-z_]+)*)"/g)].map((m) => m[1]!);
    const extra = [
      'workspace.disk_limit',
      'workspace.not_ready',
      'workspace.not_running',
      'workspace.not_open',
      'workspace.unreachable',
      'workspace.terminal_disabled',
      'app.delete_not_confirmed',
      'app.folder_not_in_area',
      'branding.invalid',
      'branding.invalid_logo',
    ];
    const catalog = JSON.parse(readFileSync(`${src}/i18n/pt-BR.json`, 'utf8')) as Record<
      string,
      string
    >;
    const missing = [...codes, ...extra].filter((c) => !(`error.${c}` in catalog));
    expect(missing).toEqual([]);
  });
});
