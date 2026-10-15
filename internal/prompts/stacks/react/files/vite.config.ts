import react from '@vitejs/plugin-react';
import { defineConfig } from 'vite';

// base './': a prévia e o site oficial servem o app sob prefixos diferentes, então os arquivos são pedidos com caminho relativo.
export default defineConfig({
  base: './',
  plugins: [react()],
});
