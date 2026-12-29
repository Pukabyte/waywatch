// Workflow: customizing the Overview. Each test signs in as its own account,
// so layouts saved here never change what other specs see.

import AxeBuilder from '@axe-core/playwright';
import { devices, type Browser, type Page } from '@playwright/test';
import { Api } from '../support/api.ts';
import { env, unique } from '../support/env.ts';
import { expect, settled, signIn, test } from '../support/fixtures.ts';
import { recordPlays } from '../support/plays.ts';

const WCAG = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'];

async function seriousViolations(page: Page, include?: string): Promise<string[]> {
	// Colour checks during an opening transition see half-faded text; wait for
	// finite animations (spinners and skeletons repeat forever).
	await page.evaluate(() => Promise.all(document.getAnimations().filter((a) => a.effect?.getComputedTiming().iterations !== Infinity).map((a) => a.finished.catch(() => undefined))));
	let builder = new AxeBuilder({ page }).withTags(WCAG);
	if (include) builder = builder.include(include);
	const { violations } = await builder.analyze();
	return violations
		.filter((v) => v.impact === 'serious' || v.impact === 'critical')
		.map((v) => `${v.impact}: ${v.id} (${v.help}) at ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`);
}

/** Keys of the widgets on screen, in order. */
function order(page: Page): Promise<string[]> {
	return page.locator('[data-key]').evaluateAll((els) => els.map((el) => (el as HTMLElement).dataset.key ?? ''));
}

const BUILTIN = ['streams', 'viewers', 'methods', 'bandwidth', 'playing', 'recent', 'trend', 'top-movies', 'top-shows', 'servers', 'incidents', 'hosts'];

/** A fresh account with role, signed in on a new page. */
async function accountPage(browser: Browser, adminApi: Api, role: string, device = {}) {
	const username = unique(`dash-${role}`);
	const password = `${role}-passphrase-1`;
	await adminApi.createAccount(username, password, role);
	const context = await browser.newContext({ ...device, baseURL: env.url, storageState: { cookies: [], origins: [] } });
	const page = await context.newPage();
	await signIn(page, username, password);
	await settled(page, 'Overview');
	return { page, context, username, api: await Api.forSession(page.request) };
}

