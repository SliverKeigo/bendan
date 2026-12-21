import { defineConfig } from 'vite';
import solid from 'vite-plugin-solid';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  base: '/learning/',
  plugins: [solid(), tailwindcss()],
  server: {
    port: 5173,
    proxy: {
      '/learning/api': 'http://127.0.0.1:8088',
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2020',
  },
});
