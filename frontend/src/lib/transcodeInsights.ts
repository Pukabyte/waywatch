// Transcode insights (GET /api/v1/diagnostics/transcode-insights).
import type { Confidence, Evidence } from './ops-types.ts';

export interface InsightSummary {
	plays: number;
	transcode_plays: number;
	transcode_share: number;
	transcode_hours: number;
	with_reasons: number;
	without_reasons: number;
	truncated: boolean;
	load_weighted_hours: number;
}
export interface InsightDay {
	day: string;
	plays: number;
	transcode_plays: number;
	transcode_hours: number;
}
export interface InsightReason {
	code: string;
	label: string;
	plays: number;
	hours: number;
}
export interface Recommendation {
	code: string;
	confidence: Confidence;
	text: string;
	caveat?: string;
	evidence: Evidence[];
}
export interface InsightCause {
	id: string;
	client: string;
	kind: string;
	kind_label: string;
	reasons: string[];
	reasons_known: boolean;
	source: string;
	plays: number;
	hours: number;
	users: number;
	load_share: number;
	avoidable_hours: number;
	example_play_ids: number[];
	recommendation?: Recommendation;
}
export interface InsightWhatIf {
	cause_id: string;
	description: string;
	hours_avoided: number;
	plays_avoided: number;
	share_of_transcode_hours: number;
	load_share: number;
	note: string;
}
export interface TranscodeInsights {
	from: number;
	to: number;
	summary: InsightSummary;
	series: InsightDay[];
	reasons: InsightReason[];
	causes: InsightCause[];
	what_if?: InsightWhatIf;
	caveats: string[];
}

/** Transcode share per day as [UTC midnight ms, percent of finished plays]. */
export function shareLine(series: InsightDay[]): [number, number][] {
	return series.map((d) => [Date.parse(`${d.day}T00:00:00Z`), d.plays ? (d.transcode_plays / d.plays) * 100 : 0]);
}

/** A cause in one line: "Roku · Audio · TRUEHD". */
export function causeTitle(c: InsightCause): string {
	return [c.client, c.kind_label, c.source ? c.source.toUpperCase() : ''].filter(Boolean).join(' · ');
}

export function hoursText(h: number): string {
	return h >= 100 ? `${Math.round(h)} h` : `${h.toFixed(1)} h`;
}
