import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { gzipSync } from 'node:zlib';
import fs from 'node:fs';
import path from 'node:path';

// Writes foo.js.gz next to every compressible file so the Go server can
// send pre-compressed assets without compressing at runtime.
function precompress() {
  return {
    name: 'nasportal-precompress',
    apply: 'build',
    closeBundle() {
      const dist = path.resolve('dist');
      let raw = 0;
      let gz = 0;
      const walk = (dir) => {
        for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
          const p = path.join(dir, e.name);
          if (e.isDirectory()) { walk(p); continue; }
          const data = fs.readFileSync(p);
          raw += data.length;
          if (!/\.(js|css|html|svg|json|txt|md)$/.test(e.name)) { gz += data.length; continue; }
          const z = gzipSync(data, { level: 9 });
          if (z.length < data.length) {
            fs.writeFileSync(p + '.gz', z);
            gz += z.length;
          } else {
            gz += data.length;
          }
        }
      };
      walk(dist);
      const kb = (n) => (n / 1024).toFixed(1) + ' KiB';
      console.log(`\n[nasportal] frontend total: ${kb(raw)} raw, ${kb(gz)} as delivered (gzip)`);
    },
  };
}

export default defineConfig({
  plugins: [svelte(), precompress()],
  server: {
    // npm run dev + `nasportal --mock` in a second terminal
    proxy: { '/api': { target: 'https://localhost:5001', secure: false, changeOrigin: false } },
    fs: { allow: ['..'] },
  },
  build: {
    target: 'es2022',
    outDir: 'dist',
    emptyOutDir: true,
    assetsInlineLimit: 0,
    chunkSizeWarningLimit: 300,
    modulePreload: { polyfill: false },
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            // the small shared modules without styles (api, router, state,
            // format …) and the Svelte runtime: one file compresses better
            // than a dozen; the language packs and help texts stay apart
            { name: 'kern', test: /[\\/]src[\\/]lib[\\/](?!help-texte|i18n-en|i18n-de-seiten|texte-|help\.js|setup-wire|passkey\.js|alerts\.js|achse|chronik\.svelte|explorer\.svelte)|[\\/]node_modules[\\/](svelte|esm-env|@lucide)[\\/]/ },
          ],
        },
      },
    },
  },
});
