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

// The provider's side is covered by TestSingleSignOn; this is what people see.
test('single sign-on is offered when it is set up, and explains a failure', async ({ anonContext }) => {
	const page = await anonContext.newPage();
	await page.goto('/login');
	await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible();
	await expect(page.getByRole('link', { name: /^Sign in with/ })).toHaveCount(0);

	await page.route('**/api/v1/setup/status', (route) => route.fulfill({ json: { setup_required: false, version: 'test', sso_name: 'Example ID' } }));
	await page.goto('/login?sso=unknown&next=%2Fhistory');
	await expect(page.getByRole('alert')).toContainText('No Waywatch account belongs to this sign-in.');
	await expect(page.getByRole('link', { name: 'Sign in with Example ID' })).toHaveAttribute('href', '/api/v1/auth/oidc/start?next=%2Fhistory');
});

test('an account can be connected to single sign-on', async ({ page }) => {
	await page.route('**/api/v1/auth/oidc', (route) => route.fulfill({ json: { name: 'Example ID', linked: false } }));
	await page.route('**/api/v1/auth/oidc/link', (route) => route.fulfill({ json: { url: '/settings?tab=account&sso=taken' } }));
	await page.goto('/settings?tab=account');
	const section = page.getByRole('region', { name: 'Single sign-on' });
	await section.getByRole('button', { name: 'Connect Example ID' }).click();
	await expect(section.getByRole('alert')).toContainText('already connected to another account');
});
