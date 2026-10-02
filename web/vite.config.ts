import { writeFileSync } from 'node:fs';
import { defineConfig } from 'vitest/config';

// O build limpa web/dist; o .gitkeep volta para o go:embed compilar em checkout limpo.
const keepGitkeep = {
  name: 'keep-gitkeep',
  closeBundle() {
    writeFileSync('dist/.gitkeep', '');
  },
};

export default defineConfig({
  plugins: [keepGitkeep],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
      '/auth': 'http://localhost:8080',
      '/w': { target: 'http://localhost:8080', ws: true },
      '/t': { target: 'http://localhost:8080', ws: true },
    },
  },
  test: {
    environment: 'jsdom',
  },
});
