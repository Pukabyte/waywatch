import { expect, test } from '../support/fixtures.ts';

// Navigation remains usable with grouped sections, a collapsed rail, and the
// phone drawer. Existing auth fixtures exercise the real permission filter.
test('grouped navigation retains destinations when collapsed', async ({ page }) => {
	await page.goto('/');
	const sidebar = page.getByRole('complementary', { name: 'Primary' });
	await expect(sidebar.getByRole('list', { name: 'Watch', exact: true })).toBeVisible();
	await expect(sidebar.getByRole('list', { name: 'Operations', exact: true })).toBeVisible();
	await sidebar.getByRole('button', { name: 'Collapse sidebar' }).click();
	await sidebar.getByRole('link', { name: 'Infrastructure', exact: true }).click();
	await expect(page.getByRole('main').getByRole('heading', { name: 'Infrastructure', exact: true })).toBeVisible();
	await expect(sidebar.getByRole('link', { name: 'Infrastructure', exact: true })).toHaveAttribute('aria-current', 'page');
	await sidebar.getByRole('button', { name: 'Expand sidebar' }).click();
	await expect(sidebar.getByText('Operations', { exact: true })).toBeVisible();
});

test('phone drawer closes after navigation and supports Escape', async ({ page }) => {
	await page.setViewportSize({ width: 390, height: 844 });
	await page.goto('/');
	await page.getByRole('button', { name: 'Open menu' }).click();
	const drawer = page.getByRole('dialog', { name: 'Navigation' });
	await expect(drawer).toBeVisible();
	await drawer.getByRole('link', { name: 'Live Activity', exact: true }).click();
	await expect(drawer).toBeHidden();
	await page.getByRole('button', { name: 'Open menu' }).click();
	await page.keyboard.press('Escape');
	await expect(drawer).toBeHidden();
	const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
	expect(overflow).toBe(false);
});
