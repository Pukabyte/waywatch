// Workflow: accounts and roles. An administrator creates a read-only account;
// that account sees no management controls, and the API refuses its writes.

import { unique } from '../support/env.ts';
import { setSessions } from '../support/fake.ts';
import { Api } from '../support/api.ts';
import { expect, settled, signIn, test } from '../support/fixtures.ts';

test('a read-only account cannot manage anything', async ({ page, adminApi, anonContext }) => {
	const key = unique('acct');
	const serverName = `Shared ${key}`;
	const server = await adminApi.addFakeServer(key, serverName);
	await setSessions(key, [{ id: 'ro', user: 'alice', title: 'E2E Read Only Movie' }]);

	// The administrator creates the account in Settings → Accounts.
	const username = unique('viewer');
	const password = 'viewer-passphrase';
	await page.goto('/settings?tab=accounts');
	const accounts = page.getByRole('region', { name: 'Accounts' }).last();
	await accounts.getByRole('button', { name: 'Create account' }).click();
	const dialog = page.getByRole('dialog', { name: 'Create account' });
	await dialog.getByLabel('Username').fill(username);
	await dialog.getByLabel('Password', { exact: true }).fill(password);
	await dialog.getByLabel('Confirm password').fill(password);
	await dialog.getByLabel('Role').selectOption({ label: 'viewer — Read-only access without sensitive IP information' });
	await expect(dialog.getByText('activity.view, history.view, users.view, libraries.view, stats.view, servers.view')).toBeVisible();
	await dialog.getByRole('button', { name: 'Create account' }).click();
	await expect(dialog).toBeHidden();
	const row = page.getByRole('row').filter({ hasText: username });
	await expect(row).toContainText('viewer');
	await expect(row).toContainText('Active');

	// Sign in as the new account.
	const viewer = await anonContext.newPage();
	await signIn(viewer, username, password);
	await settled(viewer, 'Overview');
	const nav = viewer.getByRole('complementary', { name: 'Primary' }).getByRole('navigation', { name: 'Main' });
	await expect(nav.getByRole('link', { name: 'History' })).toBeVisible();
	await expect(nav.getByRole('link', { name: 'Notifications' })).toHaveCount(0);
	await expect(viewer.getByRole('button', { name: /^Notifications/ })).toHaveCount(0);

	// Servers: visible, but none of the management controls.
	await viewer.goto('/servers');
	await settled(viewer, 'Servers');
	const card = viewer.getByRole('listitem').filter({ has: viewer.getByRole('heading', { name: serverName, exact: true }) });
	await expect(card).toBeVisible();
	await expect(card.getByRole('button', { name: /Capabilities/ })).toBeVisible();
	for (const name of ['Add server', 'Edit', 'Delete', 'Refresh', 'Disable']) {
		await expect(viewer.getByRole('button', { name, exact: true })).toHaveCount(0);
	}

	// Live Activity: the stream is visible, the stop and message actions are not.
	await viewer.goto('/activity');
	const session = viewer.getByRole('article', { name: 'E2E Read Only Movie' });
	await expect(session).toBeVisible();
	await expect(session.getByRole('button', { name: 'Stop' })).toHaveCount(0);
	await expect(session.getByRole('button', { name: 'Message' })).toHaveCount(0);

	// Settings: only the personal sections.
	await viewer.goto('/settings');
	const tabs = viewer.getByRole('navigation', { name: 'Settings sections' });
	await expect(tabs.getByRole('link', { name: 'My account' })).toBeVisible();
	for (const name of ['Accounts', 'Audit log', 'Backups']) {
		await expect(tabs.getByRole('link', { name })).toHaveCount(0);
	}

	// The API enforces the same rules no matter what the UI shows.
	const api = await Api.forSession(viewer.request);
	expect((await api.raw('GET', '/api/v1/servers')).status()).toBe(200);
	expect((await api.raw('GET', '/api/v1/history')).status()).toBe(200);
	const refused: [method: 'GET' | 'POST' | 'PATCH' | 'DELETE', path: string, body?: unknown][] = [
		['POST', '/api/v1/servers', { name: 'nope', provider: 'jellyfin', url: 'http://127.0.0.1:1', api_key: 'x' }],
		['PATCH', `/api/v1/servers/${server.id}`, { name: 'renamed by viewer' }],
		['DELETE', `/api/v1/servers/${server.id}?confirm=${encodeURIComponent(serverName)}`],
		['GET', '/api/v1/accounts'],
		['POST', '/api/v1/accounts', { username: 'sneaky', password: 'sneaky-passphrase', role_id: 1 }],
		['GET', '/api/v1/backups'],
		['POST', '/api/v1/backups'],
		['GET', '/api/v1/audit'],
		['GET', '/api/v1/notifications/channels']
	];
	for (const [method, path, body] of refused) {
		const res = await api.raw(method, path, body);
		expect(res.status(), `${method} ${path}`).toBe(403);
	}
	const list = await adminApi.get<{ servers: { name: string }[] }>('/api/v1/servers');
	expect(list.servers.map((s) => s.name)).toContain(serverName);

	await setSessions(key, []);
});
