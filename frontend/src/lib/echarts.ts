// Tree-shaken ECharts: only the charts and components Waywatch uses.
// Imported lazily by Chart.svelte so pages without charts stay small.
import * as echarts from 'echarts/core';
import { BarChart, LineChart } from 'echarts/charts';
import {
	AriaComponent,
	GridComponent,
	LegendComponent,
	TooltipComponent
} from 'echarts/components';
import { SVGRenderer } from 'echarts/renderers';
import type { BarSeriesOption, LineSeriesOption } from 'echarts/charts';
import type {
	GridComponentOption,
	LegendComponentOption,
	TooltipComponentOption,
	AriaComponentOption
} from 'echarts/components';
import type { ComposeOption } from 'echarts/core';

echarts.use([
	BarChart,
	LineChart,
	GridComponent,
	TooltipComponent,
	LegendComponent,
	AriaComponent,
	SVGRenderer
]);

export type ECOption = ComposeOption<
	| BarSeriesOption
	| LineSeriesOption
	| GridComponentOption
	| LegendComponentOption
	| TooltipComponentOption
	| AriaComponentOption
>;

export { echarts };
