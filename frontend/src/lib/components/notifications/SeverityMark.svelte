<script lang="ts">
	// Severity as an icon with a text label (visible or screen-reader only).
	import { SEVERITY_LABELS } from '../../notifications.ts';
	import Icon, { type IconName } from '../Icon.svelte';

	let { severity, showLabel = false }: { severity: string; showLabel?: boolean } = $props();
	const styles: Record<string, { cls: string; icon: IconName }> = {
		info: { cls: 'text-info', icon: 'info' },
		success: { cls: 'text-ok', icon: 'check-circle' },
		warning: { cls: 'text-warn', icon: 'alert' },
		critical: { cls: 'text-bad', icon: 'x-circle' }
	};
	const s = $derived(styles[severity] ?? styles.info);
	const label = $derived(SEVERITY_LABELS[severity] ?? severity);
</script>

{#if showLabel}
	<span class="badge {s.cls}"><Icon name={s.icon} size={12} />{label}</span>
{:else}
	<span class="inline-flex {s.cls}" title={label}>
		<Icon name={s.icon} size={16} />
		<span class="sr-only">{label}:</span>
	</span>
{/if}
