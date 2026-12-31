// Workflow: turning automatic history imports on and changing how often they
// run. The fixture has no Emby, Plex or Silo server, so the two list answers
// are filled in here; the request the page sends is what is checked.

import { expect, settled, test } from '../support/fixtures.ts';

test('automatic imports are switched on, changed and show the last error', async ({ page }) => {
	const schedule = { server_id: 7, enabled: false, interval_seconds: 900, time_zone: 'UTC', last_error: '' };
	const sent: { url: string; body: Record<string, unknown> }[] = [];
	await page.route('**/api/v1/imports/sources', async (r) => {
		const res = await r.fetch();
		const body = await res.json();
		body.servers = [
			{ id: 7, name: 'Emby den', provider: 'emby', available: true, status: { support: 'plugin' } },
			{ id: 8, name: 'Emby attic', provider: 'emby', available: false, status: { support: 'plugin_missing' } },
			{ id: 9, name: 'Jellyfin', provider: 'jellyfin', available: true, status: { support: 'plugin' } }
		];
		await r.fulfill({ json: body });
	});
	await page.route('**/api/v1/imports/schedules', (r) => r.fulfill({ json: { items: sent.length ? [schedule] : [] } }));
	await page.route('**/api/v1/imports/schedules/*', (r) => {
		const body = r.request().postDataJSON() as Record<string, unknown>;
		sent.push({ url: new URL(r.request().url()).pathname, body });
		Object.assign(schedule, body);
		return r.fulfill({ json: { ok: true } });
	});

	await page.goto('/history/import');
	await settled(page, 'Import history');
	const section = page.getByRole('region', { name: 'Automatic imports' });
	await expect(section.getByRole('listitem')).toHaveCount(2);
	await expect(section.getByRole('listitem', { name: 'Emby attic' }).getByRole('checkbox')).toBeDisabled();

	const den = section.getByRole('listitem', { name: 'Emby den' });
	await den.getByRole('checkbox').check();
	await expect(den).toContainText('Waiting for the first run');
	expect(sent[0]?.url).toBe('/api/v1/imports/schedules/7');
	expect(sent[0]?.body).toMatchObject({ enabled: true, time_zone: expect.any(String) });

	schedule.last_error = 'the server is offline';
	await den.getByLabel('How often').selectOption('Every hour');
	await expect(den).toContainText('Last run failed: the server is offline');
	expect(sent[1]?.body).toEqual({ interval_seconds: 3600 });

	await den.getByRole('checkbox').uncheck();
	await expect(den.getByLabel('How often')).toHaveCount(0);
	expect(sent[2]?.body).toEqual({ enabled: false });
});
