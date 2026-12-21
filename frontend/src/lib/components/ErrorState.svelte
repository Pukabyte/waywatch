<script lang="ts">
	// Renders an API failure honestly: missing endpoint, no permission, or
	// the server's own message and hint. Never substitutes fake data.
	import { ApiError, errorText } from '../api.ts';
	import Icon from './Icon.svelte';

	interface Props {
		error: unknown;
		/** What could not be loaded, e.g. "play statistics". */
		what?: string;
		onretry?: () => void;
		compact?: boolean;
	}
	let { error, what = 'this data', onretry, compact = false }: Props = $props();

	const info = $derived.by(() => {
		if (error instanceof ApiError) {
			if (error.code === 'not_found_endpoint')
				return {
					title: 'Unavailable',
					message: `This Waywatch server does not provide ${what} yet.`,
					hint: 'Update Waywatch to a build that includes this endpoint.',
					icon: 'info' as const
				};
			if (error.status === 403)
				return {
					title: 'No permission',
					message: error.message,
					hint: error.hint ? `Requires the ${error.hint} permission.` : '',
					icon: 'lock' as const
				};
		}
		const t = errorText(error);
		return { title: `Could not load ${what}`, message: t.message, hint: t.hint, icon: 'alert' as const };
	});
</script>

<div
	class="flex items-start gap-3 text-sm {compact ? 'py-2' : 'rounded-card border border-dashed border-line-strong bg-raised/40 px-4 py-5'}"
	role="status"
>
	<Icon name={info.icon} class="mt-0.5 shrink-0 text-subtle" />
	<div class="min-w-0 flex-1">
		<p class="font-semibold leading-5 text-fg">{info.title}</p>
		<p class="mt-0.5 leading-6 text-muted">{info.message}</p>
		{#if info.hint}<p class="mt-1 text-subtle">{info.hint}</p>{/if}
	</div>
	{#if onretry && info.title !== 'Unavailable' && info.title !== 'No permission'}
		<button type="button" class="btn btn-sm" onclick={onretry}>
			<Icon name="refresh" size={14} /> Retry
		</button>
	{/if}
</div>
