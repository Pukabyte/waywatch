<script lang="ts">
	import { can } from '../../session.svelte.ts';
	import Icon from '../Icon.svelte';
	import DeleteHistoryDialog from '../privacy/DeleteHistoryDialog.svelte';
	import GeoCard from '../privacy/GeoCard.svelte';
	import IpSettingsCard from '../privacy/IpSettingsCard.svelte';
	import MinWatchCard from '../privacy/MinWatchCard.svelte';
	import RetentionCard from '../privacy/RetentionCard.svelte';
	import StorageCard from '../privacy/StorageCard.svelte';
	import Section from './Section.svelte';

	let storage = $state<StorageCard>();
	let deleteOpen = $state(false);
</script>

<div class="space-y-gutter">
	<StorageCard bind:this={storage} />
	<MinWatchCard />
	<IpSettingsCard />
	<GeoCard />
	<RetentionCard onrun={() => storage?.load()} />
	{#if can('history.delete')}
		<Section
			title="Delete history"
			description="Remove finished plays by server, user or date range. To forget one person, open their user profile."
		>
			<button type="button" class="btn" onclick={() => (deleteOpen = true)}>
				<Icon name="trash" size={14} /> Delete history…
			</button>
		</Section>
		<DeleteHistoryDialog bind:open={deleteOpen} ondeleted={() => storage?.load()} />
	{/if}
</div>
