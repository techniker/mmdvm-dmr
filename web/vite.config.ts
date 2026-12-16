import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';

const backend = process.env.API_TARGET ?? 'http://127.0.0.1:8787';

const proxy = {
  '/api': { target: backend, ws: true, changeOrigin: false },
};

export default defineConfig({
  plugins: [svelte()],
  base: './',
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2022',
    assetsInlineLimit: 2048,
    chunkSizeWarningLimit: 400,
  },
  server: { port: 5173, proxy },
  preview: { port: 4173, proxy },
});
