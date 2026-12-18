<script lang="ts">
	// The Overview: a dashboard each account can arrange (see docs/dashboard.md).
	import { resolve } from '$app/paths';
	import { directory } from '#lib/directory.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import Dashboard from '#lib/components/dashboard/Dashboard.svelte';
	import Empty from '#lib/components/Empty.svelte';
</script>

<Dashboard>
	{#if directory.list && directory.list.length === 0 && can('servers.manage')}
		<div class="card mb-gutter">
			<Empty icon="servers" title="Add your first media server">
				Waywatch needs an Emby, Jellyfin, Plex or Silo server to monitor.
				{#snippet action()}<a class="btn btn-primary" href={resolve('servers') + '?add=1'}>Add a server</a>{/snippet}
			</Empty>
		</div>
	{/if}
</Dashboard>
