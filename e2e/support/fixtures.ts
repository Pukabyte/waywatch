// Shared fixtures. Every test gets:
//   - baseURL of the Waywatch instance started by global setup;
//   - the administrator's signed-in state (once the setup project created it);
//   - `diagnostics`: console errors, uncaught page errors and Content Security
//     Policy violations from every page. Uncaught errors and CSP violations fail
//     any test; console errors are asserted where a test expects a clean page
//     (a deliberately refused request also logs a console error).
//   - `adminApi`: an API client signed in as the administrator;
//   - `anonContext`: a fresh browser context with nobody signed in.

import fs from 'node:fs';
import { test as base, expect, type BrowserContext, type Page } from '@playwright/test';
import { Api } from './api.ts';
import { ADMIN, adminStatePath, env } from './env.ts';

export { expect };

export class Diagnostics {
	consoleErrors: string[] = [];
	pageErrors: string[] = [];
	cspViolations: string[] = [];

	async watch(context: BrowserContext): Promise<void> {
		context.on('console', (msg) => {
			if (msg.type() === 'error') this.consoleErrors.push(`${msg.text()} (${msg.location().url})`);
		});
		context.on('weberror', (err) => this.pageErrors.push(String(err.error())));
		await context.exposeBinding('__wwReportCsp', (_src, text: string) => {
			this.cspViolations.push(text);
		});
		await context.addInitScript(() => {
			document.addEventListener('securitypolicyviolation', (e) => {
				const report = (window as unknown as { __wwReportCsp?: (t: string) => void }).__wwReportCsp;
				report?.(`${e.effectiveDirective} blocked ${e.blockedURI || 'inline'} in ${e.sourceFile}:${e.lineNumber}`);
			});
		});
	}

	reset(): void {
		this.consoleErrors = [];
		this.pageErrors = [];
		this.cspViolations = [];
	}
}

interface Fixtures {
	diagnostics: Diagnostics;
	anonContext: BrowserContext;
}

interface WorkerFixtures {
	/** One API client per worker, signed in as the administrator. */
	adminApi: Api;
}

export const test = base.extend<Fixtures, WorkerFixtures>({
	baseURL: async ({}, use) => {
		await use(env.url);
	},
	storageState: async ({}, use) => {
		await use(fs.existsSync(adminStatePath()) ? adminStatePath() : undefined);
	},
	diagnostics: [
		async ({ context }, use, testInfo) => {
			const d = new Diagnostics();
			await d.watch(context);
			await use(d);
			if (d.consoleErrors.length) {
				await testInfo.attach('console-errors', { body: d.consoleErrors.join('\n'), contentType: 'text/plain' });
			}
			expect(d.pageErrors, 'uncaught errors in the page').toEqual([]);
			expect(d.cspViolations, 'Content Security Policy violations').toEqual([]);
		},
		{ auto: true }
	],
	adminApi: [
		async ({ playwright }, use) => {
			const request = await playwright.request.newContext({ baseURL: env.url, storageState: adminStatePath() });
			await use(await Api.forSession(request));
			await request.dispose();
		},
		{ scope: 'worker' }
	],
	anonContext: async ({ browser, diagnostics }, use) => {
		// browser.newContext() inherits the project's `use` options, including the
		// administrator's storage state, so clear it explicitly.
		const context = await browser.newContext({ baseURL: env.url, storageState: { cookies: [], origins: [] } });
		await diagnostics.watch(context);
		await use(context);
		await context.close();
	}
});

/** Signs in through the login form and waits until the app has loaded. */
export async function signIn(page: Page, username: string, password: string): Promise<void> {
	// Sign-in is limited per client address (10 per minute), and every test
	// signs in from 127.0.0.1. When a fast run hits the limit, wait for the
	// window to pass and try again instead of failing on the product's own
	// protection.
	for (let attempt = 1; ; attempt++) {
		await page.goto('/login');
		await page.getByLabel('Username').fill(username);
		await page.getByLabel('Password').fill(password);
		const response = page.waitForResponse((r) => r.url().endsWith('/api/v1/auth/login') && r.request().method() === 'POST');
		await page.getByRole('button', { name: 'Sign in' }).click();
		if ((await response).status() !== 429 || attempt >= 3) return;
		test.info().setTimeout(test.info().timeout + 75_000);
		await page.waitForTimeout(61_000);
	}
}

/** Signs out with the button in the navigation sidebar. */
export async function signOut(page: Page): Promise<void> {
	await page.getByRole('complementary', { name: 'Primary' }).getByRole('button', { name: 'Sign out' }).click();
	await expect(page).toHaveURL(/\/login$/);
}

/** Waits until a page's main heading is shown and its loading skeletons are gone. */
export async function settled(page: Page, heading: string | RegExp): Promise<void> {
	await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
	await expect(page.locator('main .skeleton').filter({ visible: true })).toHaveCount(0);
}

export { ADMIN };
