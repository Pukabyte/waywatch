import adapter from '@sveltejs/adapter-static';
import tailwindcss from '@tailwindcss/vite';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';

// The Go server embeds ../internal/web/dist and serves 200.html for every
// unknown path, so the app is a pure SPA (see src/routes/+layout.ts).
const API_TARGET = process.env.WAYWATCH_API ?? 'http://localhost:8181';

export default defineConfig({
	plugins: [
		tailwindcss(),
		sveltekit({
			compilerOptions: {
				// Force runes mode for the project, except for libraries. Can be removed in svelte 6.
				runes: ({ filename }) =>
					filename.split(/[/\\]/).includes('node_modules') ? undefined : true
			},
			adapter: adapter({
				pages: '../internal/web/dist',
				assets: '../internal/web/dist',
				fallback: '200.html',
				precompress: false,
				strict: true
			})
		})
	],
	server: {
		// Optional: run `pnpm dev` against a Go server on :8181. Same-origin
		// relative /api URLs keep cookies and CSRF working through the proxy.
		proxy: {
			'/api': { target: API_TARGET, changeOrigin: false }
		}
	},
	build: {
		chunkSizeWarningLimit: 700
	}
});
