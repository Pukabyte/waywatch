// Builds the static demo (sample data, no backend) into frontend/build-demo.
// Cross-platform stand-in for `VITE_DEMO=1 vite build`. Never writes to
// ../internal/web/dist, which the Go binary embeds.
import { copyFileSync, rmSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const out = path.join(root, 'build-demo');

// vite.config.ts reads these when it is loaded.
process.env.VITE_DEMO = '1';
rmSync(out, { recursive: true, force: true });

const { createBuilder } = await import('vite');
await (await createBuilder({ root })).buildApp();

// GitHub Pages serves 404.html for unknown paths; the app is a single page.
copyFileSync(path.join(out, 'index.html'), path.join(out, '404.html'));
console.log(`demo built in ${out}`);
