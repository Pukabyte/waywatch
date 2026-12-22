import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { THEMES, themeFor } from './themes.ts';

// Text in every theme, with every accent, must meet WCAG AA (4.5:1).

type Vars = Record<string, string>;
const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
const themesCss = read('./themes.css');
const appCss = read('../app.css');

function block(css: string, selector: string): Vars {
	const at = css.indexOf(selector + ' {');
	if (at < 0) return {};
	const body = css.slice(css.indexOf('{', at) + 1, css.indexOf('}', at));
	return Object.fromEntries([...body.matchAll(/--ww-([\w-]+):\s*([^;]+);/g)].map((m) => [m[1], m[2].trim()]));
}

type Rgb = [number, number, number];
const rgb = (hex: string): Rgb => {
	expect(hex).toMatch(/^#[0-9a-f]{6}$/i);
	return [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)) as Rgb;
};
const mix = (top: Rgb, under: Rgb, share: number) => under.map((u, i) => u + (top[i] - u) * share) as Rgb;
const luminance = (c: Rgb) => {
	const [r, g, b] = c.map((v) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4));
	return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a: Rgb, b: Rgb) => {
	const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
	return (hi + 0.05) / (lo + 0.05);
};

const ACCENTS = ['theme', 'cyan', 'blue', 'violet', 'amber', 'rose'];

describe.each(THEMES)('$label theme', ({ id, scheme }) => {
	const vars = block(themesCss, `[data-palette='${id}']`);
	const state = block(appCss, `:root[data-theme='${scheme}']`);
	const color = (name: string) => rgb(vars[name] ?? state[name] ?? '');
	const low: string[] = [];
	const check = (name: string, text: Rgb, under: Rgb, at = 4.5) => {
		const ratio = contrast(text, under);
		if (ratio < at) low.push(`${name}: ${ratio.toFixed(2)}`);
	};

	it('keeps text readable', () => {
		low.length = 0;
		const share = parseFloat(state.glow) / 100;
		const canvas = color('canvas');
		const backgrounds: [string, Rgb][] = [
			['canvas', canvas],
			['surface', color('surface')],
			['raised', color('raised')],
			// The glows sit in opposite corners; check each at its strongest.
			['left glow', mix(color('glow-a'), canvas, share)],
			['right glow', mix(color('glow-b'), canvas, share * 0.7)],
			['sidebar', mix(color('glow-a'), color('surface'), share * 0.6)]
		];
		for (const [name, under] of backgrounds) {
			for (const text of ['fg', 'muted', 'subtle']) check(`${text} on ${name}`, color(text), under);
		}
		for (const text of ['fg', 'muted']) check(`${text} on hover`, color(text), color('hover'));
		for (const text of ['ok', 'warn', 'bad', 'info']) check(`${text} on surface`, color(text), color('surface'));
		expect(low).toEqual([]);
	});

	it.each(ACCENTS)('stays readable with the %s accent', (accent) => {
		low.length = 0;
		const set =
			accent === 'theme'
				? vars
				: block(appCss, scheme === 'light' ? `:root[data-theme='light'][data-accent='${accent}']` : `:root[data-accent='${accent}']`);
		const main = rgb(set.accent);
		check('accent on canvas', main, color('canvas'));
		check('accent on surface', main, color('surface'));
		check('text on accent', rgb(set['accent-fg']), main);
		check('text on accent hover', rgb(set['accent-fg']), rgb(set['accent-strong']));
		const selected = mix(main, color('surface'), 0.15);
		check('fg on selected', color('fg'), selected);
		check('muted on selected', color('muted'), selected);
		expect(low).toEqual([]);
	});
});

describe('themeFor', () => {
	it('keeps a saved theme of the right scheme', () => {
		expect(themeFor('dark', 'cinema')).toBe('cinema');
		expect(themeFor('light', 'paper')).toBe('paper');
	});
	it('falls back for unknown, missing or mismatched values', () => {
		expect(themeFor('dark', 'paper')).toBe('midnight');
		expect(themeFor('light', undefined)).toBe('daylight');
		expect(themeFor('dark', { x: 1 })).toBe('midnight');
	});
});
