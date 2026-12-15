// Workflow: first-run setup creates the administrator. Runs before every
// other spec and saves the administrator's signed-in state for them.

import { ADMIN, adminStatePath } from '../support/env.ts';
import { expect, test } from '../support/fixtures.ts';

test('first-run setup creates the administrator account', async ({ anonContext }) => {
	const page = await anonContext.newPage();

	const before = await page.request.get('/api/v1/setup/status');
	expect((await before.json()).setup_required).toBe(true);

	// Any page sends a fresh install to the setup wizard.
	await page.goto('/history');
	await expect(page).toHaveURL(/\/setup$/);
	await expect(page.getByRole('heading', { name: 'Create the administrator account' })).toBeVisible();

	// Client-side validation runs before anything is sent.
	await page.getByLabel('Username').fill(ADMIN.username);
	await page.getByLabel('Password', { exact: true }).fill('too-short');
	await page.getByLabel('Confirm password').fill('different');
	await page.getByRole('button', { name: 'Create account and continue' }).click();
	await expect(page.getByText('At least 10 characters.', { exact: true })).toBeVisible();
	await expect(page.getByText('The passwords do not match.')).toBeVisible();

	await page.getByLabel('Password', { exact: true }).fill(ADMIN.password);
	await page.getByLabel('Confirm password').fill(ADMIN.password);
	await page.getByRole('button', { name: 'Create account and continue' }).click();

	// The administrator is signed in and offered the server step.
	await expect(page.getByRole('heading', { name: 'Add your first media server' })).toBeVisible();
	await page.getByRole('button', { name: 'Skip for now' }).click();
	// The optional privacy step keeps the defaults when skipped.
	await expect(page.getByRole('heading', { name: 'Monitoring and privacy' })).toBeVisible();
	await page.getByRole('button', { name: 'Skip, keep the defaults' }).click();
	await expect(page.getByRole('heading', { name: 'Waywatch is ready' })).toBeVisible();
	await expect(page.getByText('No servers yet. Add one any time from Servers.')).toBeVisible();
	await page.getByRole('link', { name: 'Open the overview' }).click();

	await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
	const sidebar = page.getByRole('complementary', { name: 'Primary' });
	await expect(sidebar).toContainText(ADMIN.username);
	await expect(sidebar.getByRole('button', { name: 'Sign out' })).toBeVisible();

	// Setup is closed: the status flips, and the wizard only offers the server step.
	const after = await page.request.get('/api/v1/setup/status');
	expect((await after.json()).setup_required).toBe(false);
	const me = await (await page.request.get('/api/v1/auth/me')).json();
	expect(me.account.username).toBe(ADMIN.username);
	expect(me.account.permissions).toContain('*');

	await page.goto('/setup');
	await expect(page).toHaveURL(/\/setup$/);
	await expect(page.getByRole('heading', { name: 'Add your first media server' })).toBeVisible();

	await anonContext.storageState({ path: adminStatePath() });
});
