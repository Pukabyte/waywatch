// Workflow: link accounts on two servers to one person, tag a user with a
// group, disable and enable the account on its server, and check what an
// account limited to one server can see. The servers are the fake Jellyfin
// TEST FIXTURE, not real Jellyfin installations.

import type { BrowserContext, Page } from '@playwright/test';
import { Api } from '../support/api.ts';
import { unique } from '../support/env.ts';
import { expect, settled, signIn, test } from '../support/fixtures.ts';

interface UserRow {
	id: number;
	name: string;
	is_disabled: boolean;
}

async function userOn(adminApi: Api, serverId: number, name: string): Promise<UserRow> {
	let found: UserRow | undefined;
	await expect
		.poll(async () => {
			const list = await adminApi.get<{ items: UserRow[] }>(`/api/v1/users?server_id=${serverId}&q=${name}`);
			found = list.items.find((u) => u.name === name);
			return Boolean(found);
		}, { message: `${name} synced from server ${serverId}` })
		.toBe(true);
	return found!;
}

test('link accounts, label users and manage a server account', async ({ page, adminApi, anonContext }) => {
	// This test links by hand, so automatic linking by name is switched off for it.
	await adminApi.json('PUT', '/api/v1/people/settings', { auto_link: false });
	try {
		await manualLinking({ page, adminApi, anonContext });
	} finally {
		await adminApi.json('PUT', '/api/v1/people/settings', { auto_link: true });
	}
});

