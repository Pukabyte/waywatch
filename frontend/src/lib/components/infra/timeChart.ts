// Time-axis line charts for agent metrics and probe latency.
import type { ECOption } from '../../echarts.ts';
import { baseOption, valueAxis, type ChartColors } from '../../charts.ts';
import { legendRows, withGaps } from '../../infra.ts';

export function palette(c: ChartColors): string[] {
	return [c.accent, c.dp, c.ds, c.tc, c.unknown, c.muted];
}

export interface TimeLine {
	name: string;
	data: [number, number][];
}

/** Lines over a time axis. Gaps longer than gapMs break the line. */
export function timeLineOption(
	c: ChartColors,
	lines: TimeLine[],
	opts: {
		format: (v: number) => string;
		gapMs: number;
		from: number;
		to: number;
		max?: number;
		area?: boolean;
		/** Whole numbers only (counts). */
		integer?: boolean;
	}
): ECOption {
	const colors = palette(c);
	// A legend with many long names would cover the plot; past three rows the
	// tooltip and the table view carry the names instead.
	const rows = legendRows(lines.map((l) => l.name));
	const legend = lines.length > 1 && rows <= 3;
	const base = baseOption(c, { legend });
	const y = valueAxis(c, (v) => opts.format(v));
	return {
		...base,
		grid: { ...(base.grid as object), top: legend ? 12 + rows * 20 : 12 },
		tooltip: {
			...(base.tooltip as object),
			trigger: 'axis',
			axisPointer: { type: 'line', lineStyle: { color: c.subtle, type: 'dashed' } },
			valueFormatter: (v) => (v === null || v === undefined ? '—' : opts.format(Number(v)))
		},
		xAxis: {
			type: 'time',
			min: opts.from,
			max: opts.to,
			axisLine: { lineStyle: { color: c.line } },
			axisTick: { show: false },
			axisLabel: { color: c.subtle, fontSize: 11, hideOverlap: true },
			splitLine: { show: false }
		},
		yAxis: { ...y, minInterval: opts.integer ? 1 : 0, min: 0, max: opts.max },
		series: lines.map((l, i) => {
			const color = colors[i % colors.length];
			return {
				type: 'line' as const,
				name: l.name,
				showSymbol: l.data.length <= 2,
				symbolSize: 6,
				connectNulls: false,
				lineStyle: { width: 1.5, color },
				itemStyle: { color },
				areaStyle: opts.area && lines.length === 1 ? { color, opacity: 0.1 } : undefined,
				data: withGaps(l.data, opts.gapMs)
			};
		})
	};
}
