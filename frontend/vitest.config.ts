import { defineConfig } from 'vitest/config';

// Unit tests cover the framework-free helpers in src/lib only.
export default defineConfig({
	test: {
		include: ['src/**/*.test.ts'],
		environment: 'node'
	}
});
