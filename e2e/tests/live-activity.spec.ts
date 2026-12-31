// Workflow: Live Activity shows sessions from a media server, follows changes
// pushed over Server-Sent Events, and History gets the play once it stops.
// The "media server" is the fake Jellyfin TEST FIXTURE; Waywatch polls it.

import AxeBuilder from '@axe-core/playwright';
import { fakeServerUrl } from '../support/api.ts';
import { unique } from '../support/env.ts';
import { commands, nearlyFinished, setSessions } from '../support/fake.ts';
import { expect, settled, test } from '../support/fixtures.ts';

const MOVIE = nearlyFinished({ id: 'movie', user: 'alice', title: 'E2E Live Movie', client: 'Jellyfin Web', device: 'Firefox' });
const EPISODE = {
	id: 'episode',
	user: 'carol',
	kind: 'episode' as const,
	series: 'E2E Live Show',
	title: 'Pilot',
	method: 'Transcode' as const,
	client: 'Jellyfin Android',
	device: 'Pixel'
};

test('live sessions update in place and finished plays reach history', async ({ page, adminApi }) => {
	const key = unique('live');
	const serverName = `Living room ${key}`;
	const server = await adminApi.addFakeServer(key, serverName);
	test.info().annotations.push({ type: 'fixture', description: 'Sessions come from the fake Jellyfin test fixture.' });

	// Like a server without title logos and backdrops: the poster and the title as text are used.
	const tried = new Set<string>();
	await page.route('**/api/v1/images/**', (r) => {
		const kind = new URL(r.request().url()).searchParams.get('kind') ?? '';
		tried.add(kind);
		return kind === 'primary' ? r.continue() : r.fulfill({ status: 404 });
	});
	await page.goto('/activity');
	await settled(page, 'Live Activity');
	await expect(page.getByText('Nothing is playing right now')).toBeVisible();
	// Marks this document: if anything below reloaded the page, the mark would be gone.
	await page.evaluate(() => ((window as unknown as { __wwNoReload: boolean }).__wwNoReload = true));

	// A session starts on the server.
	await setSessions(key, [MOVIE]);
	const movie = page.getByRole('article', { name: 'E2E Live Movie' });
	await expect(movie).toBeVisible();
	await expect(movie.getByText('Playing', { exact: true })).toBeVisible();
	await expect(movie.getByRole('heading').getByText('E2E Live Movie')).toBeVisible();
	await expect.poll(() => [...tried].sort()).toEqual(['backdrop', 'logo', 'primary']);
	await expect(movie).toContainText('alice');
	await expect(movie).toContainText('Jellyfin Web on Firefox');
	await expect(movie).toContainText(serverName);
	await expect(movie).toContainText('Direct play');
	await expect(movie.getByRole('progressbar', { name: 'Playback progress' })).toHaveAttribute('aria-valuenow', /^(9[5-9]|100)$/);
	const feed = page.getByRole('complementary', { name: 'Recent events' });
	await expect(feed).toContainText('alice started E2E Live Movie');

	// The viewer pauses: the card changes without a reload.
	await setSessions(key, [{ ...MOVIE, paused: true }]);
	await expect(movie.getByText('Paused', { exact: true })).toBeVisible();
	await expect(feed).toContainText('alice paused E2E Live Movie');

	// A second viewer starts a transcoded episode.
	await setSessions(key, [{ ...MOVIE, paused: true }, EPISODE]);
	const episode = page.getByRole('article', { name: 'E2E Live Show' });
	await expect(episode).toBeVisible();
	await expect(episode).toContainText('S01E01');
	await expect(episode).toContainText('Transcode');
	await expect(page.getByText('2 streams', { exact: true })).toBeVisible();

	// Stop the episode from Waywatch: the server is told to stop that session.
	await episode.getByRole('button', { name: 'Stop' }).click();
	const confirm = page.getByRole('dialog', { name: 'Stop this stream?' });
	await expect(confirm).toContainText('carol — E2E Live Show');
	await confirm.getByLabel(/Reason shown to the viewer/).fill('Maintenance');
	await confirm.getByRole('button', { name: 'Stop stream' }).click();
	await expect(page.getByRole('status').filter({ hasText: 'Stopped the stream for carol.' })).toBeVisible();
	await expect.poll(async () => (await commands(key)).stopped.length).toBe(1);
	await expect(episode).toBeHidden();
	await expect(page.getByText('1 stream', { exact: true })).toBeVisible();

	// Move to History inside the app (the live stream stays connected).
	await page.getByRole('complementary', { name: 'Primary' }).getByRole('link', { name: 'History' }).click();
	await settled(page, 'History');
	const rows = page.getByRole('row').filter({ hasText: serverName });
	await expect(rows).toHaveCount(0);

	// The movie ends on the server; its play appears in History by itself.
	await setSessions(key, []);
	const row = page.getByRole('row').filter({ hasText: 'E2E Live Movie' });
	await expect(row).toBeVisible();
	await expect(row).toContainText('alice');
	await expect(row).toContainText(serverName);
	await expect(row).toContainText('Completed');

	expect(await page.evaluate(() => (window as unknown as { __wwNoReload?: boolean }).__wwNoReload)).toBe(true);

	const history = await adminApi.history(server.id);
	const play = history.items.find((h) => h.title === 'E2E Live Movie');
	expect(play?.outcome).toBe('completed');
	expect(play?.play_method).toBe('direct_play');
});

