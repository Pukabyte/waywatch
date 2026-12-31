// Workflow: add a server through the connection test, see its capabilities,
// edit it, and delete it after confirming by name. The server is the fake
// Jellyfin TEST FIXTURE, not a real Jellyfin installation.

import { fakeServerUrl, type Server } from '../support/api.ts';
import { env, unique } from '../support/env.ts';
import { setSessions } from '../support/fake.ts';
import { expect, test } from '../support/fixtures.ts';

test('add, inspect, edit and delete a server', async ({ page, adminApi }) => {
	const key = unique('servers');
	const name = `Den ${key}`;
	const renamed = `${name} renamed`;

	await page.goto('/servers');
	await expect(page.getByRole('heading', { level: 1, name: 'Servers' })).toBeVisible();
	await page.getByRole('button', { name: 'Add server' }).first().click();

	const add = page.getByRole('dialog', { name: 'Add a media server' });
	await add.getByLabel('Server address').fill(fakeServerUrl(key));
	await add.getByLabel('API key').fill(env.fakeApiKey);
	await add.getByRole('button', { name: 'Test connection' }).click();

	// The connection test detects the platform, authenticates and lists capabilities.
	const steps = add.getByRole('list', { name: 'Connection test steps' });
	await expect(add.getByText('Passed', { exact: true })).toBeVisible();
	await expect(add.getByText('Detected Jellyfin', { exact: true })).toBeVisible();
	await expect(steps.getByRole('listitem')).toHaveCount(5);
	await expect(steps).toContainText('Detected Jellyfin 10.10.7');
	await expect(steps).toContainText(`Connected to ${key} (Jellyfin 10.10.7)`);
	const caps = add.getByRole('table', { name: /Detected capabilities/ });
	await expect(caps.getByRole('row', { name: /Active sessions/ })).toContainText('Native');
	await expect(caps.getByRole('row', { name: /Stop playback/ })).toContainText('Native');
	// The fixture reports a version without push events, so polling is used.
	await expect(caps.getByRole('row', { name: /Real-time events/ })).toContainText('Unavailable');
	await expect(caps.getByRole('row', { name: /History import/ })).toContainText('Plugin missing');

	// The display name defaults to the server's own name; give it a friendlier one.
	await expect(add.getByLabel(/Display name/)).toHaveValue(key);
	await add.getByLabel(/Display name/).fill(name);
	await add.getByRole('button', { name: 'Save server' }).click();
	await expect(add).toBeHidden();
	await expect(page.getByRole('status').filter({ hasText: `${name} added. Monitoring has started.` })).toBeVisible();

	const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name, exact: true }) });
	await expect(card).toBeVisible();
	await expect(card).toContainText(fakeServerUrl(key));
	await expect(card).toContainText('10.10.7');
	await expect(card.getByText('Online')).toBeVisible();
	await expect(card.getByText('Polling', { exact: true })).toBeVisible();

	await card.getByRole('button', { name: /Capabilities/ }).click();
	await expect(card.getByRole('table', { name: new RegExp(`Capabilities of ${name}`) })).toBeVisible();

	// Edit: rename it.
	await card.getByRole('button', { name: 'Edit' }).click();
	const edit = page.getByRole('dialog', { name: `Edit ${name}` });
	await expect(edit.getByText('The platform of an existing server cannot be changed.')).toBeVisible();
	await edit.getByLabel(/Display name/).fill(renamed);
	await edit.getByLabel(/Maximum streams/).fill('-1');
	await edit.getByRole('button', { name: 'Save changes' }).click();
	await expect(edit.getByText(/Enter whole numbers from 0/)).toBeVisible();
	await edit.getByLabel(/Maximum streams/).fill('4');
	await edit.getByRole('button', { name: 'Save changes' }).click();
	await expect(edit).toBeHidden();
	const renamedCard = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: renamed, exact: true }) });
	await expect(renamedCard).toBeVisible();
	const stored = (await adminApi.get<{ servers: Server[] }>('/api/v1/servers')).servers.find((s) => s.name === renamed);
	expect(stored?.url).toBe(fakeServerUrl(key));
	expect(stored).toMatchObject({ max_streams: 4, max_video_transcodes: 0 });

	// Delete: the button stays disabled until the exact name is typed.
	await renamedCard.getByRole('button', { name: 'Delete' }).click();
	const del = page.getByRole('dialog', { name: `Delete ${renamed}?` });
	const confirm = del.getByRole('button', { name: 'Delete server and history' });
	await expect(del.getByText('This also deletes the server’s entire playback history.')).toBeVisible();
	await expect(confirm).toBeDisabled();
	await del.getByLabel(/to confirm/).fill(name);
	await expect(confirm).toBeDisabled();
	await del.getByLabel(/to confirm/).fill(renamed);
	await expect(confirm).toBeEnabled();
	await confirm.click();

	await expect(del).toBeHidden();
	await expect(page.getByRole('heading', { name: renamed, exact: true })).toHaveCount(0);
	const after = await adminApi.get<{ servers: Server[] }>('/api/v1/servers');
	expect(after.servers.map((s) => s.name)).not.toContain(renamed);
});

