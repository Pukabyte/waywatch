// Workflow: the API reference. It lists the server's endpoints from the
// OpenAPI document, only those the account can use unless asked otherwise,
// tries GET requests directly, and sends anything else only after an explicit
// switch and a confirmation, with secrets hidden in the response.

import AxeBuilder from '@axe-core/playwright';
import { unique } from '../support/env.ts';
import { expect, settled, signIn, test } from '../support/fixtures.ts';
import type { Page } from '@playwright/test';

function operation(page: Page, method: string, path: string) {
	return page.locator(`li[data-op="${method} ${path}"]`);
}

test('an administrator browses the reference and tries requests', async ({ page }) => {
	await page.goto('/settings?tab=about');
	await page.getByRole('link', { name: 'API reference' }).click();
	await settled(page, 'API reference');

	await page.getByLabel('Search endpoints').fill('/api/v1/servers');
	const list = operation(page, 'GET', '/api/v1/servers');
	await expect(list).toBeVisible();
	await list.locator('summary').first().click();
	await expect(list).toContainText('Requires servers.view');
	await expect(list).toContainText('servers.Server[]');
	await list.getByRole('button', { name: 'Send GET' }).click();
	const body = list.getByRole('region', { name: 'Response body' });
	await expect(list.getByText('HTTP 200')).toBeVisible();
	await expect(body).toContainText('"servers"');

	// An expanded operation with its schema, form and response is accessible.
	const { violations } = await new AxeBuilder({ page })
		.withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
		.include('li[data-op="GET /api/v1/servers"]')
		.analyze();
	expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([]);

	// Path parameters are required before anything is sent.
	const one = operation(page, 'GET', '/api/v1/servers/{id}');
	await one.locator('summary').first().click();
	await one.getByRole('button', { name: 'Send GET' }).click();
	await expect(one.getByText('Fill in the path parameter id.')).toBeVisible();

	// Requests that change data: disabled until the switch is on, then confirmed.
	await page.getByLabel('Search endpoints').fill('/api/v1/auth/tokens');
	const create = operation(page, 'POST', '/api/v1/auth/tokens');
	await create.locator('summary').first().click();
	await expect(create.getByRole('button', { name: 'Send POST' })).toBeDisabled();
	await page.getByLabel('Allow requests that change data').check();
	const name = unique('docs');
	await create.getByLabel('Request body (JSON)').fill(JSON.stringify({ name, scopes: ['stats.view'], ttl_days: 1 }));
	await create.getByRole('button', { name: 'Send POST' }).click();
	const confirm = page.getByRole('dialog', { name: 'Send this request?' });
	await confirm.getByRole('button', { name: 'Cancel' }).click();
	await expect(confirm).toBeHidden();
	await expect(create.getByText('HTTP 201')).toHaveCount(0);

	await create.getByRole('button', { name: 'Send POST' }).click();
	await confirm.getByRole('button', { name: 'Send POST' }).click();
	await expect(create.getByText('HTTP 201')).toBeVisible();
	const shown = (await create.getByRole('region', { name: 'Response body' }).textContent()) ?? '';
	expect(shown).toContain('[hidden]');
	expect(shown).not.toMatch(/wwt_[A-Za-z0-9_-]{8,}/);

	// Clean up the token through the API.
	const tokens = (await (await page.request.get('/api/v1/auth/tokens')).json()) as { tokens: { id: number; name: string }[] };
	const made = tokens.tokens.find((t) => t.name === name);
	expect(made).toBeTruthy();
	const me = (await (await page.request.get('/api/v1/auth/me')).json()) as { csrf_token: string };
	const del = await page.request.delete(`/api/v1/auth/tokens/${made!.id}`, { headers: { 'X-CSRF-Token': me.csrf_token } });
	expect(del.status()).toBe(200);
});

test('a viewer only sees the endpoints the account can use', async ({ adminApi, anonContext }) => {
	const username = unique('apiviewer');
	const password = 'viewer-passphrase';
	await adminApi.createAccount(username, password, 'viewer');
	const page = await anonContext.newPage();
	await signIn(page, username, password);
	await settled(page, 'Overview');
	await page.goto('/api-docs');
	await settled(page, 'API reference');

	await expect(operation(page, 'GET', '/api/v1/history')).toBeVisible();
	await expect(operation(page, 'POST', '/api/v1/backups')).toHaveCount(0);
	await expect(operation(page, 'POST', '/api/v1/agent/report')).toHaveCount(0);

	await page.getByLabel('Also show endpoints my account cannot use').check();
	const backups = operation(page, 'POST', '/api/v1/backups');
	await expect(backups).toContainText('Not available to you');
	await backups.locator('summary').first().click();
	await expect(backups).toContainText('Requires settings.manage');
	await expect(backups.getByRole('button', { name: /^Send/ })).toHaveCount(0);
});