async function manualLinking({ page, adminApi, anonContext }: { page: Page; adminApi: Api; anonContext: BrowserContext }) {
	const keyA = unique('ppl-a');
	const keyB = unique('ppl-b');
	const serverA = await adminApi.addFakeServer(keyA, `Home ${keyA}`);
	const serverB = await adminApi.addFakeServer(keyB, `Cabin ${keyB}`);
	const bobA = await userOn(adminApi, serverA.id, 'bob');
	await userOn(adminApi, serverB.id, 'bob');
	const aliceA = await userOn(adminApi, serverA.id, 'alice');
	const person = unique('Robert');

	// Link bob on server A to a new person from his user page.
	await page.goto(`/users/${bobA.id}`);
	await settled(page, 'bob');
	await page.getByRole('button', { name: 'Link to person…' }).click();
	const link = page.getByRole('dialog', { name: 'Link bob to a person' });
	await link.getByLabel('A new person').check();
	await link.getByLabel('Name of the new person').fill(person);
	await link.getByRole('button', { name: 'Link account' }).click();
	await expect(link).toBeHidden();
	await expect(page.getByRole('heading', { name: `Linked person: ${person}` })).toBeVisible();

	// Nothing was played on this server yet, so there is no address to list.
	await expect(page.getByRole('region', { name: 'IP addresses' })).toContainText('No addresses recorded');

	// Contact details: a typed address, and a WHMCS client opened by link.
	await adminApi.json('PUT', '/api/v1/whmcs/settings', { admin_url: 'https://billing.example.test/admin' });
	await page.reload();
	await settled(page, 'bob');
	await page.getByRole('button', { name: 'Contact details…' }).click();
	const contact = page.getByRole('dialog', { name: 'Contact details for bob' });
	await contact.getByLabel('Email address').fill('bob@example.test');
	await contact.getByLabel('WHMCS client ID').fill('4242');
	await contact.getByRole('button', { name: 'Save' }).click();
	await expect(contact).toBeHidden();
	await expect(page.getByRole('link', { name: 'bob@example.test' })).toBeVisible();
	await expect(page.getByRole('link', { name: 'WHMCS client 4242' })).toHaveAttribute('href', 'https://billing.example.test/admin/clientssummary.php?userid=4242');
	await adminApi.json('PUT', '/api/v1/whmcs/settings', { admin_url: '' });

	// Add bob on server B from the People page. Same-name accounts are only suggested.
	await page.goto('/users/people');
	await settled(page, 'People');
	await expect(page.getByRole('heading', { name: 'Suggestions' })).toBeVisible();
	const card = page.getByRole('listitem').filter({ has: page.getByRole('heading', { name: person, exact: true }) });
	await card.getByRole('button', { name: `Link account to ${person}` }).click();
	const add = page.getByRole('dialog', { name: `Link an account to ${person}` });
	await add.getByLabel('Search accounts').fill('bob');
	await add.getByRole('button', { name: `Link bob on ${serverB.name}` }).click();
	await expect(add).toBeHidden();
	await expect(card).toContainText('Combined across 2 linked accounts');
	await expect(card).toContainText(serverB.name);

	// An existing person is found while typing, also with a typo, and with the
	// keyboard alone. Escape closes the list but not the dialog.
	await page.goto(`/users/${aliceA.id}`);
	await settled(page, 'alice');
	await page.getByRole('button', { name: 'Link to person…' }).click();
	const existing = page.getByRole('dialog', { name: 'Link alice to a person' });
	const picker = existing.getByRole('combobox', { name: 'Existing person' });
	await picker.pressSequentially(person.replace('Robert', 'Robrt'));
	const option = existing.getByRole('option').filter({ hasText: person });
	await expect(option).toHaveAttribute('aria-selected', 'true');
	await expect(option).toContainText(`bob on ${serverA.name}`);
	await picker.press('Escape');
	await expect(option).toBeHidden();
	await expect(existing).toBeVisible();
	await existing.getByRole('button', { name: 'Link account' }).click();
	await expect(existing.getByText('Choose a person from the list.')).toBeVisible();
	await picker.press('ArrowDown');
	await expect(option).toHaveAttribute('aria-selected', 'true');
	await picker.press('Enter');
	await expect(picker).toHaveValue(person);
	await existing.getByRole('button', { name: 'Link account' }).click();
	await expect(existing).toBeHidden();
	await expect(page.getByRole('heading', { name: `Linked person: ${person}` })).toBeVisible();

	// The People page finds that person by the account name, and unlinks it again.
	await page.goto('/users/people');
	await settled(page, 'People');
	await page.getByLabel('Search people').fill(person);
	await expect(page.getByText('1 person', { exact: true })).toBeVisible();
	await card.getByRole('button', { name: `Unlink alice on ${serverA.name}` }).click();
	await page.getByRole('dialog', { name: `Unlink alice on ${serverA.name}?` }).getByRole('button', { name: 'Unlink account' }).click();
	await expect(card).toContainText('Combined across 2 linked accounts');

	// A group, assigned on the user page, filters the users list.
	const group = unique('Family');
	await page.goto('/users/labels');
	await settled(page, 'Labels and groups');
	await page.getByRole('button', { name: 'New label or group' }).click();
	const ld = page.getByRole('dialog', { name: 'New label or group' });
	await ld.getByLabel('Name').fill(group);
	await ld.getByLabel(/Group: a user is in at most one/).check();
	await ld.getByRole('button', { name: 'Create' }).click();
	await expect(ld).toBeHidden();
	await expect(page.getByRole('region', { name: 'Groups' })).toContainText(group);

	await page.goto(`/users/${bobA.id}`);
	await settled(page, 'bob');
	await page.getByRole('button', { name: 'Labels…' }).click();
	const ul = page.getByRole('dialog', { name: 'Labels for bob' });
	await ul.getByLabel('Group').selectOption({ label: group });
	await ul.getByRole('button', { name: 'Save labels' }).click();
	await expect(ul).toBeHidden();
	await expect(page.getByTitle(`Group: ${group}`)).toBeVisible();
	await expect(page.getByRole('region', { name: `Linked person: ${person}` })).toContainText('Combined plays');

	await page.goto('/users');
	await settled(page, 'Users');
	await page.getByLabel('Label or group').selectOption({ label: group });
	await expect(page.getByText('1 person or account', { exact: true })).toBeVisible();

	// Disable bob on server A, then enable him again; both need confirmation.
	await page.goto(`/users/${bobA.id}`);
	await settled(page, 'bob');
	await page.getByRole('button', { name: 'Disable account…' }).click();
	const dis = page.getByRole('dialog', { name: `Disable bob on ${serverA.name}?` });
	await dis.getByRole('button', { name: 'Disable account' }).click();
	await expect(dis).toBeHidden();
	await expect(page.getByRole('button', { name: 'Enable account…' })).toBeVisible();
	expect((await adminApi.get<{ user: UserRow }>(`/api/v1/users/${bobA.id}`)).user.is_disabled).toBe(true);
	await page.getByRole('button', { name: 'Enable account…' }).click();
	await page.getByRole('dialog', { name: `Enable bob on ${serverA.name}?` }).getByRole('button', { name: 'Enable account' }).click();
	await expect(page.getByRole('button', { name: 'Disable account…' })).toBeVisible();

	// Administrators are never disabled: the action is unavailable with the reason.
	await page.goto(`/users/${aliceA.id}`);
	await settled(page, 'alice');
	await expect(page.getByText(/Administrator accounts are never disabled/)).toBeVisible();
	await expect(page.getByRole('button', { name: 'Disable account…' })).toHaveCount(0);

	// An account limited to server A sees only bob's account there.
	const username = unique('scoped');
	await adminApi.createAccount(username, 'scoped-passphrase', 'admin', [serverA.id]);
	const scoped = await anonContext.newPage();
	await signIn(scoped, username, 'scoped-passphrase');
	await settled(scoped, 'Overview');
	await scoped.goto('/users/people');
	await settled(scoped, 'People');
	await expect(scoped.getByText('Only accounts on the servers you can see are shown')).toBeVisible();
	await expect(scoped.getByRole('button', { name: 'New person' })).toHaveCount(0);
	const scopedCard = scoped.getByRole('listitem').filter({ has: scoped.getByRole('heading', { name: person, exact: true }) });
	await expect(scopedCard).toContainText('One linked account');
	await expect(scopedCard).not.toContainText(serverB.name);
	const api = await Api.forSession(scoped.request);
	expect((await api.raw('POST', '/api/v1/people', { name: 'nope' })).status()).toBe(403);
	expect((await api.raw('GET', '/api/v1/people/suggestions')).status()).toBe(403);

	// Deleting the person unlinks the accounts; nothing else is removed.
	const people = await adminApi.get<{ items: { id: number; name: string }[] }>('/api/v1/people');
	const id = people.items.find((p) => p.name === person)!.id;
	expect((await adminApi.raw('DELETE', `/api/v1/people/${id}`)).status()).toBe(200);
	expect((await adminApi.get<{ user: UserRow }>(`/api/v1/users/${bobA.id}`)).user.name).toBe('bob');
}

