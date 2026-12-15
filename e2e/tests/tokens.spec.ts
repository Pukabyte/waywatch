// Workflow: API tokens. Create one (shown once), use it, revoke it.

import { env, unique } from '../support/env.ts';
import { expect, test } from '../support/fixtures.ts';

test('an API token is shown once, works within its scopes, and stops working when revoked', async ({ page, playwright }) => {
	const name = unique('script');
	await page.goto('/settings?tab=tokens');
	const section = page.getByRole('region', { name: 'API tokens' }).last();
	await section.getByRole('button', { name: 'Create token' }).click();

	const dialog = page.getByRole('dialog', { name: 'Create API token' });
	await dialog.getByLabel('Name').fill(name);
	await dialog.getByLabel('Expires').selectOption({ label: 'In 30 days' });
	await dialog.getByRole('checkbox', { name: /^history\.view\b/ }).check();
	await dialog.getByRole('button', { name: 'Create token' }).click();

	const created = page.getByRole('dialog', { name: 'Token created' });
	await expect(created.getByText('Copy this token now', { exact: true })).toBeVisible();
	const token = (await created.locator('code').first().textContent())!.trim();
	expect(token.length).toBeGreaterThan(20);
	await created.getByRole('button', { name: 'Done' }).click();
	await expect(created).toBeHidden();

	// Only a prefix is listed afterwards; the secret is never shown or returned again.
	const row = section.getByRole('row').filter({ hasText: name });
	await expect(row).toContainText('history.view');
	await expect(page.getByText(token)).toBeHidden();
	const listed = await (await page.request.get('/api/v1/auth/tokens')).text();
	expect(listed).not.toContain(token);
	const prefix = ((await row.locator('td').nth(1).textContent()) ?? '').replace('…', '').trim();
	expect(token.startsWith(prefix)).toBe(true);

	// Use it from a client with no cookies.
	const client = await playwright.request.newContext({
		baseURL: env.url,
		extraHTTPHeaders: { Authorization: `Bearer ${token}` }
	});
	try {
		const me = await client.get('/api/v1/auth/me');
		expect(me.status()).toBe(200);
		expect((await me.json()).account.via_token).toBe(true);
		expect((await client.get('/api/v1/history')).status()).toBe(200);
		// Outside its scope.
		expect((await client.get('/api/v1/servers')).status()).toBe(403);
		expect((await client.post('/api/v1/backups')).status()).toBe(403);

		await row.getByRole('button', { name: `Revoke ${name}` }).click();
		const confirm = page.getByRole('dialog', { name: 'Revoke token?' });
		await confirm.getByRole('button', { name: 'Revoke token' }).click();
		await expect(confirm).toBeHidden();
		await expect(row).toHaveCount(0);

		expect((await client.get('/api/v1/history')).status()).toBe(401);
	} finally {
		await client.dispose();
	}
});
