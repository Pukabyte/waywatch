// Appearance preferences. Stored in localStorage; non-sensitive only.

export type ThemePref = 'dark' | 'light' | 'system';
export type Accent = 'cyan' | 'blue' | 'violet' | 'amber' | 'rose';
export type Density = 'comfortable' | 'compact';

interface Prefs {
	theme: ThemePref;
	accent: Accent;
	density: Density;
	reducedMotion: boolean;
	sidebarCollapsed: boolean;
}

const KEY = 'waywatch.prefs';
const DEFAULTS: Prefs = {
	theme: 'dark',
	accent: 'cyan',
	density: 'comfortable',
	reducedMotion: false,
	sidebarCollapsed: false
};

function load(): Prefs {
	try {
		return { ...DEFAULTS, ...JSON.parse(localStorage.getItem(KEY) ?? '{}') };
	} catch {
		return { ...DEFAULTS };
	}
}

export const prefs = $state<Prefs>(typeof window === 'undefined' ? { ...DEFAULTS } : load());

/** Resolved theme ('system' follows the OS); charts re-render on change. */
export const theme = $state({ resolved: 'dark' as 'dark' | 'light', accent: 'cyan' as Accent });

let mq: MediaQueryList | null = null;

export function applyPrefs(): void {
	if (typeof window === 'undefined') return;
	mq ??= matchMedia('(prefers-color-scheme: light)');
	const resolved = prefs.theme === 'system' ? (mq.matches ? 'light' : 'dark') : prefs.theme;
	const d = document.documentElement;
	d.dataset.theme = resolved;
	d.dataset.density = prefs.density;
	if (prefs.accent === 'cyan') delete d.dataset.accent;
	else d.dataset.accent = prefs.accent;
	if (prefs.reducedMotion) d.dataset.motion = 'reduce';
	else delete d.dataset.motion;
	theme.resolved = resolved;
	theme.accent = prefs.accent;
	document
		.querySelector('meta[name="theme-color"]')
		?.setAttribute('content', resolved === 'dark' ? '#0d1014' : '#f4f6f8');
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
