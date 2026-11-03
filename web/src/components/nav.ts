import type { IconName } from './icons';

export interface NavItem {
  href: string;
  /** Chave i18n do rótulo. */
  label: string;
  icon: IconName;
  /** Só quem opera a plataforma vê (no standalone, o admin da instalação). */
  platformOnly?: boolean;
}

export interface NavSection {
  /** Chave i18n do título da seção (vazio = itens soltos, sem cabeçalho). */
  title: string;
  items: NavItem[];
}

/** Menu lateral do admin: Operação, Backups, Segurança e Auditoria ficam agrupadas em Governança. */
export const NAV: NavSection[] = [
  {
    title: '',
    items: [
      { href: '/admin/apps', label: 'nav.apps', icon: 'apps' },
      { href: '/admin/people', label: 'nav.people', icon: 'person' },
      { href: '/admin/areas', label: 'nav.areas', icon: 'group' },
      { href: '/admin/recipes', label: 'nav.recipes', icon: 'recipe' },
      { href: '/admin/integrations', label: 'nav.integrations', icon: 'integrations' },
      { href: '/admin/ai-keys', label: 'nav.ai_keys', icon: 'key' },
    ],
  },
  {
    title: 'nav.governance',
    items: [
      { href: '/admin/operations', label: 'nav.operations', icon: 'speed' },
      { href: '/admin/hosts', label: 'nav.hosts', icon: 'server', platformOnly: true },
      { href: '/admin/backups', label: 'nav.backups', icon: 'backup' },
      { href: '/admin/ai-usage', label: 'nav.ai_usage', icon: 'chart' },
      { href: '/admin/security', label: 'nav.security', icon: 'shield' },
      { href: '/admin/audit', label: 'nav.audit', icon: 'history' },
    ],
  },
  {
    title: '',
    items: [{ href: '/admin/settings', label: 'nav.settings', icon: 'settings' }],
  },
];

/** O sino do topo leva aos alertas (a página não está no menu lateral). */
export const ALERTS_HREF = '/admin/alerts';

/** O item Segurança do menu mostra a contagem de vulnerabilidades em aberto. */
export const SECURITY_HREF = '/admin/security';

/** Menu do user: só o que ele pode abrir. */
export const USER_NAV: NavSection[] = [
  {
    title: '',
    items: [{ href: '/my', label: 'nav.apps', icon: 'apps' }],
  },
];

/** Menu do admin de área: só os apps das áreas dele. */
export const AREA_ADMIN_NAV: NavSection[] = [
  {
    title: '',
    items: [{ href: '/admin/apps', label: 'nav.apps', icon: 'apps' }],
  },
];

/** Menu lateral do perfil: o admin vê tudo; o admin de área, os apps da área; o user, só o que ele pode usar. */
export const navFor = (role: string, areaAdmin = false): NavSection[] =>
  role === 'admin' ? NAV : areaAdmin ? AREA_ADMIN_NAV : USER_NAV;
