import adapter from '@sveltejs/adapter-static';
import tailwindcss from '@tailwindcss/vite';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

// The Go server embeds ../internal/web/dist and serves 200.html for every
// unknown path, so the app is a pure SPA (see src/routes/+layout.ts).
const API_TARGET = process.env.WAYWATCH_API ?? 'http://localhost:8181';

// `pnpm build:demo` (VITE_DEMO=1) builds the static GitHub Pages demo: sample
// data answered in the browser, served under DEMO_BASE (default /waywatch, the
// GitHub Pages project path), written to build-demo/ so the embedded UI in
// ../internal/web/dist is never touched. See docs/development.md.
const DEMO = process.env.VITE_DEMO === '1';
const DEMO_BASE = (process.env.DEMO_BASE ?? '/waywatch').replace(/\/+$/, '') as `/${string}`;

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				// Force runes mode for the project, except for libraries. Can be removed in svelte 6.
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			adapter: adapter(
				DEMO
					? { pages: 'build-demo', assets: 'build-demo', fallback: 'index.html', precompress: false, strict: true }
					: {
							pages: '../internal/web/dist',
							assets: '../internal/web/dist',
							fallback: '200.html',
							precompress: false,
							strict: true
						}
			),
			// The demo posters are bundled only by the demo build.
			alias: { $demoart: DEMO ? 'src/lib/demo/artwork.ts' : 'src/lib/demo/artwork.stub.ts' },
			...(DEMO
				? {
						// Separate generated files, so a demo build never disturbs .svelte-kit.
						outDir: '.svelte-kit-demo',
						paths: { base: DEMO_BASE, relative: false },
						serviceWorker: { register: false }
					}
				: {})
		})
	],
	server: {
		// Optional: run `pnpm dev` against a Go server on :8181. Same-origin
		// relative /api URLs keep cookies and CSRF working through the proxy.
		proxy: {
			'/api': { target: API_TARGET, changeOrigin: false }
		}
	},
	environments: {
		client: {
			build: {
				rolldownOptions: {
					output: {
						// Without this, every small shared module becomes a file of its own, and a page
						// opens with dozens of requests that queue six at a time over plain HTTP/1.1.
						// Two layers, each with all it needs from below: chunks that import each other
						// can start in the wrong order. Charts stay out and load after the page.
						codeSplitting: {
							groups: [
								{ name: 'framework', test: /node_modules[\\/](?!.*(echarts|zrender|tslib|runtime[\\/]client[\\/][\w-]*(entry|payload)))/, priority: 2 },
								{ name: 'shared', test: /src[\\/]lib[\\/](?!echarts|demo)/, minShareCount: 2, priority: 1 }
							]
						}
					}
				}
			}
		}
	},
	build: {
		chunkSizeWarningLimit: 700,
		// Fonts must stay separate files: the Content-Security-Policy allows font-src 'self'
		// only, so a font inlined as a data: URI would be blocked.
		assetsInlineLimit: (file) => (/\.(woff2?|ttf|otf)$/.test(file) ? false : undefined)
	}
});
