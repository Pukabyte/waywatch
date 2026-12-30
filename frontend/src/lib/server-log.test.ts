import { describe, expect, it } from 'vitest';
import { mergeEntries, taskGroups, type ServerLogEntry, type ServerTask } from './server-log.ts';

const task = (name: string, t: Partial<ServerTask> = {}): ServerTask => ({ id: name, name, state: 'idle', category: 'Library', ...t });
const entry = (id: string): ServerLogEntry => ({ id, time: '', severity: 'info', title: id, media_user_id: null, user_name: '' });

describe('taskGroups', () => {
	it('puts running and failed tasks first', () => {
		const got = taskGroups([
			task('Scan'),
			task('Backup', { last_status: 'failed' }),
			task('Clean', { category: 'maintenance', state: 'running' }),
			task('Chapters')
		]);
		expect(got.map((g) => [g.name, g.tasks.map((t) => t.name)])).toEqual([
			['Maintenance', ['Clean']],
			['Library', ['Backup', 'Chapters', 'Scan']]
		]);
	});
});

describe('mergeEntries', () => {
	it('drops entries a shifted page repeats', () => {
		expect(mergeEntries([entry('3'), entry('2')], [entry('2'), entry('1')]).map((e) => e.id)).toEqual(['3', '2', '1']);
	});
});
