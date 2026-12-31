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
	{ id: 'midnight', label: 'Midnight', scheme: 'dark', description: 'Blue-grey' },
	{ id: 'graphite', label: 'Graphite', scheme: 'dark', description: 'Neutral grey' },
	{ id: 'umber', label: 'Umber', scheme: 'dark', description: 'Warm grey' },
	{ id: 'black', label: 'True black', scheme: 'dark', description: 'For OLED screens' },
	{ id: 'daylight', label: 'Daylight', scheme: 'light', description: 'Cool white' },
	{ id: 'paper', label: 'Paper', scheme: 'light', description: 'Warm white' }
] as const satisfies readonly ThemeInfo[];

export type ThemeId = (typeof THEMES)[number]['id'];

export const DEFAULT_THEME = { dark: 'midnight', light: 'daylight' } as const satisfies Record<Scheme, ThemeId>;

/** Themes that no longer exist, and the nearest one left. app.html has the same list. */
export const RETIRED: Record<string, ThemeId> = {
	cinema: 'umber',
	ember: 'umber',
	forest: 'graphite',
	aurora: 'midnight',
	blossom: 'paper',
	sage: 'daylight'
};

/** The saved theme, or the one that replaced it, when it suits the scheme, else the default. */
export function themeFor(scheme: Scheme, saved: unknown): ThemeId {
	const id = RETIRED[String(saved)] ?? saved;
	return THEMES.find((t) => t.id === id && t.scheme === scheme)?.id ?? DEFAULT_THEME[scheme];
}
