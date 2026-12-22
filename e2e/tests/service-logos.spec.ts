import type { Locator } from '@playwright/test';
import { expect, settled, test } from '../support/fixtures.ts';

/** Every image inside has loaded; returns how many there are. */
async function loadedImages(scope: Locator): Promise<number> {
	const images = scope.locator('img');
	await expect(images.first()).toBeVisible();
	await expect
		.poll(() => images.evaluateAll((all) => all.filter((i) => !(i as HTMLImageElement).naturalWidth).length))
		.toBe(0);
	return images.count();
}

test('services are shown with their logos', async ({ page }) => {
	await page.goto('/servers');
	await settled(page, 'Servers');
	await page.getByRole('button', { name: 'Add server' }).first().click();
	// Emby, Jellyfin, Plex and Silo; Auto-detect has none.
	expect(await loadedImages(page.getByRole('dialog', { name: 'Add a media server' }))).toBe(4);
	await page.keyboard.press('Escape');

	await page.goto('/integrations');
	await settled(page, 'Integrations');
	await page.getByRole('button', { name: 'Add integration' }).first().click();
	const integrations = page.getByRole('dialog').getByRole('group', { name: 'Type' });
	expect(await loadedImages(integrations)).toBe(await integrations.getByRole('radio').count());
});
