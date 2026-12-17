// The signed-in account's dashboard layout, stored on the server
// (GET/PUT/DELETE /api/v1/dashboard).

import { api } from '../api.ts';
import { BUILTIN_LAYOUT, sanitize, toLayout, type Layout, type WidgetItem } from './layout.ts';

export type LayoutSource = 'account' | 'default' | 'builtin';

export interface ResolvedLayout {
	layout: Layout | null;
	source: LayoutSource;
	updated_at: number | null;
	has_default: boolean;
}

export class DashboardLayout {
	resolved = $state<ResolvedLayout | null>(null);
	/** Set when the saved layout could not be loaded; the built-in one is shown. */
	loadError = $state<unknown>(null);
	loaded = $state(false);

	/** The widgets to show. */
	widgets = $derived<WidgetItem[]>((sanitize(this.resolved?.layout) ?? BUILTIN_LAYOUT).widgets);

	get source(): LayoutSource {
		return this.resolved?.source ?? 'builtin';
	}

	get hasDefault(): boolean {
		return this.resolved?.has_default ?? false;
	}

	async load(): Promise<void> {
		try {
			this.resolved = await api.get<ResolvedLayout>('/api/v1/dashboard');
			this.loadError = null;
		} catch (err) {
			this.loadError = err;
		} finally {
			this.loaded = true;
		}
	}

	/** Saves the account's own layout. Throws ApiError on failure. */
	async save(widgets: WidgetItem[]): Promise<void> {
		this.resolved = await api.put<ResolvedLayout>('/api/v1/dashboard', toLayout(widgets));
		this.loadError = null;
	}

	/** Drops the account's own layout. Throws ApiError on failure. */
	async reset(): Promise<void> {
		this.resolved = await api.del<ResolvedLayout>('/api/v1/dashboard');
		this.loadError = null;
	}

	/** Makes widgets the default for accounts without their own layout. */
	async saveDefault(widgets: WidgetItem[]): Promise<void> {
		await api.put('/api/v1/dashboard/default', toLayout(widgets));
		await this.load();
	}

	async clearDefault(): Promise<void> {
		await api.del('/api/v1/dashboard/default');
		await this.load();
	}
}
