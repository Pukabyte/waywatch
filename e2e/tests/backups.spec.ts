// Workflow: create a backup, see it listed, download it.

import fs from 'node:fs';
import { expect, test } from '../support/fixtures.ts';

test('back up now, list and download', async ({ page, adminApi }) => {
	const before = (await adminApi.get<{ items: { name: string }[] }>('/api/v1/backups')).items.map((b) => b.name);

	await page.goto('/settings?tab=backups');
	const section = page.getByRole('region', { name: 'Backups' }).last();
	await expect(section.getByText('Keep the secret key safe')).toBeVisible();
	await section.getByRole('button', { name: 'Back up now' }).click();

	// The new backup is verified by the server and listed.
	await expect.poll(async () => (await adminApi.get<{ items: unknown[] }>('/api/v1/backups')).items.length).toBe(before.length + 1);
	const { items } = await adminApi.get<{ items: { name: string; size_bytes: number }[] }>('/api/v1/backups');
	const created = items.find((b) => !before.includes(b.name))!;
	expect(created.name).toMatch(/^waywatch-\d{8}-\d{6}-manual\.db$/);
	expect(created.size_bytes).toBeGreaterThan(0);

	const row = section.getByRole('row').filter({ hasText: created.name });
	await expect(row).toBeVisible();

	const download = page.waitForEvent('download');
	await row.getByRole('link', { name: `Download ${created.name}` }).click();
	const file = await download;
	expect(file.suggestedFilename()).toBe(created.name);
	const bytes = fs.readFileSync((await file.path())!);
	expect(bytes.length).toBe(created.size_bytes);
	// A usable SQLite database, not an error page.
	expect(bytes.subarray(0, 16).toString('latin1')).toBe('SQLite format 3\u0000');
});
