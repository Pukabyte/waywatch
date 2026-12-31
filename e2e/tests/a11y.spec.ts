// Accessibility smoke test: axe-core on the main pages and dialogs. Serious
// and critical WCAG 2.x A/AA violations fail the test.

import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { unique } from '../support/env.ts';
import { expect, settled, test } from '../support/fixtures.ts';
import { STATIC_PAGES } from '../support/pages.ts';
import { seedShowcase, stopShowcase, type Showcase } from '../support/plays.ts';

const WCAG = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

async function seriousViolations(page: Page, include?: string): Promise<string[]> {
	// Colour checks during an opening transition see half-faded text; wait for
	// finite animations (spinners and skeletons repeat forever).
	await page.evaluate(() => Promise.all(document.getAnimations().filter((a) => a.effect?.getComputedTiming().iterations !== Infinity).map((a) => a.finished.catch(() => undefined))));
	let builder = new AxeBuilder({ page }).withTags(WCAG);
	if (include) builder = builder.include(include);
	const { violations } = await builder.analyze();
	return violations
		.filter((v) => v.impact === 'serious' || v.impact === 'critical')
		.map((v) => `${v.impact}: ${v.id} (${v.help}) at ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`);
}

let showcase: Showcase | undefined;

test.beforeAll(async ({ adminApi }) => {
	showcase = await seedShowcase(adminApi, unique('a11y'));
});

test.afterAll(async () => {
	await stopShowcase(showcase);
});

test('quick search has no serious accessibility violations', async ({ page }) => {
	await page.goto('/servers');
	await settled(page, 'Servers');
	await page.keyboard.press('Control+k');
	await page.getByRole('combobox', { name: 'Search pages, users and titles' }).fill('s');
	await expect(page.getByRole('option', { name: /Settings/ }).first()).toBeVisible();
	expect(await seriousViolations(page, 'dialog[open]')).toEqual([]);
});

for (const p of STATIC_PAGES) {
	test(`${p.path} has no serious accessibility violations`, async ({ page }) => {
		await page.goto(p.path);
		await settled(page, p.heading);
		expect(await seriousViolations(page)).toEqual([]);
	});
}

test('a user page has no serious accessibility violations', async ({ page }) => {
	await page.goto(`/users/${showcase!.userId}`);
	await settled(page, showcase!.userName);
	expect(await seriousViolations(page)).toEqual([]);
});

test('the sign-in page has no serious accessibility violations', async ({ anonContext }) => {
	const page = await anonContext.newPage();
	await page.goto('/login');
	await expect(page.getByRole('heading', { name: 'Sign in to Waywatch' })).toBeVisible();
	expect(await seriousViolations(page)).toEqual([]);
});

test('dialogs have no serious accessibility violations', async ({ page }) => {
	await page.goto('/servers');
	await settled(page, 'Servers');
	await page.getByRole('button', { name: 'Add server' }).first().click();
	await expect(page.getByRole('dialog', { name: 'Add a media server' })).toBeVisible();
	expect(await seriousViolations(page, 'dialog[open]')).toEqual([]);
	await page.keyboard.press('Escape');

	await page.goto(`/history?play=${showcase!.playId}`);
	await expect(page.getByRole('dialog')).toContainText('E2E Showcase Finished');
	expect(await seriousViolations(page, 'dialog[open]')).toEqual([]);

	await page.goto('/notifications?tab=rules');
	await settled(page, 'Notifications');
	await page.getByRole('button', { name: 'New rule' }).click();
	await expect(page.getByRole('dialog', { name: 'New rule' })).toBeVisible();
	expect(await seriousViolations(page, 'dialog[open]')).toEqual([]);
});

test('a chosen theme applies, survives a reload and stays accessible', async ({ page }) => {
	const html = page.locator('html');
	await page.goto('/settings?tab=appearance');
	await settled(page, 'Settings');
	for (const [mode, name, id] of [
		['Dark', 'Umber', 'umber'],
		['Dark', 'Graphite', 'graphite'],
		['Light', 'Paper', 'paper']
	]) {
		// The radios are visually hidden inside their labels, so click the text.
		await page.getByRole('group', { name: 'Mode' }).getByText(mode, { exact: true }).click();
		await page.getByRole('group', { name: 'Theme', exact: true }).getByText(name, { exact: true }).click();
		await expect(html).toHaveAttribute('data-palette', id);
		expect(await seriousViolations(page)).toEqual([]);
		await page.reload();
		await settled(page, 'Settings');
		await expect(html).toHaveAttribute('data-palette', id);
		await expect(page.getByRole('radio', { name: new RegExp(`^${name}`) })).toBeChecked();
	}
	await page.goto('/activity');
	await settled(page, 'Live Activity');
	expect(await seriousViolations(page)).toEqual([]);
	await page.evaluate(() => localStorage.removeItem('waywatch.prefs'));
});
