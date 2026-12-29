import { describe, expect, it } from 'vitest';
import {
	addWidget,
	BUILTIN_LAYOUT,
	CATALOG,
	checkSetting,
	MAX_WIDGETS,
	moveVisible,
	newKey,
	phonePairs,
	removeWidget,
	resizeWidget,
	sameWidgets,
	sanitize,
	setWidgetSetting,
	toLayout,
	WIDGET_TYPES,
	type WidgetItem
} from './layout.ts';
import { LIMIT_CHOICES, permitted, settingsOf, SETTING_LABELS, widgetTitle, WIDGETS } from './widgets.ts';

const w = (key: string, type: WidgetItem['type'] = 'bandwidth', size: WidgetItem['size'] = 's'): WidgetItem => ({
	key,
	type,
	size
});

describe('small figures on phones', () => {
	it('pairs neighbours and leaves the rest at full width', () => {
		const list = [w('a'), w('b', 'active-streams'), w('c'), w('d', 'now-playing'), w('e'), w('f', 'bandwidth', 'm')];
		expect([...phonePairs(list)]).toEqual(['a', 'b']);
		expect(phonePairs([]).size).toBe(0);
	});
});

describe('the widget registry', () => {
	it('describes every catalog widget, with defaults the server accepts', () => {
		expect(Object.keys(WIDGETS).sort()).toEqual([...WIDGET_TYPES].sort());
		for (const type of WIDGET_TYPES) {
			const spec = CATALOG.widgets[type];
			const meta = WIDGETS[type];
			expect(spec.sizes, type).toContain(meta.size);
			expect(meta.perms.length, type).toBeGreaterThan(0);
			for (const [name, value] of Object.entries(meta.defaults)) {
				expect(spec.settings[name], `${type}.${name}`).toBeDefined();
				expect(checkSetting(spec.settings[name], value), `${type}.${name}`).toBe(value);
			}
			for (const [name, s] of Object.entries(spec.settings)) {
				expect(SETTING_LABELS[name], name).toBeDefined();
				for (const v of s.values ?? []) expect(SETTING_LABELS[name].options?.[v], `${name}=${v}`).toBeDefined();
				if (s.type === 'int') expect(LIMIT_CHOICES.every((n) => n >= s.min! && n <= s.max!)).toBe(true);
			}
		}
	});

	it('ships a built-in layout that passes its own validation', () => {
		expect(sanitize(BUILTIN_LAYOUT)).toEqual(BUILTIN_LAYOUT);
		expect(BUILTIN_LAYOUT.widgets.length).toBeLessThanOrEqual(MAX_WIDGETS);
	});

	it('hides widgets the viewer lacks a permission for', () => {
		const viewer = new Set(['activity.view', 'history.view', 'stats.view', 'servers.view', 'incidents.view']);
		const can = (p: string) => viewer.has(p);
		expect(permitted('now-playing', can)).toBe(true);
		expect(permitted('agent-hosts', can)).toBe(false);
		expect(permitted('inbox', can)).toBe(false);
	});

	it('titles widgets by their settings', () => {
		expect(widgetTitle({ key: 'a', type: 'top-media', size: 's', settings: { kind: 'show' } })).toBe('Top shows');
		expect(widgetTitle({ key: 'a', type: 'top-media', size: 's' })).toBe('Top movies');
		expect(widgetTitle({ key: 'a', type: 'plays-trend', size: 'm', settings: { metric: 'watch_time' } })).toBe('Watch time per day');
		expect(settingsOf({ key: 'a', type: 'top-media', size: 's', settings: { limit: 10 } })).toEqual({ kind: 'movie', rank: 'watch_time', range: '7d', limit: 10 });
	});
});

