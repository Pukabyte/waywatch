import { describe, expect, it } from 'vitest';
import { topItemKey } from './stats.ts';

describe('topItemKey', () => {
	it('keeps shows from one server apart although they have no item id', () => {
		const a = topItemKey({ server_id: 1, item_id: '', series_title: 'Show A' });
		const b = topItemKey({ server_id: 1, item_id: '', series_title: 'Show B' });
		expect(a).not.toBe(b);
	});

	it('keeps movies with the same id on different servers apart', () => {
		expect(topItemKey({ server_id: 1, item_id: 'x', series_title: '' })).not.toBe(
			topItemKey({ server_id: 2, item_id: 'x', series_title: '' })
		);
	});

	it('cannot be confused by separators inside titles', () => {
		expect(topItemKey({ server_id: 1, item_id: 'a:b', series_title: '' })).not.toBe(
			topItemKey({ server_id: 1, item_id: 'a', series_title: 'b' })
		);
	});
});
