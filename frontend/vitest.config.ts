import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vitest/config';

// Unit tests cover the framework-free helpers in src/lib only.
export default defineConfig({
	// Same alias as vite.config.ts; tests use the stub (no images).
	resolve: { alias: { $demoart: fileURLToPath(new URL('./src/lib/demo/artwork.stub.ts', import.meta.url)) } },
	test: {
		include: ['src/**/*.test.ts'],
		environment: 'node'
	}
});
