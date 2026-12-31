// Workflow: two-factor enrollment, then signing in with a code. Codes are
// generated in the test from the enrolled secret (RFC 6238).

import { unique } from '../support/env.ts';
import { expect, signIn, signOut, test } from '../support/fixtures.ts';
import { secretFromOtpauth, stepAt, totpCode } from '../support/totp.ts';

test('enrolling an authenticator and signing in with a code', async ({ adminApi, anonContext }) => {
	const username = unique('totp');
	const password = 'totp-user-passphrase';
	await adminApi.createAccount(username, password, 'viewer');

	const page = await anonContext.newPage();
	await signIn(page, username, password);
	await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();

	await page.goto('/settings?tab=account');
	const twoFactor = page.getByRole('region', { name: 'Two-factor authentication' });
	await expect(twoFactor.getByText('Off', { exact: true })).toBeVisible();
	await twoFactor.getByRole('button', { name: 'Enable two-factor' }).click();

	const otpauth = await twoFactor.getByRole('link', { name: /^otpauth:\/\/totp\// }).getAttribute('href');
	const secret = secretFromOtpauth(otpauth!);
	expect(secret).toMatch(/^[A-Z2-7]+=*$/);

	// A wrong code is rejected and two-factor stays off.
	const enrollStep = stepAt(Date.now());
	const wrong = String((Number(totpCode(secret, enrollStep)) + 1) % 1_000_000).padStart(6, '0');
	await twoFactor.getByLabel('Verification code').fill(wrong);
	await twoFactor.getByRole('button', { name: 'Turn on' }).click();
	await expect(twoFactor.getByRole('alert')).toContainText('not valid');

	await twoFactor.getByLabel('Verification code').fill(totpCode(secret, enrollStep));
	await twoFactor.getByRole('button', { name: 'Turn on' }).click();
	await expect(twoFactor.getByText('Save your recovery codes now')).toBeVisible();
	await expect(twoFactor.getByRole('list', { name: 'Recovery codes' }).getByRole('listitem')).toHaveCount(10);
	await expect(twoFactor.getByText('On', { exact: true })).toBeVisible();

	await signOut(page);

	// The password alone is no longer enough.
	await signIn(page, username, password);
	await expect(page.getByRole('heading', { name: 'Two-factor verification' })).toBeVisible();
	const pending = await page.request.get('/api/v1/history');
	expect(pending.status()).toBe(401);
	await page.goto('/login?step=mfa'); // opened again, as after single sign-on
	await expect(page.getByRole('heading', { name: 'Two-factor verification' })).toBeVisible();

	// Codes are single use, so sign in with a step after the enrollment code's
	// (Waywatch accepts one step of clock skew either way).
	const step = Math.max(stepAt(Date.now()), enrollStep + 1);
	await page.getByLabel('Verification code').fill(totpCode(secret, step));
	await page.getByRole('button', { name: 'Verify' }).click();

	await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
	const me = await (await page.request.get('/api/v1/auth/me')).json();
	expect(me.account.username).toBe(username);
	expect(me.account.totp_enabled).toBe(true);
	expect(me.account.mfa_pending ?? false).toBe(false);
});