test('edit, add, remove, reorder from the keyboard, resize, configure, save, reload and reset', async ({ browser, adminApi, diagnostics }) => {
	const { page, context, api } = await accountPage(browser, adminApi, 'admin');
	await diagnostics.watch(context);
	expect(await order(page)).toEqual(BUILTIN);

	// Entering edit mode moves focus to the editor.
	await page.getByRole('button', { name: 'Customize' }).click();
	await expect(page.getByRole('heading', { name: 'Customizing the overview' })).toBeFocused();
	const list = page.getByRole('list', { name: 'Overview widgets' });
	await expect(list.locator(':scope > [role="listitem"]')).toHaveCount(BUILTIN.length);

	// Remove: focus moves to the next widget.
	await page.getByRole('button', { name: 'Remove Bandwidth' }).click();
	await expect(list.locator(':scope > [role="listitem"]')).toHaveCount(BUILTIN.length - 1);
	await expect(page.getByRole('button', { name: 'Move Playing now', exact: true })).toBeFocused();

	// Reorder from the keyboard: arrow keys on the handle, focus stays on it.
	const viewersHandle = page.getByRole('button', { name: 'Move Unique viewers', exact: true });
	await viewersHandle.focus();
	await page.keyboard.press('ArrowUp');
	await expect.poll(() => order(page)).toEqual(['viewers', 'streams', ...BUILTIN.slice(2).filter((k) => k !== 'bandwidth')]);
	await expect(viewersHandle).toBeFocused();
	await expect(page.getByText('Unique viewers moved to position 1 of 11.')).toBeAttached();
	await page.keyboard.press('End');
	await expect.poll(async () => (await order(page)).at(-1)).toBe('viewers');
	await page.keyboard.press('Home');
	await expect.poll(async () => (await order(page))[0]).toBe('viewers');
	// ... and the move buttons.
	await page.getByRole('button', { name: 'Move Active streams earlier' }).click();
	await expect.poll(async () => (await order(page)).slice(0, 2)).toEqual(['streams', 'viewers']);
	// It is first now, so its "earlier" button is disabled: focus goes to the handle.
	await expect(page.getByRole('button', { name: 'Move Active streams', exact: true })).toBeFocused();
	await page.getByRole('button', { name: 'Move Active streams later' }).click();
	await expect(page.getByRole('button', { name: 'Move Active streams later' })).toBeFocused();
	await expect.poll(async () => (await order(page)).slice(0, 2)).toEqual(['viewers', 'streams']);

	// Add a widget: it lands at the end and takes focus.
	await page.getByRole('button', { name: 'Add widget' }).click();
	const picker = page.getByRole('dialog', { name: 'Add a widget' });
	await picker.getByRole('button', { name: 'Add Top users' }).click();
	await expect(picker).toBeHidden();
	await expect(list.locator(':scope > [role="listitem"]')).toHaveCount(BUILTIN.length);
	await expect(page.getByRole('button', { name: 'Move Top users', exact: true })).toBeFocused();
	expect((await order(page)).at(-1)).toBe('top-users-1');

	// Resize and configure.
	await page.getByLabel('Size of Top users').selectOption({ label: 'Medium' });
	await page.getByRole('button', { name: 'Settings for Top movies' }).click();
	const settings = page.getByRole('dialog', { name: 'Top movies settings' });
	await settings.getByLabel('Period').selectOption({ label: 'Last 90 days' });
	await settings.getByLabel('Rank by').selectOption({ label: 'Viewers' });
	await settings.getByLabel('Rows').selectOption('10');
	await settings.getByRole('button', { name: 'Done' }).click();
	await expect(settings).toBeHidden();
	await expect(page.getByRole('button', { name: 'Settings for Top movies' })).toBeFocused();

	// Save: back to the view, focus on Customize.
	await page.getByRole('button', { name: 'Save', exact: true }).click();
	await expect(page.getByRole('heading', { name: 'Customizing the overview' })).toBeHidden();
	await expect(page.getByRole('button', { name: 'Customize' })).toBeFocused();
	await expect(page.getByText('Overview layout saved.')).toBeVisible();
	await expect(page.getByText('By viewers in the last 90 days.').first()).toBeVisible();

	// The layout survives a reload and is stored on the server for this account.
	const expected = ['viewers', 'streams', 'methods', 'playing', 'recent', 'trend', 'top-movies', 'top-shows', 'servers', 'incidents', 'hosts', 'top-users-1'];
	await page.reload();
	await settled(page, 'Overview');
	expect(await order(page)).toEqual(expected);
	await expect(page.getByRole('heading', { name: 'Bandwidth' })).toHaveCount(0);
	await expect(page.getByRole('heading', { name: 'Top users' })).toBeVisible();
	const saved = await api.get<{ source: string; layout: { widgets: { key: string; size: string; settings?: Record<string, unknown> }[] } }>('/api/v1/dashboard');
	expect(saved.source).toBe('account');
	expect(saved.layout.widgets.find((w) => w.key === 'top-users-1')?.size).toBe('m');
	expect(saved.layout.widgets.find((w) => w.key === 'top-movies')?.settings).toEqual({ kind: 'movie', rank: 'viewers', range: '90d', limit: 10 });
	// The administrator's own overview is untouched.
	expect((await adminApi.get<{ source: string }>('/api/v1/dashboard')).source).not.toBe('account');

	// Drag and drop with the pointer; Cancel discards it.
	await page.getByRole('button', { name: 'Customize' }).click();
	const handle = page.getByRole('button', { name: 'Move Top users', exact: true });
	await handle.scrollIntoViewIfNeeded();
	const from = (await handle.boundingBox())!;
	await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
	await page.mouse.down();
	const firstCell = page.locator('[data-key]').first();
	await firstCell.scrollIntoViewIfNeeded();
	for (let i = 0; i < 40 && (await order(page))[0] !== 'top-users-1'; i++) {
		const to = (await firstCell.boundingBox())!;
		await page.mouse.move(to.x + to.width / 2, to.y + to.height / 2, { steps: 6 });
	}
	await page.mouse.up();
	await expect.poll(async () => (await order(page))[0]).toBe('top-users-1');
	await expect(page.getByText(/^Top users moved to position 1 of 12\.$/)).toBeAttached();
	await page.getByRole('button', { name: 'Cancel', exact: true }).click();
	expect(await order(page)).toEqual(expected);

	// Reset to default.
	await page.getByRole('button', { name: 'Customize' }).click();
	await page.getByRole('button', { name: 'Reset to default' }).click();
	const confirm = page.getByRole('dialog', { name: 'Reset the overview?' });
	await confirm.getByRole('button', { name: 'Reset', exact: true }).click();
	await expect(confirm).toBeHidden();
	await expect(page.getByRole('button', { name: 'Customize' })).toBeFocused();
	await expect.poll(() => order(page)).toEqual(BUILTIN);
	expect((await api.get<{ source: string }>('/api/v1/dashboard')).source).toBe('builtin');
	expect(diagnostics.consoleErrors).toEqual([]);
	await context.close();
});

