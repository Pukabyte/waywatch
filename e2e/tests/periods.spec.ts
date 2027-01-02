// Workflow: choose a period on the Analytics and History pages.

import AxeBuilder from '@axe-core/playwright';
import { expect, settled, test } from '../support/fixtures.ts';

test('a custom period is picked in the calendar by mouse and by keyboard', async ({ page }) => {
	await page.goto('/analytics');
	await settled(page, 'Analytics');
	const periods = page.getByRole('group', { name: 'Date range' });
	const from = page.getByLabel('From', { exact: true });
	const to = page.getByLabel('To (inclusive)');
	const day = (name: string) => page.getByRole('button', { name, exact: true });

	// The calendar follows a typed date: its month is on the right.
	await periods.getByRole('button', { name: 'Custom' }).click();
	await from.fill('2026-03-01');
	await to.fill('2026-03-05');
	await expect(page.getByRole('table', { name: 'February 2026' })).toBeVisible();
	await expect(page.getByRole('table', { name: 'March 2026' })).toBeVisible();
	await expect(day('Wednesday, March 4, 2026')).toHaveAttribute('aria-pressed', 'true');
	const { violations } = await new AxeBuilder({ page }).include('#custom-range').analyze();
	expect(violations.map((v) => v.id)).toEqual([]);

	// Last day first: the order does not matter.
	await day('Thursday, March 12, 2026').click();
	await day('Tuesday, February 24, 2026').click();
	await expect(from).toHaveValue('2026-02-24');
	await expect(to).toHaveValue('2026-03-12');
	await page.getByRole('button', { name: 'Apply' }).click();
	await expect(page).toHaveURL(/from=2026-02-24&to=2026-03-12/);

	// Arrow keys walk over the edge of the months shown.
	await periods.getByRole('button', { name: 'Custom' }).click();
	await day('Thursday, March 12, 2026').focus();
	await page.keyboard.press('PageUp');
	await page.keyboard.press('PageUp');
	await expect(day('Monday, January 12, 2026')).toBeFocused();
	await page.keyboard.press('Enter');
	await page.keyboard.press('ArrowDown');
	await page.keyboard.press('End');
	await page.keyboard.press('Space');
	await expect(from).toHaveValue('2026-01-12');
	await expect(to).toHaveValue('2026-01-25');

	await page.getByRole('button', { name: 'Last month' }).click();
	await expect(page).toHaveURL(/from=\d{4}-\d{2}-01&to=/);
	await expect(from).toBeHidden();
});

test('history is filtered by dates that may leave one end open', async ({ page }) => {
	await page.goto('/history');
	await settled(page, 'History');
	const dates = page.getByRole('button', { name: /^Dates/ });
	const from = page.getByLabel('From (optional)');
	const to = page.getByLabel('To (optional)');
	const day = (name: string) => page.getByRole('button', { name, exact: true });

	// Only a start: everything since is marked.
	await expect(dates).toHaveText('Any time');
	await dates.click();
	await from.fill('2026-03-10');
	await expect(day('Monday, March 9, 2026')).toHaveAttribute('aria-pressed', 'false');
	await expect(day('Wednesday, March 11, 2026')).toHaveAttribute('aria-pressed', 'true');
	const { violations } = await new AxeBuilder({ page }).include('#h-period').analyze();
	expect(violations.map((v) => v.id)).toEqual([]);
	await page.getByRole('button', { name: 'Apply' }).click();
	await expect(page).toHaveURL(/\/history\?from=2026-03-10$/);
	await expect(dates).toHaveText('Since Mar 10, 2026');
	await expect(dates).toBeFocused();

	// Only an end.
	await dates.click();
	await from.fill('');
	await to.fill('2026-03-20');
	await expect(day('Monday, March 9, 2026')).toHaveAttribute('aria-pressed', 'true');
	await page.getByRole('button', { name: 'Apply' }).click();
	await expect(page).toHaveURL(/\/history\?to=2026-03-20$/);
	await expect(dates).toHaveText('Until Mar 20, 2026');

	// Both, from the calendar; typing after the first press starts over.
	await dates.click();
	await day('Tuesday, March 3, 2026').click();
	await to.fill('2026-03-08');
	await day('Thursday, March 5, 2026').click();
	await day('Friday, March 6, 2026').click();
	await expect(from).toHaveValue('2026-03-05');
	await expect(to).toHaveValue('2026-03-06');
	await from.fill('2026-03-07');
	await page.getByRole('button', { name: 'Apply' }).click();
	await expect(page.getByRole('alert').filter({ hasText: 'The start date is after the end date.' })).toBeVisible();

	await page.getByRole('button', { name: 'Any time', exact: true }).click();
	await expect(page).toHaveURL(/\/history$/);
	await expect(from).toBeHidden();
});
