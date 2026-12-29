// Overview dashboard layouts: types, the built-in layout and pure editing
// helpers. The server validates every saved layout against the same catalog
// (internal/dashboard; a Go test keeps catalog.json identical to it).

import catalogJson from './catalog.json';

export type Size = 's' | 'm' | 'l' | 'xl';
export type WidgetType = keyof typeof catalogJson.widgets;
export type SettingValue = string | number;
export type WidgetSettings = Record<string, SettingValue>;

export interface WidgetItem {
	key: string;
	type: WidgetType;
	size: Size;
	settings?: WidgetSettings;
}

export interface Layout {
	version: 1;
	widgets: WidgetItem[];
}

export interface SettingSpec {
	type: 'enum' | 'int' | 'server';
	values?: string[];
	min?: number;
	max?: number;
}

export interface WidgetSpec {
	sizes: Size[];
	settings: Record<string, SettingSpec>;
}

export interface Catalog {
	version: number;
	max_widgets: number;
	max_bytes: number;
	sizes: Size[];
	widgets: Record<WidgetType, WidgetSpec>;
}

export const CATALOG = catalogJson as unknown as Catalog;
export const WIDGET_TYPES = Object.keys(CATALOG.widgets) as WidgetType[];
export const MAX_WIDGETS = CATALOG.max_widgets;

export const SIZE_LABELS: Record<Size, string> = {
	s: 'Small',
	m: 'Medium',
	l: 'Large',
	xl: 'Full width'
};

/** Widgets showing one figure, narrow enough for two in a row on a phone. */
const FIGURES: ReadonlySet<WidgetType> = new Set<WidgetType>(['active-streams', 'unique-viewers', 'bandwidth']);

/** Keys of neighbouring small figures that share a row on phones, in pairs. */
export function phonePairs(items: readonly Pick<WidgetItem, 'key' | 'type' | 'size'>[]): Set<string> {
	const figure = (w?: Pick<WidgetItem, 'type' | 'size'>) => w !== undefined && w.size === 's' && FIGURES.has(w.type);
	const out = new Set<string>();
	for (let i = 0; i + 1 < items.length; i++) {
		if (figure(items[i]) && figure(items[i + 1])) {
			out.add(items[i]!.key).add(items[i + 1]!.key);
			i++;
		}
	}
	return out;
}

/** Grid column spans: full width on phones, two columns on tablets, four on wide screens. */
export const SIZE_CLASS: Record<Size, string> = {
	s: 'col-span-2 sm:col-span-1',
	m: 'col-span-2',
	l: 'col-span-2 xl:col-span-3',
	xl: 'col-span-2 xl:col-span-4'
};

/** What everyone sees until they (or an administrator) customize it. */
export const BUILTIN_LAYOUT: Layout = {
	version: 1,
	widgets: [
		{ key: 'streams', type: 'active-streams', size: 's' },
		{ key: 'viewers', type: 'unique-viewers', size: 's' },
		{ key: 'methods', type: 'playback-methods', size: 's' },
		{ key: 'bandwidth', type: 'bandwidth', size: 's' },
		{ key: 'playing', type: 'now-playing', size: 'm' },
		{ key: 'recent', type: 'recent-plays', size: 'm' },
		{ key: 'trend', type: 'plays-trend', size: 'm' },
		{ key: 'top-movies', type: 'top-media', size: 's', settings: { kind: 'movie' } },
		{ key: 'top-shows', type: 'top-media', size: 's', settings: { kind: 'show' } },
		{ key: 'servers', type: 'server-status', size: 's' },
		{ key: 'incidents', type: 'open-incidents', size: 'm' },
		{ key: 'hosts', type: 'agent-hosts', size: 's' }
	]
};

const KEY_RE = /^[a-z0-9][a-z0-9-]{0,31}$/;

export function isWidgetType(t: unknown): t is WidgetType {
	return typeof t === 'string' && Object.hasOwn(CATALOG.widgets, t);
}

/** A setting value if it is valid for spec, else undefined. */
export function checkSetting(spec: SettingSpec, v: unknown): SettingValue | undefined {
	switch (spec.type) {
		case 'enum':
			return typeof v === 'string' && (spec.values ?? []).includes(v) ? v : undefined;
		case 'int':
			return typeof v === 'number' && Number.isInteger(v) && v >= (spec.min ?? 0) && v <= (spec.max ?? 0)
				? v
				: undefined;
		case 'server':
			return typeof v === 'number' && Number.isSafeInteger(v) && v > 0 ? v : undefined;
	}
}

/**
 * Turns whatever the server returned into a layout this UI can render:
 * unknown widget types (from a newer or older build) are dropped, unsupported
 * sizes fall back to the widget's first size, invalid settings are dropped
 * and keys are made unique. Returns null for anything that is not a layout.
 */
