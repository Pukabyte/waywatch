// Appearance preferences. Stored in localStorage; non-sensitive only.

import { DEFAULT_THEME, themeFor, type ThemeId } from './themes.ts';

/** Dark, light, or whichever the system uses. */
export type ThemePref = 'dark' | 'light' | 'system';
/** 'theme' keeps the accent the chosen theme comes with. */
export type Accent = 'theme' | 'cyan' | 'blue' | 'violet' | 'amber' | 'rose' | 'green';
export type Density = 'comfortable' | 'compact';

interface Prefs {
	theme: ThemePref;
	darkTheme: ThemeId;
	lightTheme: ThemeId;
	accent: Accent;
	density: Density;
	reducedMotion: boolean;
	sidebarCollapsed: boolean;
	/** How Live Activity shows the streams. */
	liveView: 'cards' | 'list';
}

const KEY = 'waywatch.prefs';
const DEFAULTS: Prefs = {
	theme: 'dark',
	darkTheme: DEFAULT_THEME.dark,
	lightTheme: DEFAULT_THEME.light,
	accent: 'theme',
	density: 'comfortable',
	reducedMotion: false,
	sidebarCollapsed: false,
	liveView: 'cards'
};

function load(): Prefs {
	try {
		const saved = JSON.parse(localStorage.getItem(KEY) ?? '{}');
		// Before themes, cyan was the default and was saved whether or not it
		// was chosen. app.html does the same before first paint.
		if (!saved.darkTheme && saved.accent === 'cyan') saved.accent = 'theme';
		saved.darkTheme = themeFor('dark', saved.darkTheme);
		saved.lightTheme = themeFor('light', saved.lightTheme);
		return { ...DEFAULTS, ...saved };
	} catch {
		return { ...DEFAULTS };
	}
}

export const prefs = $state<Prefs>(typeof window === 'undefined' ? { ...DEFAULTS } : load());

/** Resolved theme ('system' follows the OS); charts re-render on change. */
export const theme = $state({ resolved: 'dark' as 'dark' | 'light', palette: DEFAULT_THEME.dark as ThemeId, accent: 'theme' as Accent });

let mq: MediaQueryList | null = null;

export function applyPrefs(): void {
	if (typeof window === 'undefined') return;
	mq ??= matchMedia('(prefers-color-scheme: light)');
	const resolved = prefs.theme === 'system' ? (mq.matches ? 'light' : 'dark') : prefs.theme;
	const palette = resolved === 'dark' ? prefs.darkTheme : prefs.lightTheme;
	const d = document.documentElement;
	d.dataset.theme = resolved;
	d.dataset.palette = palette;
	d.dataset.density = prefs.density;
	if (prefs.accent === 'theme') delete d.dataset.accent;
	else d.dataset.accent = prefs.accent;
	if (prefs.reducedMotion) d.dataset.motion = 'reduce';
	else delete d.dataset.motion;
	theme.resolved = resolved;
	theme.palette = palette;
	theme.accent = prefs.accent;
	document
		.querySelector('meta[name="theme-color"]')
		?.setAttribute('content', getComputedStyle(d).getPropertyValue('--ww-canvas').trim());
	try {
		localStorage.setItem(KEY, JSON.stringify(prefs));
	} catch {
		/* storage full or disabled */
	}
}

export function watchSystemTheme(): () => void {
	mq ??= matchMedia('(prefers-color-scheme: light)');
	const fn = () => {
		if (prefs.theme === 'system') applyPrefs();
	};
	mq.addEventListener('change', fn);
	return () => mq?.removeEventListener('change', fn);
}

/** True when motion should be minimized (OS setting or in-app override). */
export function reduceMotion(): boolean {
	if (prefs.reducedMotion) return true;
	return typeof window !== 'undefined' && matchMedia('(prefers-reduced-motion: reduce)').matches;
}
