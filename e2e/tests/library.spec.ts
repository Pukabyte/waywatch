// Library item tracking against the fake Jellyfin TEST FIXTURE: the first
// sync is a silent baseline, later syncs record additions and removals, the
// analytics tabs show the tracked items, and a scoped account sees only its
// servers. Nothing here says anything about a real Jellyfin installation.

import type { Browser } from '@playwright/test';
import { Api } from '../support/api.ts';
import { env, unique } from '../support/env.ts';
import { setLibrary, type LibraryItemSpec } from '../support/fake.ts';
import { expect, settled, signIn, test } from '../support/fixtures.ts';

interface SyncStatus {
	servers: {
		server_id: number;
		supported: boolean;
		items: number;
		complete: boolean;
		sync: { complete_passes: number; running: boolean; last_error: string; enabled: boolean };
	}[];
}

async function passes(api: Api, serverId: number): Promise<number> {
	const st = await api.get<SyncStatus>(`/api/v1/library/status?server_id=${serverId}`);
	const s = st.servers[0];
	if (s?.sync.last_error) throw new Error(s.sync.last_error);
	return s?.complete ? s.sync.complete_passes : 0;
}

/**
 * Runs complete library syncs of one server until `done` holds. A sync the
 * scheduler started before the fixture changed may finish first, so more
 * than one pass can be needed.
 */
async function syncUntil(api: Api, serverId: number, done: () => Promise<boolean>): Promise<void> {
	for (let i = 0; i < 5; i++) {
		const before = await passes(api, serverId);
		expect((await api.raw('POST', `/api/v1/library/sync/${serverId}/run`)).status()).toBe(202);
		await expect.poll(() => passes(api, serverId), { message: 'library sync pass', timeout: 60_000 }).toBeGreaterThan(before);
		if (await done()) return;
	}
	throw new Error('library sync did not reach the expected state');
}

interface Change {
	kind: string;
	title: string;
}

async function accountPage(browser: Browser, username: string, password: string) {
	const context = await browser.newContext({ baseURL: env.url, storageState: { cookies: [], origins: [] } });
	const page = await context.newPage();
	await signIn(page, username, password);
	await settled(page, 'Overview');
	return { page, context };
}

test('library sync baseline, additions, removals, analytics and scope', async ({ page, browser, adminApi }) => {
	test.setTimeout(180_000);
	const key = unique('library');
	const otherKey = unique('library-other');
	const base: LibraryItemSpec[] = [
		{ title: `Harbor Lights ${key}`, year: 2019, size_mb: 2048, genres: ['Drama'], actors: ['Ada Example'], imdb: 'tt9000001' },
		// A second copy of the same film (the fixture keys items by kind, series and title).
		{ title: `Harbor Lights ${key}`, year: 2019, size_mb: 1024, imdb: 'tt9000001', kind: 'movie', series: 'copy' },
		{ title: `Night Rail ${key}`, year: 2021, size_mb: 4096, resolution: '4k', genres: ['Thriller'] },
		{ kind: 'episode', title: 'Pilot', series: `Coastline ${key}`, season: 1, episode: 1, genres: ['Comedy'] }
	];
	await setLibrary(key, base);
	await setLibrary(otherKey, [{ title: `Other Server Film ${otherKey}`, year: 2020 }]);
	const server = await adminApi.addFakeServer(key, `Library ${key}`);
	const other = await adminApi.addFakeServer(otherKey, `Library ${otherKey}`);

	// First pass: the baseline. Nothing is recorded as added.
	await syncUntil(adminApi, server.id, async () => true);
	await syncUntil(adminApi, other.id, async () => true);
	const changes = () => adminApi.get<Change[]>(`/api/v1/library/changes?server_id=${server.id}`);
	expect(await changes()).toEqual([]);

	await page.goto('/libraries');
	await settled(page, 'Libraries');
	const row = page.getByTestId(`library-sync-${server.id}`);
	await expect(row).toContainText('Synced');
	await expect(row).toContainText('4 items tracked');

	// A new movie arrives and Night Rail disappears.
	await setLibrary(key, [...base.filter((b) => !b.title.startsWith('Night Rail')), { title: `Fresh Arrival ${key}`, year: 2026, size_mb: 512 }]);
	// Added at once; removed once missing from two complete passes in a row.
	await syncUntil(adminApi, server.id, async () => {
		const c = await changes();
		return c.some((x) => x.kind === 'added') && c.some((x) => x.kind === 'removed');
	});

	await page.goto('/libraries?tab=changes');
	await settled(page, 'Libraries');
	const list = page.getByRole('region', { name: 'Changes' });
	await expect(list.getByRole('listitem').filter({ hasText: `Fresh Arrival ${key} (2026)` })).toContainText('Added');
	await expect(list.getByRole('listitem').filter({ hasText: `Night Rail ${key} (2021)` })).toContainText('Removed');

	// Overview and items for this server.
	await page.goto(`/libraries?tab=items`);
	await settled(page, 'Libraries');
	await page.getByLabel('Title', { exact: true }).fill(`Fresh Arrival ${key}`);
	await page.getByRole('main').getByRole('button', { name: 'Search' }).click();
	const items = page.getByRole('table', { name: 'Tracked items' });
	await expect(items.getByRole('row', { name: new RegExp(`Fresh Arrival ${key}`) })).toContainText('537 MB');

	await page.goto('/libraries?tab=duplicates');
	await settled(page, 'Libraries');
	await expect(page.getByText(`Harbor Lights ${key} (2019)`).first()).toBeVisible();
	await expect(page.getByText('Same IMDb id').first()).toBeVisible();

	await page.goto('/libraries?tab=overview');
	await settled(page, 'Libraries');
	await expect(page.getByRole('heading', { name: 'Library growth' })).toBeVisible();
	await expect(page.getByRole('heading', { name: 'Storage by library' })).toBeVisible();

	// A scoped account sees only its own server's items and cannot run the other's sync.
	const username = unique('libscoped');
	const password = 'library-passphrase-1';
	await adminApi.createAccount(username, password, 'admin', [other.id]);
	const scoped = await accountPage(browser, username, password);
	try {
		const scopedApi = await Api.forSession(scoped.page.request);
		const res = await scopedApi.get<{ items: { title: string }[]; total: number }>('/api/v1/library/items?limit=200');
		expect(res.items.map((i) => i.title)).toContain(`Other Server Film ${otherKey}`);
		expect(res.items.map((i) => i.title)).not.toContain(`Fresh Arrival ${key}`);
		expect((await scopedApi.raw('POST', `/api/v1/library/sync/${server.id}/run`)).status()).toBe(404);

		await scoped.page.goto('/libraries');
		await settled(scoped.page, 'Libraries');
		await expect(scoped.page.getByTestId(`library-sync-${other.id}`)).toBeVisible();
		await expect(scoped.page.getByTestId(`library-sync-${server.id}`)).toHaveCount(0);
	} finally {
		await scoped.context.close();
	}

	// Turning the sync off is shown and refuses manual runs.
	await page.goto('/libraries');
	await settled(page, 'Libraries');
	await row.getByRole('button', { name: 'Turn off' }).click();
	await expect(row).toContainText('Off');
	await expect(row.getByRole('button', { name: 'Sync now' })).toBeDisabled();
	expect((await adminApi.raw('POST', `/api/v1/library/sync/${server.id}/run`)).status()).toBe(409);
	await row.getByRole('button', { name: 'Turn on' }).click();
	await expect(row.getByRole('button', { name: 'Turn off' })).toBeVisible();
});
