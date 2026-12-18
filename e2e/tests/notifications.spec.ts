// Workflow: an in-app channel and a rule; a test message and a real playback
// event both arrive under the header bell and in the inbox.

import AxeBuilder from '@axe-core/playwright';
import { unique } from '../support/env.ts';
import { setSessions } from '../support/fake.ts';
import { expect, settled, test } from '../support/fixtures.ts';

test('in-app channel, test message, rule and bell', async ({ page, adminApi }) => {
	const channel = unique('inbox');
	const rule = unique('started');
	const unread = page.getByRole('button', { name: /^Notifications, \d+ unread$/ });
	const allRead = page.getByRole('button', { name: 'Notifications', exact: true });
	const panel = page.getByRole('region', { name: 'Notifications', exact: true });

	// Channel.
	await page.goto('/notifications?tab=channels');
	await settled(page, 'Notifications');
	await page.getByRole('button', { name: 'New channel' }).click();
	const editor = page.getByRole('dialog', { name: 'New channel' });
	await editor.getByRole('radio', { name: 'In-app', exact: true }).check();
	await editor.getByLabel('Name').fill(channel);
	await editor.getByRole('button', { name: 'Create channel' }).click();
	await expect(editor).toBeHidden();
	const row = page.getByRole('row').filter({ hasText: channel });
	await expect(row).toContainText('In-app');
	await expect(row.getByRole('switch', { name: `Channel ${channel} enabled` })).toBeChecked();

	// Test message.
	await row.getByRole('button', { name: `Send test to ${channel}` }).click();
	const tester = page.getByRole('dialog', { name: 'Send a test message' });
	await tester.getByRole('button', { name: 'Send test' }).click();
	await expect(tester.getByText('Delivered', { exact: true })).toBeVisible();
	await expect(tester).toContainText('It appears under the bell in the header.');
	await tester.getByRole('button', { name: 'Close', exact: true }).last().click();
	await expect(tester).toBeHidden();

	await expect(unread).toBeVisible();
	await unread.click();
	const testItem = panel.getByRole('listitem').filter({ hasText: 'Waywatch test notification' });
	await expect(testItem).toContainText('Unread:');
	await expect(testItem.getByText('Test', { exact: true })).toBeVisible();
	await panel.getByRole('button', { name: 'Mark all read' }).click();
	await expect(allRead).toBeVisible();
	await allRead.click();
	await expect(panel).toBeHidden();

	// Rule: playback started → the in-app channel.
	await page.getByRole('navigation', { name: 'Notification sections' }).getByRole('link', { name: 'Rules' }).click();
	await page.getByRole('button', { name: 'New rule' }).click();
	const ruleEditor = page.getByRole('dialog', { name: 'New rule' });
	await ruleEditor.getByLabel('Name').fill(rule);
	await ruleEditor.getByRole('radio', { name: /^Playback started/ }).check();
	await ruleEditor.getByRole('checkbox', { name: new RegExp(`^${channel}`) }).check();
	await ruleEditor.getByRole('button', { name: 'Create rule' }).click();
	await expect(ruleEditor).toBeHidden();
	await expect(page.getByRole('row').filter({ hasText: rule })).toContainText('Playback started');

	// A real playback on a monitored server triggers the rule.
	const key = unique('notify');
	await adminApi.addFakeServer(key, `Cinema ${key}`);
	await setSessions(key, [{ id: 'n', user: 'alice', title: 'E2E Notify Movie' }]);
	await expect(unread).toBeVisible({ timeout: 30_000 });
	await unread.click();
	const playItem = panel.getByRole('listitem').filter({ hasText: 'Playback started: E2E Notify Movie' });
	await expect(playItem).toBeVisible();
	await expect(playItem).toContainText('alice started E2E Notify Movie');

	await panel.getByRole('link', { name: 'Open notifications' }).click();
	await expect(page).toHaveURL(/tab=inbox/);
	await expect(page.getByRole('region', { name: 'Inbox' }).last().getByRole('listitem').filter({ hasText: 'Playback started: E2E Notify Movie' })).toBeVisible();

	await setSessions(key, []);
});

