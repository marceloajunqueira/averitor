import { defineConfig } from '@playwright/test';

// Os testes e2e usam o frontend construído (web/dist) servido pelo vite preview e simulam a API com
// page.route; o fluxo real com Docker é coberto pelos testes de integração.
export default defineConfig({
  testDir: '.',
  testMatch: '**/*.spec.ts',
  use: { baseURL: 'http://localhost:4173', locale: 'pt-BR' },
  webServer: {
    command: 'npm run build && npx vite preview --port 4173 --strictPort',
    cwd: '../../web',
    url: 'http://localhost:4173',
    reuseExistingServer: true,
    timeout: 120_000,
  },
});