describe('sanitize', () => {
	it('rejects things that are not layouts', () => {
		expect(sanitize(null)).toBeNull();
		expect(sanitize('x')).toBeNull();
		expect(sanitize({ widgets: {} })).toBeNull();
	});

	it('drops unknown widgets and invalid settings, fixes sizes and keys', () => {
		const got = sanitize({
			version: 1,
			widgets: [
				{ key: 'a', type: 'weather', size: 's' },
				{ key: 'a', type: 'bandwidth', size: 'xl', settings: { server: -1, limit: 5 } },
				{ key: 'a', type: 'top-media', size: 'm', settings: { kind: 'show', limit: 99, range: '90d' } },
				{ key: 'Bad Key', type: 'inbox', size: 's' },
				null
			]
		});
		expect(got?.widgets).toEqual([
			{ key: 'a', type: 'bandwidth', size: 's' },
			{ key: 'top-media-1', type: 'top-media', size: 'm', settings: { kind: 'show', range: '90d' } },
			{ key: 'inbox-1', type: 'inbox', size: 's' }
		]);
	});

	it('caps the widget count', () => {
		const many = Array.from({ length: MAX_WIDGETS + 5 }, (_, i) => w(`k${i}`));
		expect(sanitize({ version: 1, widgets: many })?.widgets).toHaveLength(MAX_WIDGETS);
	});
});

describe('editing', () => {
	it('moves among visible widgets and leaves hidden ones in place', () => {
		const list = [w('a'), w('hidden', 'agent-hosts'), w('b'), w('c')];
		const visible = (x: WidgetItem) => x.type !== 'agent-hosts';
		expect(moveVisible(list, visible, 'a', 2).map((x) => x.key)).toEqual(['b', 'hidden', 'c', 'a']);
		expect(moveVisible(list, visible, 'c', 0).map((x) => x.key)).toEqual(['c', 'hidden', 'a', 'b']);
		expect(moveVisible(list, visible, 'b', -5).map((x) => x.key)).toEqual(['b', 'hidden', 'a', 'c']);
		expect(moveVisible(list, visible, 'b', 1)).toBe(list);
		expect(moveVisible(list, visible, 'hidden', 0)).toBe(list);
	});

	it('adds with unique keys, up to the limit', () => {
		let list = [w('bandwidth-1')];
		const r = addWidget(list, 'bandwidth', 's');
		expect(r.key).toBe('bandwidth-2');
		list = r.list;
		expect(addWidget(list, 'now-playing', 's').list.at(-1)?.size).toBe('m');
		const full = Array.from({ length: MAX_WIDGETS }, (_, i) => w(`k${i}`));
		expect(addWidget(full, 'bandwidth', 's')).toEqual({ list: full, key: null });
		expect(newKey('inbox', ['inbox-1', 'inbox-2'])).toBe('inbox-3');
	});

	it('resizes only to supported sizes', () => {
		const list = [w('a')];
		expect(resizeWidget(list, 'a', 'm')[0].size).toBe('m');
		expect(resizeWidget(list, 'a', 'xl')[0].size).toBe('s');
	});

	it('sets and clears settings, ignoring invalid values', () => {
		let list: WidgetItem[] = [w('t', 'top-media')];
		list = setWidgetSetting(list, 't', 'limit', 10);
		list = setWidgetSetting(list, 't', 'kind', 'show');
		expect(list[0].settings).toEqual({ limit: 10, kind: 'show' });
		expect(setWidgetSetting(list, 't', 'limit', 100)[0].settings).toEqual({ limit: 10, kind: 'show' });
		expect(setWidgetSetting(list, 't', 'colour', 'red')).toEqual(list);
		list = setWidgetSetting(list, 't', 'limit', undefined);
		list = setWidgetSetting(list, 't', 'kind', undefined);
		expect(list[0]).toEqual(w('t', 'top-media'));
	});

	it('removes, compares and serializes', () => {
		const list = [w('a'), w('b')];
		expect(removeWidget(list, 'a')).toEqual([w('b')]);
		expect(sameWidgets(list, [w('a'), w('b')])).toBe(true);
		expect(sameWidgets(list, [w('b'), w('a')])).toBe(false);
		const doc = toLayout(list);
		expect(doc).toEqual({ version: 1, widgets: list });
		expect(doc.widgets[0]).not.toBe(list[0]);
	});
});
