// Workflow: watch and change the API request alert of an external collector.
// The bridge folder is not set up in the test server, so its answers are mocked.

import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { expect, settled, test } from '../support/fixtures.ts';

const PATH = '**/api/v1/api-monitors/account';

function monitor(checked: string, over: object = {}) {
	return {
		available: true,
		username: 'sample-account',
		server_id: 7,
		account_id: 82,
		service_id: 301,
		config: { enabled: true, thresholds: { '5m': 1000, '1h': 5000, '24h': 20000, preview_5m: 25 }, cooldown_seconds: 21600, quiet_seconds: 600 },
		status: { checked_utc: checked, collector_healthy: true, counts: { '5m': 12, '1h': 340, '24h': 340, preview_5m: 0 }, crossed: [], coverage_seconds: 3600, full_24h_coverage: false },
		...over
	};
}
const row = (page: Page) => page.locator('[data-api-monitor-rule]');
const health = (page: Page) => page.locator('[data-collector-health]');

test('without a collector, Rules shows nothing about API requests', async ({ page }) => {
	await page.goto('/rules');
	await settled(page, 'Rules');
	await expect(page.getByRole('heading', { name: 'Automated rules' })).toBeVisible();
	await expect(page.getByText(/API request/)).toHaveCount(0);
	await page.goto('/rules/api-requests');
	await expect(page.getByText('No collector is set up')).toBeVisible();
});

test('the row in Rules tells a working collector from a dead or broken one', async ({ page }) => {
	let answer: object = monitor(new Date().toISOString());
	await page.route(PATH, (r) => r.fulfill({ json: answer }));
	await page.goto('/rules');
	await expect(row(page)).toContainText('API request volume: sample-account · service #301');
	await expect(row(page)).toContainText('On');
	await expect(row(page)).not.toContainText('Not reporting');

	answer = monitor(new Date(Date.now() - 3_600_000).toISOString());
	await page.reload();
	await expect(row(page)).toContainText('Not reporting');

	answer = monitor('', { config: undefined, status: undefined, problem: 'config.json is missing, cannot be read or is not valid' });
	await page.reload();
	await expect(row(page)).toContainText('Needs attention');
	await expect(row(page)).toContainText('config.json is missing');
	await row(page).getByRole('link', { name: /Manage/ }).click();
	await expect(page.getByRole('alert')).toContainText('config.json is missing');
	await expect(page.getByRole('button', { name: 'Save alert settings' })).toHaveCount(0);
});

test('the page recovers from a failed first load and keeps unsaved edits', async ({ page }) => {
	await page.clock.install();
	let fail = true;
	let sent: { thresholds?: Record<string, number> } = {};
	await page.route(PATH, async (r) => {
		if (fail) return r.fulfill({ status: 500, json: { error: { code: 'internal', message: 'Internal server error.' } } });
		if (r.request().method() === 'PATCH') {
			sent = r.request().postDataJSON();
			return r.fulfill({ json: monitor(new Date().toISOString(), { config: sent }) });
		}
		return r.fulfill({ json: monitor(new Date().toISOString()) });
	});
	await page.goto('/rules/api-requests');
	await expect(page.getByText('Could not load the API request monitor')).toBeVisible();
	fail = false;
	await page.clock.runFor(31_000);
	const limit = page.getByLabel('API requests in 5 minutes');
	await expect(limit).toHaveValue('1000');
	await expect(health(page)).toHaveText('Collecting');
	const { violations } = await new AxeBuilder({ page }).analyze();
	expect(violations.map((v) => v.id)).toEqual([]);

	await limit.fill('1500');
	const refreshed = page.waitForResponse(PATH);
	await page.clock.runFor(31_000);
	await refreshed;
	await expect(limit).toHaveValue('1500');
	await page.getByRole('button', { name: 'Save alert settings' }).click();
	await expect(page.getByText('Alert settings saved.')).toBeVisible();
	expect(sent.thresholds?.['5m']).toBe(1500);
});

test('an unreadable check time is not shown as healthy', async ({ page }) => {
	await page.route(PATH, (r) => r.fulfill({ json: monitor('not a time') }));
	await page.goto('/rules/api-requests');
	await expect(health(page)).toHaveText('Not reporting');
	await expect(page.getByText('Not reported').first()).toBeVisible();
	await expect(page.getByText(/NaN|Invalid Date/)).toHaveCount(0);
});
