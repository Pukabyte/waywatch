// Chart option builders sharing one visual language: thin marks, recessive
// grid, system font, theme-aware colors read from the CSS custom properties.
import type { ECOption } from './echarts.ts';
import { prefs, theme } from './prefs.svelte.ts';

export interface ChartColors {
	fg: string;
	muted: string;
	subtle: string;
	line: string;
	surface: string;
	raised: string;
	accent: string;
	dp: string;
	ds: string;
	tc: string;
	unknown: string;
}

/** Reads the active theme's colors (reactive on theme/accent changes). */
export function chartColors(): ChartColors {
	void theme.resolved;
	void theme.palette;
	void theme.accent;
	void prefs.accent;
	const cs = getComputedStyle(document.documentElement);
	const v = (n: string) => cs.getPropertyValue(n).trim();
	return {
		fg: v('--ww-fg'),
		muted: v('--ww-muted'),
		subtle: v('--ww-subtle'),
		line: v('--ww-line'),
		surface: v('--ww-surface'),
		raised: v('--ww-raised'),
		accent: v('--ww-accent'),
		dp: v('--ww-m-dp'),
		ds: v('--ww-m-ds'),
		tc: v('--ww-m-tc'),
		unknown: v('--ww-m-unknown')
	};
}

const FONT =
	'"Hanken Grotesk Variable", ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif';

export function baseOption(c: ChartColors, opts: { legend?: boolean } = {}): ECOption {
	return {
		animationDuration: prefs.reducedMotion ? 0 : 300,
		textStyle: { fontFamily: FONT, color: c.muted, fontSize: 11 },
		grid: { left: 8, right: 12, top: opts.legend ? 34 : 12, bottom: 4, containLabel: true },
		legend: opts.legend
			? {
					top: 0,
					left: 0,
					icon: 'roundRect',
					itemWidth: 10,
					itemHeight: 10,
					itemGap: 14,
					textStyle: { color: c.muted, fontSize: 11 }
				}
			: undefined,
		tooltip: {
			backgroundColor: c.raised,
			borderColor: c.line,
			borderWidth: 1,
			padding: [6, 10],
			textStyle: { color: c.fg, fontSize: 12, fontFamily: FONT },
			extraCssText: 'box-shadow: var(--ww-shadow); border-radius: 6px;'
		},
		aria: { enabled: true }
	};
}

export function categoryAxis(c: ChartColors, data: string[], extra: Record<string, unknown> = {}) {
	return {
		type: 'category' as const,
		data,
		axisLine: { lineStyle: { color: c.line } },
		axisTick: { show: false },
		axisLabel: { color: c.subtle, fontSize: 11, hideOverlap: true },
		...extra
	};
}

export function valueAxis(c: ChartColors, formatter?: (v: number) => string) {
	return {
		type: 'value' as const,
		minInterval: 1,
		splitNumber: 4,
		axisLine: { show: false },
		axisTick: { show: false },
		axisLabel: { color: c.subtle, fontSize: 11, formatter },
		splitLine: { lineStyle: { color: c.line, type: 'dashed' as const } }
	};
}

/** Rounded data-end bar style with a surface-colored gap between segments. */
export function barStyle(color: string, c: ChartColors, top = true) {
	return {
		color,
		borderRadius: top ? [3, 3, 0, 0] : 0,
		borderColor: c.surface,
		borderWidth: 1
	};
}
