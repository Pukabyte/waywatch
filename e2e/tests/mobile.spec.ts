// Mobile smoke test: on a phone-sized screen the overview and Live Activity
// fit the viewport, and the navigation drawer replaces the sidebar.

import { devices, type Page } from '@playwright/test';
import { unique } from '../support/env.ts';
import { expect, settled, test } from '../support/fixtures.ts';
import { seedShowcase, stopShowcase, type Showcase } from '../support/plays.ts';

const { defaultBrowserType: _browser, ...phone } = devices['Pixel 7'];
test.use(phone);

let showcase: Showcase | undefined;

test.beforeAll(async ({ adminApi }) => {
	showcase = await seedShowcase(adminApi, unique('mobile'));
});

test.afterAll(async () => {
	await stopShowcase(showcase);
});

/** How far the document is wider than the screen, in CSS pixels. */
function overflow(page: Page): Promise<number> {
	// Not innerWidth: a phone zooms out to fit a page that is too wide, so that grows with it.
	return page.evaluate((width) => document.documentElement.scrollWidth - width, page.viewportSize()!.width);
}

test('the overview and Live Activity fit a phone screen', async ({ page }) => {
	await page.goto('/');
	await settled(page, 'Overview');
	await expect(page.getByRole('complementary', { name: 'Primary' })).toBeHidden();
	await expect.poll(() => overflow(page), { message: 'overview overflows horizontally' }).toBeLessThanOrEqual(0);

	await page.getByRole('button', { name: 'Open menu' }).click();
	const drawer = page.getByRole('dialog', { name: 'Navigation' });
	await expect(drawer).toBeVisible();
	await drawer.getByRole('link', { name: 'Live Activity', exact: true }).click();
	await settled(page, 'Live Activity');
	await expect(drawer).toBeHidden();

	const card = page.getByRole('article', { name: showcase!.liveTitle });
	await expect(card).toBeVisible();
	await expect(card).toContainText(showcase!.userName);
	await expect(card).toContainText('Transcode');
	const box = await card.boundingBox();
	const width = page.viewportSize()!.width;
	expect(box!.x).toBeGreaterThanOrEqual(0);
	expect(box!.x + box!.width).toBeLessThanOrEqual(width);
	await expect.poll(() => overflow(page), { message: 'Live Activity overflows horizontally' }).toBeLessThanOrEqual(0);
});

test('a wide table scrolls in its card, not the whole page', async ({ page }) => {
	await page.goto('/settings?tab=accounts');
	await expect(page.getByRole('table').first()).toBeVisible();
	await expect.poll(() => overflow(page), { message: 'accounts overflow horizontally' }).toBeLessThanOrEqual(0);
});
