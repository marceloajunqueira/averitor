import { registerRoute } from '../router';

// Páginas pesadas carregadas só quando a rota é aberta.
registerRoute({
  pattern: '/terminal/:id',
  tag: 'terminal-page',
  load: () => import('./TerminalPage'),
});
