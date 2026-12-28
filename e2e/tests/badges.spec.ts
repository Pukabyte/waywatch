// Quality badges on a live stream. The pack's answers are stubbed: a real pack
// lives on the internet, and reading one is covered by internal/badges.

import { setSessions } from '../support/fake.ts';
import { unique } from '../support/env.ts';
import { expect, settled, test } from '../support/fixtures.ts';

test('a pack’s badges show on a stream, and a refused address says why', async ({ page, adminApi }) => {
	const key = unique('badges');
	const server = await adminApi.addFakeServer(key, `Badges ${key}`);
	const title = `Badge Film ${key}`;
	await setSessions(key, [{ id: 'b', user: 'viewer', title, file: `/secret/${key}/Badge.Film.2024.1080p.WEB-DL.Atmos.H.264-GRP.mkv` }]);
	await expect.poll(() => adminApi.liveTitles(server.id), { timeout: 30_000 }).toEqual([title]);

	const asked: URLSearchParams[] = [];
	await page.route(/\/api\/v1\/badges(\?|$)/, (route) => {
		const q = new URL(route.request().url()).searchParams;
		if (q.size) asked.push(q);
		return route.fulfill({
			json: { rev: 'r1', items: q.get('release') ? [{ name: 'WEB-DL', fill: '#1e88e5ff', color: '#ffffff' }, { name: 'Atmos', image: '/api/v1/badges/images/r1/1' }] : [] }
		});
	});
	await page.goto('/activity');
	const list = page.getByRole('article', { name: title }).getByRole('list', { name: 'Quality' });
	// The second badge's image does not exist, so its name takes over.
	await expect(list.getByRole('listitem')).toHaveText(['WEB-DL', 'Atmos']);
	const q = asked.find((a) => a.get('release'))!;
	expect(Object.fromEntries(q)).toMatchObject({ resolution: '1080p', video: 'h264', audio: 'aac', release: '1080p.WEB-DL.Atmos.H.264-GRP' });
	expect(asked.map(String).join()).not.toContain('secret');
	await setSessions(key, []);

	await page.goto('/settings?tab=appearance');
	await settled(page, 'Settings');
	await page.getByLabel('Badge pack address').fill('http://example.test/pack.json');
	await page.getByRole('region', { name: 'Appearance' }).getByRole('button', { name: 'Save' }).click();
	await expect(page.getByText('The address must start with https://')).toBeVisible();
});