export function sanitize(raw: unknown): Layout | null {
	if (!raw || typeof raw !== 'object') return null;
	const list = (raw as { widgets?: unknown }).widgets;
	if (!Array.isArray(list)) return null;
	const out: WidgetItem[] = [];
	const keys = new Set<string>();
	for (const w of list) {
		if (out.length >= MAX_WIDGETS) break;
		if (!w || typeof w !== 'object') continue;
		const { key, type, size, settings } = w as Record<string, unknown>;
		if (!isWidgetType(type)) continue;
		const spec = CATALOG.widgets[type];
		const item: WidgetItem = {
			key: typeof key === 'string' && KEY_RE.test(key) && !keys.has(key) ? key : newKey(type, keys),
			type,
			size: spec.sizes.includes(size as Size) ? (size as Size) : spec.sizes[0]
		};
		if (settings && typeof settings === 'object') {
			const clean: WidgetSettings = {};
			for (const [name, v] of Object.entries(settings)) {
				const s = spec.settings[name];
				const cv = s ? checkSetting(s, v) : undefined;
				if (cv !== undefined) clean[name] = cv;
			}
			if (Object.keys(clean).length) item.settings = clean;
		}
		keys.add(item.key);
		out.push(item);
	}
	return { version: 1, widgets: out };
}

/** A key for a new widget of type, unique among taken. */
export function newKey(type: WidgetType, taken: Iterable<string>): string {
	const used = new Set(taken);
	for (let n = 1; ; n++) {
		const k = `${type}-${n}`.slice(0, 32);
		if (!used.has(k)) return k;
	}
}

/** A deep copy that is safe to edit. */
export function cloneWidgets(list: WidgetItem[]): WidgetItem[] {
	return list.map((w) => ({ ...w, ...(w.settings ? { settings: { ...w.settings } } : {}) }));
}

export function sameWidgets(a: WidgetItem[], b: WidgetItem[]): boolean {
	return JSON.stringify(a) === JSON.stringify(b);
}

/**
 * Moves the widget `key` to position `to` among the visible widgets, keeping
 * hidden widgets (ones the viewer has no permission for) where they are. The
 * visible widgets fill the slots visible widgets held before, in their new
 * order.
 */
export function moveVisible(
	list: WidgetItem[],
	isVisible: (w: WidgetItem) => boolean,
	key: string,
	to: number
): WidgetItem[] {
	const slots: number[] = [];
	const visible: WidgetItem[] = [];
	list.forEach((w, i) => {
		if (isVisible(w)) {
			slots.push(i);
			visible.push(w);
		}
	});
	const from = visible.findIndex((w) => w.key === key);
	if (from < 0) return list;
	const target = Math.max(0, Math.min(visible.length - 1, to));
	if (target === from) return list;
	const [moved] = visible.splice(from, 1);
	visible.splice(target, 0, moved);
	const out = list.slice();
	slots.forEach((slot, i) => (out[slot] = visible[i]));
	return out;
}

export function removeWidget(list: WidgetItem[], key: string): WidgetItem[] {
	return list.filter((w) => w.key !== key);
}

export function resizeWidget(list: WidgetItem[], key: string, size: Size): WidgetItem[] {
	return list.map((w) =>
		w.key === key && CATALOG.widgets[w.type].sizes.includes(size) ? { ...w, size } : w
	);
}

/** Sets (or, with undefined, clears) one setting. Invalid values are ignored. */
export function setWidgetSetting(
	list: WidgetItem[],
	key: string,
	name: string,
	value: SettingValue | undefined
): WidgetItem[] {
	return list.map((w) => {
		if (w.key !== key) return w;
		const spec = CATALOG.widgets[w.type].settings[name];
		if (!spec) return w;
		const settings = { ...(w.settings ?? {}) };
		if (value === undefined) delete settings[name];
		else {
			const cv = checkSetting(spec, value);
			if (cv === undefined) return w;
			settings[name] = cv;
		}
		const next: WidgetItem = { key: w.key, type: w.type, size: w.size };
		if (Object.keys(settings).length) next.settings = settings;
		return next;
	});
}

/** Appends a new widget; returns the list unchanged at the widget limit. */
export function addWidget(
	list: WidgetItem[],
	type: WidgetType,
	size: Size,
	settings?: WidgetSettings
): { list: WidgetItem[]; key: string | null } {
	if (list.length >= MAX_WIDGETS) return { list, key: null };
	const spec = CATALOG.widgets[type];
	const key = newKey(type, list.map((w) => w.key));
	const item: WidgetItem = { key, type, size: spec.sizes.includes(size) ? size : spec.sizes[0] };
	if (settings && Object.keys(settings).length) item.settings = { ...settings };
	return { list: [...list, item], key };
}

/** The layout document sent to the server. */
export function toLayout(list: WidgetItem[]): Layout {
	return { version: 1, widgets: cloneWidgets(list) };
}

/** Props every widget component receives. */
export interface WidgetProps {
	item: WidgetItem;
	title: string;
}
