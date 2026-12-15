// Every page loads with no console errors, no uncaught errors and no Content
// Security Policy violations, both as a direct load and through in-app
// navigation. (Uncaught errors and CSP violations fail every test through the
// diagnostics fixture; this spec also requires a clean console.)

import type { Page } from '@playwright/test';
import { unique } from '../support/env.ts';
import { Diagnostics, expect, settled, test } from '../support/fixtures.ts';
import { dataPages, STATIC_PAGES } from '../support/pages.ts';
import { seedShowcase, stopShowcase, type Showcase } from '../support/plays.ts';

let showcase: Showcase | undefined;

test.beforeAll(async ({ adminApi }) => {
	showcase = await seedShowcase(adminApi, unique('pages'));
});

test.afterAll(async () => {
	await stopShowcase(showcase);
});

async function expectClean(page: Page, diagnostics: Diagnostics) {
	// Artwork is lazy-loaded; a failed image would log an error once it settles.
	await page.waitForFunction(() => Array.from(document.images).every((img) => img.complete));
	expect(diagnostics.consoleErrors, 'console errors').toEqual([]);
	expect(diagnostics.pageErrors, 'uncaught errors').toEqual([]);
	expect(diagnostics.cspViolations, 'CSP violations').toEqual([]);
}

for (const p of STATIC_PAGES) {
	test(`${p.path} loads cleanly`, async ({ page, diagnostics }) => {
		const res = await page.goto(p.path);
		expect(res?.status()).toBe(200);
		await settled(page, p.heading);
		await expectClean(page, diagnostics);
	});
}

test('pages for a user and a play load cleanly', async ({ page, diagnostics }) => {
	for (const p of dataPages(showcase!)) {
		await test.step(p.path, async () => {
			await page.goto(p.path);
			await settled(page, p.heading);
			await expectClean(page, diagnostics);
		});
	}
	await expect(page.getByRole('dialog')).toContainText('E2E Showcase Finished');
});

test('moving through every section in the app stays clean', async ({ page, diagnostics }) => {
	await page.goto('/');
	await settled(page, 'Overview');
	const nav = page.getByRole('complementary', { name: 'Primary' }).getByRole('navigation', { name: 'Main' });
	const names = await nav.getByRole('link').allInnerTexts();
	expect(names.length).toBeGreaterThanOrEqual(10);
	for (const name of names.map((n) => n.trim())) {
		await nav.getByRole('link', { name, exact: true }).click();
		await settled(page, name);
	}
	await expectClean(page, diagnostics);
});

test('the sign-in page loads cleanly', async ({ anonContext, diagnostics }) => {
	const page = await anonContext.newPage();
	await page.goto('/login');
	await expect(page.getByRole('heading', { name: 'Sign in to Waywatch' })).toBeVisible();
	// The app asks GET /api/v1/auth/me whether a session exists; for a visitor
	// the answer is 401, and Chrome logs every 4xx response to the console.
	// That one line is expected here; anything else is not.
	const probe = /^Failed to load resource: the server responded with a status of 401 \(Unauthorized\) \(http:\/\/[^/]+\/api\/v1\/auth\/me\)$/;
	diagnostics.consoleErrors = diagnostics.consoleErrors.filter((e) => !probe.test(e));
	await expectClean(page, diagnostics);
});

test('pages are served with a strict Content Security Policy, and violations are detected', async ({ page, diagnostics }) => {
	const res = await page.goto('/');
	const csp = res!.headers()['content-security-policy'] ?? '';
	expect(csp).toContain("default-src 'self'");
	expect(csp).toMatch(/script-src 'self'( 'sha256-[^']+')*;/);
	expect(csp).not.toContain('unsafe-eval');
	await settled(page, 'Overview');

	// Prove the detector works: an injected inline script must be blocked and reported.
	await page.evaluate(() => {
		const s = document.createElement('script');
		s.textContent = 'window.__wwInjected = true;';
		document.head.appendChild(s);
	});
	await expect.poll(() => diagnostics.cspViolations.length).toBe(1);
	expect(diagnostics.cspViolations[0]).toContain('script-src');
	expect(await page.evaluate(() => (window as unknown as { __wwInjected?: boolean }).__wwInjected)).toBeUndefined();
	diagnostics.reset();
});
