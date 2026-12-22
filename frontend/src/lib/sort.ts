// Sorting shared by every list. A sort is written "key_asc" or "key_desc",
// the same form the API takes and the page URL keeps.

export type SortDir = 'asc' | 'desc';
export interface Sort {
	key: string;
	dir: SortDir;
}
export type SortValue = string | number | boolean | null | undefined;

/** Reads "plays_desc"; anything else gives the fallback. keys limits what is accepted. */
export function parseSort(v: string | null | undefined, fallback: string, keys?: readonly string[]): Sort {
	const m = /^(.+)_(asc|desc)$/.exec(v ?? '');
	if (m && (!keys || keys.includes(m[1]))) return { key: m[1], dir: m[2] as SortDir };
	const f = /^(.+)_(asc|desc)$/.exec(fallback);
	return f ? { key: f[1], dir: f[2] as SortDir } : { key: fallback, dir: 'desc' };
}

export const sortString = (s: Sort): string => `${s.key}_${s.dir}`;

/** The sort after activating a column: its first direction, then the other one. */
export function nextSort(current: Sort, key: string, first: SortDir): Sort {
	if (current.key !== key) return { key, dir: first };
	return { key, dir: current.dir === 'asc' ? 'desc' : 'asc' };
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

/** A sorted copy. Missing values come last in both directions; ties keep their order. */
export function sortRows<T>(rows: readonly T[], value: (row: T) => SortValue, dir: SortDir): T[] {
	const sign = dir === 'asc' ? 1 : -1;
	const missing = (v: SortValue) => v === null || v === undefined || v === '';
	return rows
		.map((row) => ({ row, v: value(row) }))
		.sort((a, b) => {
			const am = missing(a.v);
			const bm = missing(b.v);
			if (am || bm) return Number(am) - Number(bm);
			if (typeof a.v === 'string' && typeof b.v === 'string') return sign * collator.compare(a.v, b.v);
			return sign * (Number(a.v) - Number(b.v));
		})
		.map((x) => x.row);
}
