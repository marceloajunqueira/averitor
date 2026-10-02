import { describe, expect, it } from 'vitest';
import { registerCatalog, setLocale, t } from '../src/i18n';
import { matchRoute, registerRoute } from '../src/router';
import ptBR from '../src/i18n/pt-BR.json';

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