test('accounts with the same name on two servers become one person automatically', async ({ page, adminApi }) => {
	const a = await adminApi.addFakeServer(unique('auto-a'), 'Home auto');
	// Two servers may share a display name.
	const b = await adminApi.addFakeServer(unique('auto-b'), 'Home auto');
	const onA = await userOn(adminApi, a.id, 'bob');
	await userOn(adminApi, b.id, 'bob');
	await expect
		.poll(async () => {
			const d = await adminApi.get<{ items: { kind: string; accounts?: { server_id: number }[] }[] }>('/api/v1/people/directory');
			return d.items.some((i) => i.kind === 'person' && [a.id, b.id].every((id) => i.accounts?.some((x) => x.server_id === id)));
		}, { message: 'bob linked across both servers' })
		.toBe(true);
	await page.goto(`/users/${onA.id}`);
	await settled(page, 'bob');
	await expect(page.getByText(/Linked person/).first()).toBeVisible();
	await page.goto('/users');
	await settled(page, 'Users');
	await expect(page.getByRole('link', { name: 'bob' }).first()).toBeVisible();
});

test('users are found by name for a rule and for deleting history', async ({ page, adminApi }) => {
	const key = unique('pick');
	const server = await adminApi.addFakeServer(key, `Pick ${key}`);
	await userOn(adminApi, server.id, 'bob');

	// Picked names go into the rule's text list, each once.
	await page.goto('/notifications?tab=rules');
	await settled(page, 'Notifications');
	await page.getByRole('button', { name: 'New rule' }).click();
	const rule = page.getByRole('dialog', { name: 'New rule' });
	await rule.getByRole('radio', { name: /^Playback started/ }).check();
	const add = rule.getByRole('combobox', { name: 'Find a user to add to “Only these users”' });
	for (let i = 0; i < 2; i++) {
		await add.fill('bob');
		await rule.getByRole('option', { name: /^bob/ }).first().click();
		await expect(add).toHaveValue('');
	}
	await expect(rule.getByRole('textbox', { name: 'Only these users', exact: true })).toHaveValue('bob');
	await rule.getByRole('button', { name: 'Cancel' }).click();

	// A typed name that was not chosen never counts as "every user".
	await page.goto('/history');
	await settled(page, 'History');
	await page.getByRole('button', { name: 'Delete…' }).click();
	const del = page.getByRole('dialog', { name: 'Delete history' });
	await del.getByLabel('Server').selectOption({ label: server.name });
	const count = del.getByRole('button', { name: 'Count matching plays' });
	await expect(count).toBeEnabled();
	await del.getByRole('combobox', { name: 'User', exact: true }).fill('bo');
	await expect(count).toBeDisabled();
	await del.getByRole('option', { name: /^bob/ }).click();
	await expect(count).toBeEnabled();
	const counted = page.waitForRequest('**/api/v1/privacy/history/preview');
	await count.click();
	expect((await counted).postDataJSON().user_id).toBeGreaterThan(0);
});
