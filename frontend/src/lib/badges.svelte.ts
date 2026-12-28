// Quality badges from the badge pack an administrator chose. The server
// matches; the answers are kept here, since many streams share a format.

import { SvelteMap } from 'svelte/reactivity';
import { api } from './api.ts';

export interface PackBadge {
	name: string;
	image?: string;
	fill?: string;
	color?: string;
	border?: string;
}

export interface QualityFacts {
	resolution?: string;
	video?: string;
	hdr?: string;
	audio?: string;
	channels?: number;
	release?: string;
}

interface Answer {
	rev: string;
	items: PackBadge[];
}

const MAX_KEPT = 500;
const kept = new SvelteMap<string, PackBadge[]>();
const asked = new Set<string>();
/** Whether a pack is set; asked once, so without one no lookups are made. */
let inUse: Promise<boolean> | null = null;

function packInUse(): Promise<boolean> {
	inUse ??= api.get<Answer>('/api/v1/badges').then(
		(a) => a.rev !== '',
		() => {
			inUse = null; // ask again at the next lookup
			return false;
		}
	);
	return inUse;
}

/** Called after the pack changed. */
export function forgetBadges(): void {
	inUse = null;
	asked.clear();
	kept.clear();
}

export function badgeKey(f: QualityFacts): string {
	return JSON.stringify([f.resolution || '', f.video || '', f.hdr || '', f.audio || '', f.channels || 0, f.release || '']);
}

export function badgesFor(key: string): PackBadge[] {
	return kept.get(key) ?? [];
}

export async function lookUpBadges(key: string): Promise<void> {
	if (asked.has(key)) return;
	const [resolution, video, hdr, audio, channels, release] = JSON.parse(key) as [string, string, string, string, number, string];
	if (!resolution && !video && !hdr && !audio && !release) return;
	if (!(await packInUse()) || asked.has(key)) return;
	if (asked.size >= MAX_KEPT) {
		asked.clear();
		kept.clear();
	}
	asked.add(key);
	try {
		const a = await api.get<Answer>('/api/v1/badges', {
			query: { resolution, video, hdr, audio, channels: channels || undefined, release }
		});
		kept.set(key, a.items);
	} catch {
		asked.delete(key); // badges are an extra: the text beside them says the same
	}
}