// Browser push. Chromium's real PushManager would register with Google's push
// service, which an offline test run cannot (and should not) reach, and
// headless Chromium reports Notification.permission as "denied" even after
// grantPermissions because it has no notification UI. So this test reports
// the permission as granted and replaces PushManager.subscribe/getSubscription
// in the page with a
// stand-in that returns a browser-shaped subscription: a real P-256 key pair
// from WebCrypto, a random auth secret and an endpoint on the reserved
// .invalid domain, kept in localStorage so it survives a reload. Nothing in
// Waywatch changes for the test; encryption and delivery to a push service
// are covered by the Go tests (internal/notify/push_test.go), which decrypt
// every message as a browser would.
const fakePushManager = () => {
	const KEY = 'e2e.push-subscription';
	const enc = (b: Uint8Array) => btoa(String.fromCharCode(...b)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
	const dec = (s: string) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
	interface Rec {
		endpoint: string;
		p256dh: string;
		auth: string;
		appKey: string;
	}
	const wrap = (rec: Rec) => ({
		endpoint: rec.endpoint,
		expirationTime: null,
		options: { userVisibleOnly: true, applicationServerKey: dec(rec.appKey).buffer },
		toJSON: () => ({ endpoint: rec.endpoint, expirationTime: null, keys: { p256dh: rec.p256dh, auth: rec.auth } }),
		unsubscribe: async () => {
			localStorage.removeItem(KEY);
			return true;
		}
	});
	Object.defineProperty(Notification, 'permission', { get: () => 'granted', configurable: true });
	Notification.requestPermission = async () => 'granted';
	PushManager.prototype.subscribe = async function (opts?: PushSubscriptionOptionsInit) {
		if (Notification.permission !== 'granted') throw new DOMException('Permission denied', 'NotAllowedError');
		const pair = await crypto.subtle.generateKey({ name: 'ECDH', namedCurve: 'P-256' }, true, ['deriveBits']);
		const raw = new Uint8Array(await crypto.subtle.exportKey('raw', pair.publicKey));
		const appKey = new Uint8Array(opts!.applicationServerKey as ArrayBuffer);
		const rec: Rec = {
			endpoint: `https://push.example.invalid/e2e/${crypto.randomUUID()}`,
			p256dh: enc(raw),
			auth: enc(crypto.getRandomValues(new Uint8Array(16))),
			appKey: enc(appKey)
		};
		localStorage.setItem(KEY, JSON.stringify(rec));
		return wrap(rec) as unknown as PushSubscription;
	};
	PushManager.prototype.getSubscription = async function () {
		const raw = localStorage.getItem(KEY);
		return raw ? (wrap(JSON.parse(raw) as Rec) as unknown as PushSubscription) : null;
	};
};

test('browser push channel and turning notifications on for this device', async ({ page, context, adminApi, baseURL }) => {
	const channel = unique('browsers');
	await context.grantPermissions(['notifications'], { origin: baseURL });
	await context.addInitScript(fakePushManager);

	// Until an administrator creates the channel, nobody can subscribe.
	await page.goto('/notifications?tab=inbox');
	await settled(page, 'Notifications');
	const section = page.getByRole('region', { name: 'Browser notifications' });
	const channels = await adminApi.get<{ channels: { kind: string }[] }>('/api/v1/notifications/channels');
	if (!channels.channels.some((c) => c.kind === 'browser_push')) {
		await expect(section).toContainText('No Browser push channel has been set up.');
	}

	// Channel.
	await page.goto('/notifications?tab=channels');
	await settled(page, 'Notifications');
	await page.getByRole('button', { name: 'New channel' }).click();
	const editor = page.getByRole('dialog', { name: 'New channel' });
	await editor.getByRole('radio', { name: 'Browser push', exact: true }).check();
	await editor.getByLabel('Name').fill(channel);
	await editor.getByRole('button', { name: 'Create channel' }).click();
	await expect(editor.getByText('Required.')).toBeVisible();
	await editor.getByLabel(/^Subject/).fill('mailto:ops@example.com');
	await editor.getByRole('button', { name: 'Create channel' }).click();
	await expect(editor).toBeHidden();
	const row = page.getByRole('row').filter({ hasText: channel });
	await expect(row).toContainText('Browser push');

	// This device.
	await page.goto('/notifications?tab=inbox');
	await settled(page, 'Notifications');
	const state = section.getByTestId('push-state');
	await expect(state).toHaveText(/Off for this device/);
	await section.getByRole('button', { name: 'Enable browser notifications on this device' }).click();
	await expect(state).toHaveText(/On for this device \(Chrome on /);
	const device = section.getByRole('listitem').filter({ hasText: 'This device' });
	await expect(device).toContainText('Through push.example.invalid');

	const status = await adminApi.get<{ available: boolean; devices: { push_service: string }[] }>('/api/v1/notifications/push');
	expect(status.available).toBe(true);
	expect(status.devices.map((d) => d.push_service)).toContain('push.example.invalid');

	// The state survives a reload: the browser's subscription matches the server's record.
	await page.reload();
	await settled(page, 'Notifications');
	await expect(state).toHaveText(/On for this device/);

	// Turning it off removes the server's record too.
	await section.getByRole('button', { name: 'Turn off on this device' }).click();
	await expect(state).toHaveText(/Off for this device/);
	await expect(section.getByRole('listitem')).toHaveCount(0);
	const after = await adminApi.get<{ devices: unknown[] }>('/api/v1/notifications/push');
	expect(after.devices).toEqual([]);
});

test('infrastructure trigger: thresholds, hold time and server routing note', async ({ page }) => {
	const channel = unique('infra-inbox');
	const rule = unique('cpu');

	await page.goto('/notifications?tab=channels');
	await settled(page, 'Notifications');
	await page.getByRole('button', { name: 'New channel' }).click();
	const editor = page.getByRole('dialog', { name: 'New channel' });
	await editor.getByRole('radio', { name: 'In-app', exact: true }).check();
	await editor.getByLabel('Name').fill(channel);
	await editor.getByRole('button', { name: 'Create channel' }).click();
	await expect(editor).toBeHidden();

	await page.getByRole('navigation', { name: 'Notification sections' }).getByRole('link', { name: 'Rules' }).click();
	await page.getByRole('button', { name: 'New rule' }).click();
	const ruleEditor = page.getByRole('dialog', { name: 'New rule' });
	await ruleEditor.getByLabel('Name').fill(rule);
	await ruleEditor.getByRole('radio', { name: /^High CPU utilization/ }).check();
	await expect(ruleEditor.getByText('Infrastructure alerts are routed by the media server')).toBeVisible();
	const { violations } = await new AxeBuilder({ page }).include('dialog[open]').withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze();
	expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([]);
	await ruleEditor.getByLabel('At or above (%)').fill('150');
	await ruleEditor.getByRole('checkbox', { name: new RegExp(`^${channel}`) }).check();
	await ruleEditor.getByRole('button', { name: 'Create rule' }).click();
	await expect(ruleEditor.getByText('Enter a percentage from 1 to 100, or leave blank.')).toBeVisible();
	await ruleEditor.getByLabel('At or above (%)').fill('85');
	await ruleEditor.getByLabel('Hold for (minutes)').fill('5');
	await ruleEditor.getByRole('button', { name: 'Create rule' }).click();
	await expect(ruleEditor).toBeHidden();
	await expect(page.getByRole('row').filter({ hasText: rule })).toContainText('High CPU utilization');
});

test('temperature, network and container triggers: their own fields and validation', async ({ page, adminApi }) => {
	const channel = unique('infra2-inbox');
	const hot = unique('hot');
	const errs = unique('nic-errors');

	await page.goto('/notifications?tab=channels');
	await settled(page, 'Notifications');
	await page.getByRole('button', { name: 'New channel' }).click();
	const editor = page.getByRole('dialog', { name: 'New channel' });
	await editor.getByRole('radio', { name: 'In-app', exact: true }).check();
	await editor.getByLabel('Name').fill(channel);
	await editor.getByRole('button', { name: 'Create channel' }).click();
	await expect(editor).toBeHidden();

	await page.getByRole('navigation', { name: 'Notification sections' }).getByRole('link', { name: 'Rules' }).click();
	await page.getByRole('button', { name: 'New rule' }).click();
	let ruleEditor = page.getByRole('dialog', { name: 'New rule' });
	// Container state needs the container runtime, which the agent does not query.
	await expect(ruleEditor.getByRole('radio', { name: /^Container stopped, restarting or unhealthy/ })).toBeDisabled();
	await ruleEditor.getByLabel('Name').fill(hot);
	await ruleEditor.getByRole('radio', { name: /^High temperature/ }).check();
	await expect(ruleEditor.getByLabel('At or above (%)')).toHaveCount(0);
	const { violations } = await new AxeBuilder({ page }).include('dialog[open]').withTags(['wcag2a', 'wcag2aa', 'wcag21aa', 'wcag22aa']).analyze();
	expect(violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => v.id)).toEqual([]);
	await ruleEditor.getByLabel('At or above (°C)').fill('200');
	await ruleEditor.getByRole('checkbox', { name: new RegExp(`^${channel}`) }).check();
	await ruleEditor.getByRole('button', { name: 'Create rule' }).click();
	await expect(ruleEditor.getByText('Enter °C from 1 to 150, or leave blank.')).toBeVisible();
	await ruleEditor.getByLabel('At or above (°C)').fill('80');
	await ruleEditor.getByLabel('Re-arm margin').fill('5');
	await ruleEditor.getByRole('checkbox', { name: 'GPUs', exact: true }).check();
	await ruleEditor.getByLabel('Only these sensors').fill('GPU 0');
	await ruleEditor.getByLabel('Hold for (minutes)').fill('2');
	await ruleEditor.getByRole('button', { name: 'Create rule' }).click();
	await expect(ruleEditor).toBeHidden();
	await expect(page.getByRole('row').filter({ hasText: hot })).toContainText('High temperature');

	await page.getByRole('button', { name: 'New rule' }).click();
	ruleEditor = page.getByRole('dialog', { name: 'New rule' });
	await ruleEditor.getByLabel('Name').fill(errs);
	await ruleEditor.getByRole('radio', { name: /^Network interface errors/ }).check();
	await ruleEditor.getByLabel('Errors per minute at or above').fill('0.5');
	await ruleEditor.getByRole('checkbox', { name: 'Received', exact: true }).check();
	await ruleEditor.getByLabel('Only these interfaces').fill('eth0');
	await ruleEditor.getByRole('checkbox', { name: new RegExp(`^${channel}`) }).check();
	await ruleEditor.getByRole('button', { name: 'Create rule' }).click();
	await expect(ruleEditor).toBeHidden();

	const { rules } = await adminApi.get<{ rules: { name: string; conditions: Record<string, unknown> }[] }>('/api/v1/notifications/rules');
	expect(rules.find((r) => r.name === hot)?.conditions).toEqual({
		threshold_celsius: 80,
		hysteresis: 5,
		hold_minutes: 2,
		temp_sources: ['gpu'],
		sensors: ['GPU 0']
	});
	expect(rules.find((r) => r.name === errs)?.conditions).toEqual({ min_errors_per_minute: 0.5, directions: ['rx'], interfaces: ['eth0'] });
});