test('the overview rows show the backdrop, or the poster colours without one', async ({ page, adminApi }) => {
	const key = unique('rows');
	await adminApi.addFakeServer(key, `Row server ${key}`);
	await setSessions(key, [EPISODE]);
	const row = page.locator('[data-key="playing"]').getByRole('listitem').filter({ hasText: `Row server ${key}` });
	const backdrop = row.locator('img[src*="kind=backdrop"]');

	await page.goto('/');
	await settled(page, 'Overview');
	await expect(row).toContainText(/\d+m left/);
	await expect(backdrop).toHaveJSProperty('complete', true);

	await page.route('**/api/v1/images/**kind=backdrop**', (r) => r.fulfill({ status: 404 }));
	await page.reload();
	await expect(row).toContainText('carol');
	await expect(backdrop).toHaveCount(0);
	await expect(row.locator('img')).toHaveCount(2);

	await setSessions(key, []);
});

test('the list view shows every stream as a row and is remembered', async ({ page, adminApi }) => {
	const key = unique('list');
	await adminApi.addFakeServer(key, `List server ${key}`);
	await setSessions(key, [MOVIE, EPISODE]);
	await page.goto('/activity');
	await settled(page, 'Live Activity');
	await page.getByRole('button', { name: 'List', exact: true }).click();
	await page.reload();
	await expect(page.getByRole('button', { name: 'List', exact: true })).toHaveAttribute('aria-pressed', 'true');

	const row = page.getByRole('listitem', { name: 'E2E Live Show' }).filter({ hasText: `List server ${key}` });
	await expect(row).toContainText('carol');
	await expect(row).toContainText('Pixel');
	await expect(row).toContainText(`List server ${key}`);
	await expect(row).toContainText('Transcode');
	await expect(row.getByRole('button', { name: 'Stop' })).toHaveCount(0);

	await row.getByRole('button', { name: 'E2E Live Show' }).click();
	await expect(row.getByRole('heading', { name: 'Transcoder' })).toBeVisible();
	await row.getByText('All details').click();
	await expect(row.getByText('Session ID')).toBeVisible();
	const { violations } = await new AxeBuilder({ page }).include('main').analyze();
	expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([]);

	await row.getByRole('button', { name: 'Stop' }).click();
	await expect(page.getByRole('dialog', { name: 'Stop this stream?' })).toContainText('carol — E2E Live Show');
	await setSessions(key, []);
});

test('stream slots compare the running streams with the limits of a server', async ({ page, adminApi }) => {
	const key = unique('slots');
	const name = `Slots ${key}`;
	const server = await adminApi.addFakeServer(key, name);
	await adminApi.json('PATCH', `/api/v1/servers/${server.id}`, { name, url: fakeServerUrl(key), max_streams: 3, max_video_transcodes: 1 });
	await setSessions(key, [MOVIE, EPISODE]);
	await page.route('**/api/v1/dashboard', (r) =>
		r.fulfill({ json: { layout: { version: 1, widgets: [{ key: 'slots', type: 'stream-slots', size: 'l' }] }, source: 'user', updated_at: null, has_default: false } })
	);
	await page.goto('/');
	await settled(page, 'Overview');

	const widget = page.locator('[data-key="slots"]');
	const mine = widget.getByRole('button', { name: new RegExp(name) });
	await expect(mine).toContainText('2 / 3');
	await expect(mine).toContainText(/Video transcodes\s*[01] \/ 1/);
	await expect(widget.getByText(`1 stream slot left on ${name}`)).toBeVisible();
	await mine.click();
	await expect(mine).toHaveAttribute('aria-pressed', 'true');
	await expect(widget.getByRole('heading', { name: `Playing on ${name}` })).toBeVisible();
	await expect(widget.getByRole('link', { name: 'E2E Live Movie' })).toBeVisible();
	const { violations } = await new AxeBuilder({ page }).include('[data-key="slots"]').analyze();
	expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id} ${v.nodes[0]?.html}`)).toEqual([]);

	await setSessions(key, []);
});
