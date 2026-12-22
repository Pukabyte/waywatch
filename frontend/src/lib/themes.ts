// The themes offered in Settings > Appearance. Their colours are in
// themes.css, under the same ids.

export type Scheme = 'dark' | 'light';

export interface ThemeInfo {
	id: string;
	label: string;
	scheme: Scheme;
	description: string;
}

export const THEMES = [
	{ id: 'midnight', label: 'Midnight', scheme: 'dark', description: 'Deep ink blue' },
	{ id: 'cinema', label: 'Cinema', scheme: 'dark', description: 'Velvet red and gold' },
	{ id: 'ember', label: 'Ember', scheme: 'dark', description: 'Warm charcoal and orange' },
	{ id: 'forest', label: 'Forest', scheme: 'dark', description: 'Deep green' },
	{ id: 'aurora', label: 'Aurora', scheme: 'dark', description: 'Plum and mint' },
	{ id: 'graphite', label: 'Graphite', scheme: 'dark', description: 'Neutral grey' },
	{ id: 'black', label: 'True black', scheme: 'dark', description: 'For OLED screens' },
	{ id: 'daylight', label: 'Daylight', scheme: 'light', description: 'Cool and clear' },
	{ id: 'paper', label: 'Paper', scheme: 'light', description: 'Warm cream' },
	{ id: 'blossom', label: 'Blossom', scheme: 'light', description: 'Soft pink' },
	{ id: 'sage', label: 'Sage', scheme: 'light', description: 'Pale green' }
] as const satisfies readonly ThemeInfo[];

export type ThemeId = (typeof THEMES)[number]['id'];

export const DEFAULT_THEME = { dark: 'midnight', light: 'daylight' } as const satisfies Record<Scheme, ThemeId>;

/** The saved theme when it exists and suits the scheme, else the default. */
export function themeFor(scheme: Scheme, saved: unknown): ThemeId {
	return THEMES.find((t) => t.id === saved && t.scheme === scheme)?.id ?? DEFAULT_THEME[scheme];
}
