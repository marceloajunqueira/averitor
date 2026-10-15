import { describe, expect, it } from 'vitest';
import { detectLocale, registerCatalog, setLocale, t } from '../src/i18n';
import { matchRoute, registerRoute } from '../src/router';
import ptBR from '../src/i18n/pt-BR.json';
import enUS from '../src/i18n/en-US.json';

describe('catálogos', () => {
  it('pt-BR e en-US têm as mesmas chaves e os mesmos parâmetros', () => {
    const pt = ptBR as Record<string, string>;
    const en = enUS as Record<string, string>;
    expect(Object.keys(en).filter((k) => !(k in pt))).toEqual([]);
    expect(Object.keys(pt).filter((k) => !(k in en))).toEqual([]);
    const params = (s: string) => (s.match(/\{\w+\}/g) ?? []).sort();
    for (const k of Object.keys(pt)) expect(params(en[k]!), k).toEqual(params(pt[k]!));
  });

  it('chave ausente no idioma atual cai para pt-BR', () => {
    registerCatalog('xx-YY', { 'nav.logout': 'Sign out' });
    expect(setLocale('xx-YY')).toBe('xx-YY');
    expect(t('nav.logout')).toBe('Sign out');
    expect(t('nav.home')).toBe('Início');
    setLocale('pt-BR');
  });
});

describe('i18n', () => {
  it('traduz com parâmetros e cai na chave quando falta', () => {
    setLocale('pt-BR');
    expect(t('home.welcome', { name: 'Maria' })).toBe('Olá, Maria');
    expect(t('chave.inexistente')).toBe('chave.inexistente');
  });

  it('usa pt-BR quando o idioma pedido não tem a chave', () => {
    registerCatalog('en', { 'nav.logout': 'Sign out' });
    expect(setLocale('en-US')).toBe('en');
    expect(t('nav.logout')).toBe('Sign out');
    expect(t('nav.home')).toBe('Início');
    setLocale('pt-BR');
  });

  it('o idioma inicial é o do navegador, ou inglês quando não há catálogo', () => {
    registerCatalog('en-US', enUS as Record<string, string>);
    expect(detectLocale(['pt-PT', 'en-US'])).toBe('pt-BR');
    expect(detectLocale(['en-GB'])).toMatch(/^en/);
    expect(detectLocale(['fr-FR', 'de'])).toBe('en-US');
    expect(detectLocale([])).toBe('en-US');
  });

  it('todo código de erro da API tem mensagem', () => {
    for (const code of [
      'unauthorized',
      'forbidden',
      'not_found',
      'bad_request',
      'internal',
      'network',
    ]) {
      expect(ptBR).toHaveProperty(`error.${code}`);
    }
  });
});

describe('router', () => {
  it('casa padrões com parâmetros', () => {
    registerRoute({ pattern: '/apps/:id', tag: 'x-app' });
    expect(matchRoute('/apps/abc%20d')?.params).toEqual({ id: 'abc d' });
    expect(matchRoute('/nada')).toBeUndefined();
  });
});
