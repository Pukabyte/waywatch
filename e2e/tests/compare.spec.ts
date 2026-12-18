// Workflow: group two test endpoints of one server, compare them side by
// side, read the history, and delete the group. Both endpoints point at the
// fake Jellyfin TEST FIXTURE on loopback (allowed because the administrator
// may add media servers); it sends no CDN or cache headers, so the page must
// say that nothing can be concluded about caching.

import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { fakeServerUrl } from '../support/api.ts';
import { unique } from '../support/env.ts';
import { expect, settled, test } from '../support/fixtures.ts';

async function serious(page: Page, include: string): Promise<string[]> {
	const { violations } = await new AxeBuilder({ page })
		.withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
		.include(include)
		.analyze();
	return violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.impact}: ${v.id} (${v.help})`);
}

test('compare two endpoints of a server and delete the group', async ({ page, adminApi }) => {
	test.setTimeout(120_000);
	const key = unique('compare');
	const server = await adminApi.addFakeServer(key, `Compare ${key}`);
	const path = new URL(fakeServerUrl(key)).pathname + '/System/Info/Public';
	const base = new URL(fakeServerUrl(key)).origin;
	for (const [label, kind] of [
		[`Edge ${key}`, 'cdn'],
		[`Origin ${key}`, 'origin']
	]) {
		await adminApi.json('POST', '/api/v1/diagnostics/endpoints', {
			server_id: server.id,
			label,
			kind,
			url: base + path,
			test_path: path,
			limits: { max_bytes: 262144, max_seconds: 4, parallel: 2, max_mbps: 100 }
		});
	}

	await page.goto('/diagnostics?tab=compare');
	await settled(page, 'Diagnostics');
	await expect(page.getByText('Observed from the Waywatch host, one endpoint after another')).toBeVisible();

	await page.getByRole('button', { name: 'Add group' }).click();
	const dialog = page.getByRole('dialog', { name: 'Add endpoint group' });
	await dialog.getByLabel('Server').selectOption({ label: `Compare ${key}` });
	await dialog.getByLabel('Name').fill(`Paths ${key}`);
	// Saving without endpoints lists what is missing.
	await dialog.getByRole('button', { name: 'Save' }).click();
	await expect(dialog.getByText('Choose 2 to 6 endpoints.')).toBeVisible();
	await dialog.getByRole('checkbox', { name: new RegExp(`Origin ${key}`) }).check();
	await dialog.getByRole('checkbox', { name: new RegExp(`Edge ${key}`) }).check();
	// Test order follows the order of checking; move the CDN endpoint first.
	const order = dialog.getByRole('list', { name: 'Test order' });
	await expect(order.getByRole('listitem').first()).toContainText(`Origin ${key}`);
	await order.getByRole('button', { name: `Up Edge ${key}` }).click();
	await expect(order.getByRole('listitem').first()).toContainText(`Edge ${key}`);
	expect(await serious(page, 'dialog[open]')).toEqual([]);
	await dialog.getByRole('button', { name: 'Save' }).click();
	await expect(dialog).toBeHidden();

	const group = page.getByRole('list', { name: 'Endpoint groups' }).getByRole('listitem').filter({ hasText: `Paths ${key}` });
	await expect(group).toContainText(`Edge ${key} → Origin ${key}`);
	await expect(group).toContainText('Manual only');
	await expect(group).toContainText('not compared yet');

	await group.getByRole('button', { name: `Compare now Paths ${key}` }).click();
	const table = page.getByRole('table', { name: `Endpoints of Paths ${key} side by side, in test order` });
	await expect(table).toBeVisible({ timeout: 60_000 });
	const headers = table.getByRole('columnheader');
	await expect(headers.nth(1)).toContainText(`Edge ${key}`);
	await expect(headers.nth(2)).toContainText(`Origin ${key}`);
	await expect(table.getByRole('row', { name: /^Test/ })).toContainText('Passed');
	// The fixture sends no cache headers: nothing is claimed about caching.
	await expect(table.getByRole('row', { name: /Cache verdict/ })).toContainText('No cache headers');
	await expect(table.getByRole('row', { name: /CDN \(from headers\)/ })).toContainText('None detected');
	await expect(page.getByText(/observed from the Waywatch host/).first()).toBeVisible();
	await expect(group).toContainText('last compared');

	const history = page.getByRole('region', { name: 'Compare' });
	await expect(history.getByRole('button', { name: /manual/ })).toHaveCount(1);
	expect(await serious(page, 'main')).toEqual([]);

	// An immediate second comparison is refused by the cooldown.
	await group.getByRole('button', { name: `Compare now Paths ${key}` }).click();
	await expect(page.getByRole('status').filter({ hasText: /Try again in/ })).toBeVisible();

	await group.getByRole('button', { name: `Delete Paths ${key}` }).click();
	const del = page.getByRole('dialog', { name: 'Delete endpoint group?' });
	await del.getByRole('button', { name: 'Delete group' }).click();
	await expect(del).toBeHidden();
	await expect(page.getByRole('list', { name: 'Endpoint groups' }).getByText(`Paths ${key}`)).toHaveCount(0);
});
