// Workflow: sign in, sign out, and a wrong password.

import { ADMIN, expect, signIn, signOut, test } from '../support/fixtures.ts';

test.describe('signing in and out', () => {
	test('a wrong password is refused with an error and no session', async ({ anonContext }) => {
		const page = await anonContext.newPage();
		await signIn(page, ADMIN.username, 'not-the-right-password');

		await expect(page.getByRole('alert')).toContainText('Invalid username or password.');
		await expect(page).toHaveURL(/\/login$/);
		await expect(page.getByRole('heading', { name: 'Sign in to Waywatch' })).toBeVisible();
		expect((await page.request.get('/api/v1/auth/me')).status()).toBe(401);
	});

	test('signing in returns to the requested page and signing out ends the session', async ({ anonContext }) => {
		const page = await anonContext.newPage();

		// A protected page sends an anonymous visitor to the login form, remembering where they were going.
		await page.goto('/history');
		await expect(page).toHaveURL(/\/login\?next=%2Fhistory$/);

		await page.getByLabel('Username').fill(ADMIN.username);
		await page.getByLabel('Password').fill(ADMIN.password);
		await page.getByRole('button', { name: 'Sign in' }).click();
		await expect(page).toHaveURL(/\/history$/);
		await expect(page.getByRole('heading', { level: 1, name: 'History' })).toBeVisible();
		expect((await page.request.get('/api/v1/auth/me')).status()).toBe(200);

		await signOut(page);
		await expect(page.getByRole('heading', { name: 'Sign in to Waywatch' })).toBeVisible();
		expect((await page.request.get('/api/v1/auth/me')).status()).toBe(401);

		// The old session cookie no longer opens the app.
		await page.goto('/settings');
		await expect(page).toHaveURL(/\/login\?next=%2Fsettings$/);
	});
});
