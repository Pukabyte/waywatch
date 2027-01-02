import type { AutomatedRule } from './rules.ts';
export type ManagedMonitor = {
	available: boolean;
	username: string;
	server_id: number;
	service_id?: number;
	config?: { enabled: boolean; thresholds: Record<string, number> };
};
export type DisplayRow =
	| { kind: 'native'; rule: AutomatedRule }
	| { kind: 'monitor' };
/** Display-only rows. Source-managed monitors never become execution-engine rules. */
export function apiMonitorRows(
	rules: AutomatedRule[],
	monitor: ManagedMonitor | null
): DisplayRow[] {
	return [
		...rules.map((rule) => ({ kind: 'native' as const, rule })),
		...(monitor?.available && monitor.config
			? [{ kind: 'monitor' as const }]
			: [])
	];
}
