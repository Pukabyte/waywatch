// Workflow: search and filter history, and export it.

import fs from 'node:fs';
import { unique } from '../support/env.ts';
import { expect, settled, test } from '../support/fixtures.ts';
import { recordPlays } from '../support/plays.ts';

const MOVIE_TITLE = 'E2E History Movie';
const SHOW_TITLE = 'E2E History Show';

test.describe('history', () => {
	test.beforeAll(async ({ adminApi: api }) => {
		const key = unique('history');
		const server = await api.addFakeServer(key, `Archive ${key}`);
		await recordPlays(api, server, key, [
			{ id: 'm', user: 'harriet', title: MOVIE_TITLE, device: 'Firefox' },
			{ id: 'e', user: 'hugo', kind: 'episode', series: SHOW_TITLE, title: 'Finale', season: 2, episode: 10, method: 'Transcode', device: 'Living Room TV' }
		]);
	});

	test('search and filters narrow the list', async ({ page }) => {
		await page.goto('/history');
		await settled(page, 'History');
		const rows = page.getByRole('row').filter({ hasText: 'E2E History' });
		const movie = page.getByRole('row').filter({ hasText: MOVIE_TITLE });
		const show = page.getByRole('row').filter({ hasText: SHOW_TITLE });

		const search = page.getByRole('searchbox', { name: 'Search' });
		await search.fill('E2E History');
		await expect(page).toHaveURL(/[?&]q=E2E\+History/);
		await expect(rows).toHaveCount(2);
		await expect(show).toContainText('S02E10 · Finale');
		await expect(show).toContainText('Transcode');
		await expect(movie).toContainText('Direct play');

		// Search also matches the user name.
		await search.fill('hugo');
		await expect(rows).toHaveCount(1);
		await expect(show).toBeVisible();

		await search.fill('E2E History');
		await expect(rows).toHaveCount(2);
		await page.getByLabel('Method').selectOption({ label: 'Transcode' });
		await expect(page).toHaveURL(/[?&]method=transcode/);
		await expect(rows).toHaveCount(1);
		await expect(show).toBeVisible();

		await page.getByLabel('Type').selectOption({ label: 'Movies' });
		await expect(page.getByText('No plays match these filters')).toBeVisible();

		await page.getByLabel('Method').selectOption({ label: 'All' });
		await expect(rows).toHaveCount(1);
		await expect(movie).toBeVisible();

		await page.getByRole('button', { name: 'Clear filters' }).click();
		await expect(page).toHaveURL(/\/history$/);
		await expect(search).toHaveValue('');
		await expect(rows).toHaveCount(2);

		// Short attempts are listed apart from plays.
		await page.getByLabel('Show', { exact: true }).selectOption({ label: 'Short attempts' });
		await expect(page).toHaveURL(/[?&]short=1/);
		await expect(page.getByText('are not counted as plays')).toBeVisible();
		await expect(rows).toHaveCount(0);
	});

	test('export downloads the filtered list as CSV and JSON', async ({ page }) => {
		await page.goto('/history?q=E2E+History&method=transcode');
		await settled(page, 'History');
		await expect(page.getByRole('row').filter({ hasText: 'E2E History' })).toHaveCount(1);

		const csvDownload = page.waitForEvent('download');
		await page.getByRole('link', { name: 'CSV' }).click();
		const csv = await csvDownload;
		expect(csv.suggestedFilename()).toMatch(/^waywatch-history-\d{8}-\d{6}\.csv$/);
		const csvText = fs.readFileSync((await csv.path())!, 'utf-8');
		const lines = csvText.trim().split(/\r?\n/);
		expect(lines[0]).toContain('title');
		expect(lines).toHaveLength(2); // header + the one transcoded play
		expect(lines[1]).toContain(SHOW_TITLE);
		expect(lines[1]).toContain('Finale');
		expect(lines[1]).toContain('transcode');
		expect(csvText).not.toContain(MOVIE_TITLE);

		const jsonDownload = page.waitForEvent('download');
		await page.getByRole('link', { name: 'JSON' }).click();
		const json = await jsonDownload;
		expect(json.suggestedFilename()).toMatch(/\.json$/);
		const doc = JSON.parse(fs.readFileSync((await json.path())!, 'utf-8'));
		expect(doc.format).toBe('waywatch.history.v1');
		expect(doc.items).toHaveLength(1);
		expect(doc.items[0]).toMatchObject({ series_title: SHOW_TITLE, title: 'Finale', play_method: 'transcode', user_name: 'hugo' });
	});
});