test('a restricted account sees only the widgets it may see, and nothing fails', async ({ browser, adminApi, diagnostics }) => {
	const { page, context } = await accountPage(browser, adminApi, 'viewer');
	await diagnostics.watch(context);
	// Re-load with the diagnostics attached from the start.
	await page.reload();
	await settled(page, 'Overview');

	for (const name of ['Active streams', 'Playing now', 'Recently watched', 'Plays per day', 'Top movies', 'Server status', 'Open incidents']) {
		await expect(page.getByRole('heading', { name, exact: true }), name).toBeVisible();
	}
	// The built-in layout's host widget needs infrastructure.manage.
	await expect(page.getByRole('heading', { name: 'Monitored hosts' })).toHaveCount(0);
	expect(await order(page)).toEqual(BUILTIN.filter((k) => k !== 'hosts'));

	await page.getByRole('button', { name: 'Customize' }).click();
	await expect(page.getByText('One widget you have no permission to view stays in your layout, hidden.')).toBeVisible();
	await expect(page.getByRole('button', { name: 'Set as default for everyone' })).toHaveCount(0);
	await page.getByRole('button', { name: 'Add widget' }).click();
	const picker = page.getByRole('dialog', { name: 'Add a widget' });
	await expect(picker.getByRole('button', { name: 'Add Top users' })).toBeVisible();
	for (const name of ['Add Monitored hosts', 'Add Notifications']) {
		await expect(picker.getByRole('button', { name })).toHaveCount(0);
	}
	await picker.getByRole('button', { name: 'Add Uptime' }).click();
	await expect(picker).toBeHidden();
	await page.getByRole('button', { name: 'Save', exact: true }).click();
	await expect(page.getByRole('heading', { name: 'Uptime', exact: true })).toBeVisible();

	// The hidden widget was kept in the saved layout, in its place.
	const api = await Api.forSession(page.request);
	const saved = await api.get<{ layout: { widgets: { key: string }[] } }>('/api/v1/dashboard');
	expect(saved.layout.widgets.map((w) => w.key)).toEqual([...BUILTIN, 'uptime-1']);

	// No request was refused: widgets without permission never load anything.
	await page.reload();
	await settled(page, 'Overview');
	await page.waitForFunction(() => Array.from(document.images).every((img) => img.complete));
	expect(diagnostics.consoleErrors, 'console errors').toEqual([]);
	await context.close();
});

test('an administrator default applies to accounts without their own layout', async ({ browser, adminApi }) => {
	const { page, context } = await accountPage(browser, adminApi, 'admin');
	try {
		await page.getByRole('button', { name: 'Customize' }).click();
		for (const name of ['Bandwidth', 'Unique viewers']) await page.getByRole('button', { name: `Remove ${name}` }).click();
		await page.getByRole('button', { name: 'Set as default for everyone' }).click();
		const confirm = page.getByRole('dialog', { name: 'Use this layout as the default?' });
		await confirm.getByRole('button', { name: 'Set as default' }).click();
		await expect(confirm).toBeHidden();
		await expect(page.getByText('Default overview layout saved.')).toBeVisible();
		await page.getByRole('button', { name: 'Cancel', exact: true }).click();

		const viewer = await accountPage(browser, adminApi, 'viewer');
		expect(await order(viewer.page)).toEqual(BUILTIN.filter((k) => !['bandwidth', 'viewers', 'hosts'].includes(k)));
		await viewer.context.close();

		await page.getByRole('button', { name: 'Customize' }).click();
		await page.getByRole('button', { name: 'Remove default' }).click();
		await page.getByRole('dialog', { name: 'Remove the default layout?' }).getByRole('button', { name: 'Remove default' }).click();
		await expect(page.getByText('Default overview layout removed.')).toBeVisible();
	} finally {
		await adminApi.raw('DELETE', '/api/v1/dashboard/default');
		await context.close();
	}
	expect((await adminApi.get<{ has_default: boolean }>('/api/v1/dashboard')).has_default).toBe(false);
});

