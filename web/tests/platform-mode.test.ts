import { describe, expect, it } from 'vitest';
import { canOperatePlatform, isAreaAdmin, isSuspended, type Me } from '../src/api/client';

const base: Me = {
  user: { id: 'u1', email: 'a@acme.com', name: 'A', role: 'admin' },
  areas: [],
};

describe('perfil e modo da instalação', () => {
  it('no standalone o admin acumula a operação da plataforma', () => {
    expect(canOperatePlatform({ ...base, mode: 'standalone', platform: true })).toBe(true);
  });

  it('quem não recebeu a capacidade não opera a plataforma, mesmo sendo admin do tenant', () => {
    expect(canOperatePlatform({ ...base, mode: 'multi-tenant', platform: false })).toBe(false);
    expect(canOperatePlatform(base)).toBe(false);
  });

  it('o estado do tenant vira "suspenso" só quando o servidor avisa', () => {
    expect(isSuspended(base)).toBe(false);
    expect(isSuspended({ ...base, tenantState: 'active' })).toBe(false);
    expect(isSuspended({ ...base, tenantState: 'suspended' })).toBe(true);
  });

  it('admin de área continua sendo só quem não é admin e tem áreas administradas', () => {
    expect(isAreaAdmin({ ...base, user: { ...base.user, role: 'user' }, adminAreaIds: ['a1'] })).toBe(true);
    expect(isAreaAdmin(base)).toBe(false);
  });
});
