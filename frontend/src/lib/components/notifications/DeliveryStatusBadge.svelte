<script lang="ts">
	// Delivery status as icon + text, never colour alone.
	import { statusLabel } from '../../notifications.ts';
	import Icon, { type IconName } from '../Icon.svelte';

	let { status }: { status: string } = $props();
	const styles: Record<string, { cls: string; icon: IconName }> = {
		queued: { cls: 'text-info', icon: 'history' },
		retrying: { cls: 'text-warn', icon: 'refresh' },
		sent: { cls: 'text-ok', icon: 'check-circle' },
		failed: { cls: 'text-bad', icon: 'x-circle' },
		suppressed: { cls: 'text-subtle', icon: 'eye-off' },
		dropped: { cls: 'text-warn', icon: 'alert' }
	};
	const s = $derived(styles[status] ?? { cls: 'text-muted', icon: 'info' as IconName });
</script>

<span class="badge {s.cls}"><Icon name={s.icon} size={12} />{statusLabel(status)}</span>
