// Workflow: an in-app channel and a rule; a test message and a real playback
// event both arrive under the header bell and in the inbox.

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
