import { defineConfig, devices } from '@playwright/test';

const ci = !!process.env.CI;

// One Waywatch instance (fresh data directory) serves the whole run, and the
// first-run setup creates its administrator, so tests run in a fixed order on
// one worker. Each spec creates its own servers on the fake Jellyfin fixture
// and does not depend on data from other specs.
export default defineConfig({
	testDir: './tests',
	globalSetup: './global-setup.ts',
	outputDir: './test-results',
	fullyParallel: false,
	workers: 1,
	forbidOnly: ci,
	retries: 0,
	timeout: 60_000,
	expect: { timeout: 15_000 },
	reporter: ci
		? [['list'], ['html', { open: 'never', outputFolder: 'playwright-report' }], ['github']]
		: [['list'], ['html', { open: 'never', outputFolder: 'playwright-report' }]],
	use: {
		trace: 'retain-on-failure',
		screenshot: 'only-on-failure',
		video: 'off',
		locale: 'en-US',
		timezoneId: 'UTC'
	},
	projects: [
		{
			name: 'setup',
			testMatch: /first-run\.setup\.ts/,
			use: { ...devices['Desktop Chrome'] }
		},
		{
			name: 'chromium',
			testMatch: /\.spec\.ts$/,
			dependencies: ['setup'],
			use: { ...devices['Desktop Chrome'] }
		}
	]
});