test('a wrong API key fails the connection test with a hint and saves nothing', async ({ page, adminApi }) => {
	const key = unique('badkey');
	await page.goto('/servers');
	await page.getByRole('button', { name: 'Add server' }).first().click();
	const add = page.getByRole('dialog', { name: 'Add a media server' });
	await add.getByLabel('Jellyfin', { exact: true }).check();
	await add.getByLabel('Server address').fill(fakeServerUrl(key));
	await add.getByLabel('API key').fill('not-the-key');
	await add.getByRole('button', { name: 'Save server' }).click();

	await expect(add.getByText('Failed', { exact: true })).toBeVisible();
	const authStep = add.getByRole('list', { name: 'Connection test steps' }).getByRole('listitem').last();
	await expect(authStep).toContainText('Authentication');
	await expect(authStep).toContainText('How to fix:');
	await expect(authStep).toContainText('Dashboard > API Keys');

	await add.getByRole('button', { name: 'Cancel' }).click();
	const list = await adminApi.get<{ servers: Server[] }>('/api/v1/servers');
	expect(list.servers.map((s) => s.url)).not.toContain(fakeServerUrl(key));
});

test('read the scheduled tasks and the activity log of a server', async ({ page, adminApi }) => {
	const name = `Tasks ${unique('tasks')}`;
	const key = unique('tasks');
	const server = await adminApi.addFakeServer(key, name);
	await setSessions(key, [{ id: 'd', user: 'dora', title: 'Device Film', device: 'Kitchen Tablet' }]);
	await page.goto('/servers');
	await page.getByRole('link', { name: `Scheduled tasks of ${name}` }).click();
	await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();

	const library = page.getByRole('region', { name: 'Library' });
	await expect(library.getByRole('listitem')).toContainText('Every 12 hours');
	await expect(library.getByRole('progressbar', { name: 'Progress of Scan Media Library' })).toHaveAttribute('aria-valuenow', '40');
	await expect(page.getByRole('region', { name: 'Maintenance' })).toContainText('Disk is full');

	// Waywatch's own page is also called Devices.
	await page.getByRole('navigation', { name: 'Server sections' }).getByRole('link', { name: 'Devices' }).click();
	await expect(page.getByRole('table', { name: 'Devices known to the media server' }).getByRole('row', { name: /Kitchen Tablet/ })).toContainText('dora');

	await page.getByRole('link', { name: 'Activity log' }).click();
	await expect(page).toHaveURL(new RegExp(`/servers/${server.id}\\?tab=activity`));
	const log = page.getByRole('list', { name: 'Activity log' });
	await expect(log.getByRole('listitem')).toHaveCount(50);
	await expect(log.getByRole('listitem').first()).toContainText('Log entry 60');
	await page.getByRole('button', { name: 'Load more' }).click();
	await expect(log.getByRole('listitem')).toHaveCount(60);
	await expect(page.getByText('End of the activity log.')).toBeVisible();
	await setSessions(key, []);
});
