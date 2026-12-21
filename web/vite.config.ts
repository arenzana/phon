import { defineConfig } from 'vite';
import solid from '@solidjs/vite-plugin';
import { writeFileSync } from 'node:fs';
import { pxToRem } from './pxrem';

// The Go binary embeds dist/; the placeholder keeps the folder in git.
const keepDist = { name: 'keep-dist', closeBundle() { writeFileSync('dist/.gitkeep', ''); } };

// Development: `npm run dev` proxies the API to a local Phon server.
export default defineConfig({
  plugins: [pxToRem(), solid(), keepDist],
  build: { target: 'es2022', outDir: 'dist', emptyOutDir: true, sourcemap: false },
  // The Solid plugin would default tests to jsdom, which isn't installed
  // (vitest bundles its own vite types, hence the spread).
  ...{ test: { environment: 'happy-dom' } },
  server: {
    port: 5178,
    proxy: {
      '/api': { target: 'http://127.0.0.1:8180', changeOrigin: false },
      '/manifest.webmanifest': 'http://127.0.0.1:8180',
      '/icon': 'http://127.0.0.1:8180',
      '/icons': 'http://127.0.0.1:8180',
      '/healthz': 'http://127.0.0.1:8180',
    },
  },
});
