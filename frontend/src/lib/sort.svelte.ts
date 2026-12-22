import { nextSort, parseSort, sortRows, type Sort, type SortDir, type SortValue } from './sort.ts';

/**
 * Sort state of a list whose rows are all in the browser. values maps each
 * column key to the value it sorts by.
 */
export class TableSort<T> {
	current: Sort = $state({ key: '', dir: 'desc' });
	readonly #values: Record<string, (row: T) => SortValue>;

	/** initial is like "plays_desc"; "" keeps the order the rows arrive in. */
	constructor(values: Record<string, (row: T) => SortValue>, initial = '') {
		this.#values = values;
		if (initial) this.current = parseSort(initial, initial);
	}

	toggle = (key: string, first: SortDir): void => {
		this.current = nextSort(this.current, key, first);
	};

	apply(rows: readonly T[]): T[] {
		const value = this.#values[this.current.key];
		return value ? sortRows(rows, value, this.current.dir) : [...rows];
	}
}
