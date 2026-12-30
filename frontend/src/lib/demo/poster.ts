import { art } from '$demoart';

// Placeholder artwork for the demo build: a gradient SVG per item, as a data
// URI, so no image files or network are needed.

export function hash(s: string): number {
	let h = 0;
	for (let i = 0; i < s.length; i++) h = (Math.imul(h, 31) + s.charCodeAt(i)) | 0;
	return h;
}

// Real artwork for the movies that are Blender open movies, by movie index
// (item ids look like m<server>-<index>). Credits: docs/development.md.
const ARTWORK = ['big-buck-bunny', 'sintel', 'tears-of-steel', 'elephants-dream', 'cosmos-laundromat', 'spring', 'charge'];

function realPoster(itemId: string): string | null {
	const m = /^m\d+-(\d+)$/.exec(itemId);
	const name = m ? ARTWORK[Number(m[1])] : undefined;
	return name ? (art[`./posters/${name}.jpg`] ?? null) : null;
}

export function demoPoster(itemId: string, kind: 'primary' | 'backdrop' | 'thumb' | 'logo' = 'primary'): string | null {
	if (kind === 'logo') return null;
	const real = realPoster(itemId);
	if (real && kind !== 'thumb') return real;
	const h = Math.abs(hash(itemId));
	const hue = h % 360;
	const hue2 = (hue + 40 + (h % 50)) % 360;
	const [w, ht] = kind === 'backdrop' ? [320, 180] : kind === 'thumb' ? [240, 135] : [200, 300];
	const svg =
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${w} ${ht}" preserveAspectRatio="xMidYMid slice">` +
		`<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1">` +
		`<stop offset="0" stop-color="hsl(${hue} 45% 28%)"/><stop offset="1" stop-color="hsl(${hue2} 55% 14%)"/></linearGradient></defs>` +
		`<rect width="${w}" height="${ht}" fill="url(#g)"/>` +
		`<circle cx="${w * 0.72}" cy="${ht * 0.3}" r="${Math.min(w, ht) * 0.22}" fill="hsl(${hue2} 60% 60%)" opacity="0.25"/>` +
		`<path d="M0 ${ht * 0.8} Q ${w * 0.35} ${ht * 0.55} ${w * 0.6} ${ht * 0.78} T ${w} ${ht * 0.7} V ${ht} H0 Z" fill="hsl(${hue} 40% 10%)" opacity="0.6"/>` +
		`</svg>`;
	return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svg)}`;
}
