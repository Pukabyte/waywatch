// Offline IP geolocation: API types and pure helpers. Nothing here talks to
// the network beyond Waywatch's own API; the map is drawn from coordinates the
// server read from the administrator's local database.

export interface GeoStatus {
	/** True when geolocation is on and may be shown to the caller. */
	available: boolean;
	/** True when the caller may see cities too. */
	cities: boolean;
}

export interface GeoDatabaseStatus {
	enabled: boolean;
	configured: boolean;
	error?: string;
	database_type?: string;
	has_cities: boolean;
	/** Unix ms. */
	build_time?: number;
	size_bytes?: number;
	ip_version?: number;
}

export interface GeoSettingsResponse {
	settings: { database_path: string };
	status: GeoDatabaseStatus;
}

export interface GeoPlace {
	country_code?: string;
	country?: string;
	region?: string;
	city?: string;
	label: string;
	local?: boolean;
	plays: number;
	users: number;
	latitude?: number;
	longitude?: number;
}

export interface GeoReport {
	available: boolean;
	plays: number;
	located: number;
	unlocated: number;
	cities: boolean;
	countries: GeoPlace[];
	cities_list: GeoPlace[];
	truncated?: boolean;
}

export interface SeenPlace {
	label: string;
	country_code?: string;
	country?: string;
	city?: string;
	local?: boolean;
	plays: number;
	last_seen: number;
}

export interface SeenPlaces {
	available: boolean;
	places: SeenPlace[];
}

/** The places to list: nothing unless geolocation is available and found some. */
export function visiblePlaces(res: SeenPlaces | null | undefined): SeenPlace[] {
	return res?.available && res.places?.length ? res.places : [];
}

/** A place's name, marking addresses on the local network. */
export function placeName(p: SeenPlace): string {
	return p.label || (p.local ? 'Local network' : 'Unknown');
}

export const MAP_WIDTH = 360;
export const MAP_HEIGHT = 180;

/** Equirectangular projection onto a 360 x 180 box (one unit per degree). */
export function project(lat: number, lon: number): { x: number; y: number } {
	const la = Math.max(-90, Math.min(90, lat));
	const lo = Math.max(-180, Math.min(180, lon));
	return { x: lo + 180, y: 90 - la };
}

/** Bubble radius, proportional to the square root of the value. */
export function bubbleRadius(value: number, max: number, min = 2, maxR = 11): number {
	if (!(max > 0) || !(value > 0)) return min;
	return min + (maxR - min) * Math.sqrt(Math.min(value, max) / max);
}

/** Cities that have coordinates, as map bubbles. */
export function mapBubbles(cities: GeoPlace[]): { x: number; y: number; r: number; label: string; plays: number }[] {
	const max = cities.reduce((m, c) => Math.max(m, c.plays), 0);
	const out: { x: number; y: number; r: number; label: string; plays: number }[] = [];
	for (const c of cities) {
		if (c.latitude === undefined || c.longitude === undefined) continue;
		const { x, y } = project(c.latitude, c.longitude);
		out.push({ x, y, r: bubbleRadius(c.plays, max), label: c.label, plays: c.plays });
	}
	// Large first, so small bubbles stay visible on top.
	return out.sort((a, b) => b.r - a.r);
}

/** Graticule lines every 30 degrees as one SVG path. */
export function graticulePath(step = 30): string {
	const d: string[] = [];
	for (let lon = -180; lon <= 180; lon += step) d.push(`M${lon + 180} 0V${MAP_HEIGHT}`);
	for (let lat = -90; lat <= 90; lat += step) d.push(`M0 ${90 - lat}H${MAP_WIDTH}`);
	return d.join('');
}

export function formatDbSize(bytes: number | undefined): string {
	if (!bytes || bytes < 0) return '';
	if (bytes >= 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(bytes >= 10 * 1024 * 1024 ? 0 : 1)} MB`;
	return `${Math.max(1, Math.round(bytes / 1024))} KB`;
}