test('edit mode has no serious accessibility violations', async ({ browser, adminApi }) => {
	const { page, context } = await accountPage(browser, adminApi, 'admin');
	await page.getByRole('button', { name: 'Customize' }).click();
	await expect(page.getByRole('list', { name: 'Overview widgets' })).toBeVisible();
	expect(await seriousViolations(page)).toEqual([]);

	await page.getByRole('button', { name: 'Add widget' }).click();
	await expect(page.getByRole('dialog', { name: 'Add a widget' })).toBeVisible();
	expect(await seriousViolations(page, 'dialog[open]')).toEqual([]);
	await page.keyboard.press('Escape');

	await page.getByRole('button', { name: 'Settings for Playing now' }).click();
	await expect(page.getByRole('dialog', { name: 'Playing now settings' })).toBeVisible();
	expect(await seriousViolations(page, 'dialog[open]')).toEqual([]);
	await page.keyboard.press('Escape');
	await context.close();
});

test('on a phone the overview pairs small figures, stacks the rest and can be edited by touch', async ({ browser, adminApi }) => {
	const { defaultBrowserType: _b, ...phone } = devices['Pixel 7'];
	const { page, context } = await accountPage(browser, adminApi, 'admin', phone);
	const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
	const lefts = () => page.locator('[data-key]').evaluateAll((els) => [...new Set(els.map((el) => Math.round(el.getBoundingClientRect().left)))]);
	const top = (key: string) => page.locator(`[data-key="${key}"]`).evaluate((el) => Math.round(el.getBoundingClientRect().top));
	await expect.poll(lefts).toHaveLength(2);
	expect(await top('streams')).toBe(await top('viewers'));
	await expect.poll(overflow).toBeLessThanOrEqual(0);

	await page.getByRole('button', { name: 'Customize' }).tap();
	await expect.poll(lefts).toHaveLength(1); // editing shows the plain order
	await expect.poll(overflow).toBeLessThanOrEqual(0);
	await page.getByRole('button', { name: 'Move Unique viewers earlier' }).tap();
	await expect.poll(async () => (await order(page))[0]).toBe('viewers');
	await page.getByRole('button', { name: 'Save', exact: true }).tap();
	await expect(page.getByRole('button', { name: 'Customize' })).toBeVisible();
	expect((await order(page))[0]).toBe('viewers');
	await context.close();
});

test('top shows lists several shows from one server', async ({ browser, adminApi }) => {
	// Shows are grouped by series title and have no item id; two of them on
	// one server once collided as list keys and crashed the Overview.
	const key = unique('topshows');
	const server = await adminApi.addFakeServer(key, `Shows ${key}`);
	const shows = [`E2E Show One ${key}`, `E2E Show Two ${key}`];
	await recordPlays(adminApi, server, key, [
		{ id: 'a', user: 'tess', kind: 'episode', series: shows[0], title: 'Opening', season: 1, episode: 1 },
		{ id: 'b', user: 'tess', kind: 'episode', series: shows[1], title: 'Opening', season: 1, episode: 1 }
	]);
	const { page, context } = await accountPage(browser, adminApi, 'viewer');
	const widget = page.locator('[data-key="top-shows"]');
	for (const show of shows) await expect(widget.getByText(show)).toBeVisible();
	await expect(page.getByRole('heading', { name: 'Something went wrong' })).toHaveCount(0);
	await context.close();
});
