// ECharts option builders for the analytics page.
import type { ECOption } from '../../echarts.ts';
import {
	barStyle,
	baseOption,
	categoryAxis,
	valueAxis,
	type ChartColors
} from '../../charts.ts';
import { formatCompact, formatHours, formatNumber } from '../../format.ts';

export interface HBarDatum {
	label: string;
	value: number;
	color?: string;
}

function truncate(s: string, n = 22): string {
	return s.length > n ? s.slice(0, n - 1) + '…' : s;
}

/** Horizontal ranked bars; values labelled at the bar end in text ink. */
export function hbarOption(
	c: ChartColors,
	data: HBarDatum[],
	opts: { name: string; format?: (v: number) => string } = { name: 'Plays' }
): ECOption {
	const fmt = opts.format ?? formatNumber;
	const base = baseOption(c);
	return {
		...base,
		grid: { left: 8, right: 48, top: 4, bottom: 4, containLabel: true },
		tooltip: {
			...(base.tooltip as object),
			trigger: 'axis',
			axisPointer: { type: 'shadow', shadowStyle: { color: c.line, opacity: 0.35 } },
			valueFormatter: (v) => fmt(Number(v))
		},
		xAxis: { ...valueAxis(c, (v) => formatCompact(v)), splitNumber: 3 },
		yAxis: categoryAxis(
			c,
			data.map((d) => d.label),
			{
				inverse: true,
				axisLabel: {
					color: c.muted,
					fontSize: 11,
					formatter: (v: string) => truncate(v)
				}
			}
		),
		series: [
			{
				type: 'bar',
				name: opts.name,
				barMaxWidth: 16,
				data: data.map((d) => ({
					value: d.value,
					itemStyle: {
						color: d.color ?? c.dp,
						borderRadius: [0, 3, 3, 0]
					}
				})),
				label: {
					show: true,
					position: 'right',
					color: c.muted,
					fontSize: 11,
					formatter: (p) => fmt(Number(p.value))
				}
			}
		]
	};
}

/** Vertical single-series bars (hour of day, day of week). */
export function vbarOption(
	c: ChartColors,
	labels: string[],
	values: number[],
	opts: { name: string; color?: string; format?: (v: number) => string }
): ECOption {
	const fmt = opts.format ?? formatNumber;
	const base = baseOption(c);
	return {
		...base,
		tooltip: {
			...(base.tooltip as object),
			trigger: 'axis',
			axisPointer: { type: 'shadow', shadowStyle: { color: c.line, opacity: 0.35 } },
			valueFormatter: (v) => fmt(Number(v))
		},
		xAxis: categoryAxis(c, labels),
		yAxis: valueAxis(c, (v) => formatCompact(v)),
		series: [
			{
				type: 'bar',
				name: opts.name,
				barMaxWidth: 22,
				itemStyle: barStyle(opts.color ?? c.dp, c),
				data: values
			}
		]
	};
}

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
				areaStyle: opts.area ? { color, opacity: 0.12 } : undefined,
				data: values
			}
		]
	};
}

export const hoursFmt = (ms: number) => formatHours(ms);
