// ECharts option builders for the analytics page.
import type { ECOption } from '../../echarts.ts';
import {
	barStyle,
	baseOption,
	categoryAxis,
	valueAxis,
	type ChartColors
} from '../../charts.ts';
import { formatCompact, formatNumber } from '../../format.ts';

export interface StackSeries {
	name: string;
	color: string;
	values: number[];
}

/** Stacked bars over time (plays by playback method). */
export function stackedOption(c: ChartColors, labels: string[], series: StackSeries[]): ECOption {
	const base = baseOption(c, { legend: true });
	return {
		...base,
		tooltip: {
			...(base.tooltip as object),
			trigger: 'axis',
			axisPointer: { type: 'shadow', shadowStyle: { color: c.line, opacity: 0.35 } },
			valueFormatter: (v) => formatNumber(Number(v))
		},
		xAxis: categoryAxis(c, labels),
		yAxis: valueAxis(c, (v) => formatCompact(v)),
		series: series.map((s, i) => ({
			type: 'bar' as const,
			name: s.name,
			stack: 'total',
			barMaxWidth: 22,
			itemStyle: barStyle(s.color, c, i === series.length - 1),
			emphasis: { focus: 'series' as const },
			data: s.values
		}))
	};
}

/** Single line/area over time. */
export function lineOption(
	c: ChartColors,
	labels: string[],
	values: number[],
	opts: { name: string; color?: string; step?: boolean; area?: boolean; format?: (v: number) => string }
): ECOption {
	const color = opts.color ?? c.accent;
	const fmt = opts.format ?? formatNumber;
	const base = baseOption(c);
	return {
		...base,
		tooltip: {
			...(base.tooltip as object),
			trigger: 'axis',
			axisPointer: { type: 'line', lineStyle: { color: c.subtle, type: 'dashed' } },
			valueFormatter: (v) => fmt(Number(v))
		},
		xAxis: categoryAxis(c, labels, { boundaryGap: false }),
		yAxis: valueAxis(c, (v) => fmt(v)),
		series: [
			{
				type: 'line',
				name: opts.name,
				step: opts.step ? 'middle' : undefined,
				showSymbol: values.length <= 1,
				symbolSize: 8,
				lineStyle: { width: 2, color },
				itemStyle: { color },
				areaStyle: opts.area
					? { opacity: 0.22, color: { type: 'linear', x: 0, y: 0, x2: 0, y2: 1, colorStops: [{ offset: 0, color }, { offset: 1, color: 'transparent' }] } }
					: undefined,
				data: values
			}
		]
	};
}
