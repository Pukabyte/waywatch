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

test('collapsed rail keeps icons centred and names them', async ({ page }) => {
	await page.setViewportSize({ width: 1280, height: 600 });
	await page.goto('/settings');
	const sidebar = page.getByRole('complementary', { name: 'Primary' });
	await sidebar.getByRole('button', { name: 'Collapse sidebar' }).click();
	const settings = sidebar.getByRole('link', { name: 'Settings', exact: true });
	await settings.scrollIntoViewIfNeeded();
	const rail = (await sidebar.boundingBox())!;
	const link = (await settings.boundingBox())!;
	// Headless Chrome hides scrollbars, so check the style that removes the one
	// that would push the icons off centre. One pixel is the border.
	await expect(sidebar.getByRole('navigation', { name: 'Main' })).toHaveCSS('scrollbar-width', 'none');
	expect(Math.abs(link.x + link.width / 2 - (rail.x + rail.width / 2))).toBeLessThanOrEqual(1);
	const tip = page.locator('[data-rail-tip]');
	await settings.hover();
	await expect(tip).toHaveText('Settings');
	await page.getByRole('main').hover();
	await expect(tip).toHaveCount(0);
	await sidebar.getByRole('button', { name: 'Expand sidebar' }).click();
});

test('quick search opens pages and searches the history from the keyboard', async ({ page }) => {
	await page.goto('/servers');
	await expect(page.getByRole('heading', { name: 'Servers', exact: true })).toBeVisible();
	await page.keyboard.press('Control+k');
	const dialog = page.getByRole('dialog', { name: 'Search Waywatch' });
	const field = dialog.getByRole('combobox');
	await expect(field).toBeFocused();
	await expect(dialog.getByRole('option')).not.toHaveCount(0);

	await field.fill('backup');
	await expect(dialog.getByRole('option', { name: /Backups/ })).toHaveAttribute('aria-selected', 'true');
	await page.keyboard.press('Enter');
	await expect(page).toHaveURL(/\/settings\?tab=backups$/);
	await expect(dialog).toBeHidden();

	await page.getByRole('button', { name: 'Search Waywatch' }).click();
	await field.fill('no such thing & more');
	const history = dialog.getByRole('option', { name: /Search history for/ });
	await expect(history).toHaveAttribute('aria-selected', 'true');
	await page.keyboard.press('Escape');
	await expect(dialog).toBeHidden();
	await page.keyboard.press('Control+k');
	await field.fill('no such thing & more');
	await page.keyboard.press('Enter');
	await expect(page).toHaveURL(/\/history\?q=no%20such%20thing%20%26%20more$/);

	// Closing and opening again in one go: the dialog reports the close only later.
	await page.keyboard.press('Control+k');
	await expect(field).toBeFocused();
	await page.evaluate(() => {
		document.querySelector<HTMLDialogElement>('dialog[open]')?.close();
		window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true }));
	});
	await expect(field).toBeFocused();
});

test('quick search keeps the focus when it is opened during a page change', async ({ page }) => {
	await page.goto('/servers');
	await expect(page.getByRole('heading', { name: 'Servers', exact: true })).toBeVisible();
	// The address changes first; the router clears the focus a moment later.
	await page.evaluate(() => {
		const push = history.pushState;
		history.pushState = function (...args) {
			push.apply(this, args);
			history.pushState = push;
			window.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true }));
		};
	});
	await page.getByRole('complementary', { name: 'Primary' }).getByRole('link', { name: 'History' }).click();
	await expect(page.getByRole('heading', { name: 'History', exact: true, includeHidden: true })).toBeAttached();
	await expect(page.getByRole('dialog', { name: 'Search Waywatch' }).getByRole('combobox')).toBeFocused();
});
