<script lang="ts">
	import { onMount } from 'svelte';
	import { resolve } from '$app/paths';
	import { api } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { can, session } from '#lib/session.svelte.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import { formatNumber } from '#lib/format.ts';
	import { COLOR_NAMES, managesPeople, splitLabels, type Label } from '#lib/people.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import LabelDialog from '#lib/components/people/LabelDialog.svelte';
	import ConfirmDialog from '#lib/components/people/ConfirmDialog.svelte';

	const manage = $derived(managesPeople(session.principal));
	const labels = new Async<{ items: Label[] }>();
	function load() {
		void labels.run((signal) => api.get<{ items: Label[] }>('/api/v1/labels', { signal }), { keep: true });
	}
	onMount(load);

	let editOpen = $state(false);
	let editing = $state<Label | null>(null);
	let deleting = $state<Label | null>(null);
	let deleteOpen = $state(false);

	async function doDelete() {
		const l = deleting;
		if (!l) return;
		await api.del(`/api/v1/labels/${l.id}`);
		toast(`Deleted ${l.name}.`);
		load();
	}

	const split = $derived(splitLabels(labels.data?.items ?? []));
	const sections = $derived([
		{ id: 'groups', title: 'Groups', hint: 'A user is in at most one group.', items: split.groups },
		{ id: 'labels', title: 'Labels', hint: 'A user can have any number of labels.', items: split.labels }
	]);
</script>

<div class="mb-3">
	<a href={resolve('users')} class="inline-flex items-center gap-1 text-sm text-muted hover:text-fg"><Icon name="chevron-left" size={14} /> Users</a>
</div>

<PageHeader title="Labels and groups" description="Tag media users to filter the users list and history.">
	{#snippet actions()}
		<a class="btn" href={resolve('users/people')}>People</a>
		{#if manage}
			<button type="button" class="btn btn-primary" onclick={() => { editing = null; editOpen = true; }}><Icon name="plus" size={14} /> New label or group</button>
		{/if}
	{/snippet}
</PageHeader>

{#if session.principal?.server_scope}
	<Notice kind="info" class="mb-4" title="Member counts include only servers you can see">
		Changing labels and groups needs an account that is not limited to specific servers.
	</Notice>
{/if}

{#if labels.error}
	<ErrorState error={labels.error} what="labels" onretry={load} />
{:else if !labels.data}
	<div class="skeleton h-32" aria-hidden="true"></div>
{:else if labels.data.items.length === 0}
	<div class="card">
		<Empty icon="filter" title="No labels or groups yet">
			{manage ? 'Create one, then assign it to users from their user page.' : 'An administrator has not created any yet.'}
		</Empty>
	</div>
{:else}
	<div class="grid gap-gutter lg:grid-cols-2">
		{#each sections as sec (sec.id)}
			<section class="card" aria-labelledby="{sec.id}-h">
				<header class="px-pad pt-pad pb-2">
					<h2 id="{sec.id}-h" class="text-sm font-semibold">{sec.title}</h2>
					<p class="text-xs text-muted">{sec.hint}</p>
				</header>
				{#if sec.items.length === 0}
					<p class="px-pad pb-pad text-sm text-subtle">None yet.</p>
				{:else}
					<ul class="divide-y divide-line border-t border-line">
						{#each sec.items as l (l.id)}
							<li class="flex flex-wrap items-center justify-between gap-2 px-pad py-2 text-sm">
								<span class="min-w-0">
									<span class="flex items-center gap-2">
										{#if l.color}<span class="inline-block h-2.5 w-2.5 rounded-full" style="background-color: {l.color}" title={COLOR_NAMES[l.color] ?? l.color}></span>{/if}
										<a class="font-medium text-fg hover:underline" href={resolve('users') + `?label_id=${l.id}`}>{l.name}</a>
										<span class="num text-xs text-muted">{formatNumber(l.members)} {l.members === 1 ? 'user' : 'users'}</span>
									</span>
									{#if l.description}<span class="block text-xs text-muted">{l.description}</span>{/if}
								</span>
								<span class="flex gap-1">
									{#if can('history.view')}
										<a class="btn btn-ghost btn-sm" href={resolve('history') + `?label_id=${l.id}&label_name=${encodeURIComponent(l.name)}`}>History<span class="sr-only"> for {l.name}</span></a>
									{/if}
									{#if manage}
										<button type="button" class="btn btn-ghost btn-sm" onclick={() => { editing = l; editOpen = true; }}>Edit<span class="sr-only"> {l.name}</span></button>
										<button type="button" class="btn btn-ghost btn-sm" onclick={() => { deleting = l; deleteOpen = true; }}>Delete<span class="sr-only"> {l.name}</span></button>
									{/if}
								</span>
							</li>
						{/each}
					</ul>
				{/if}
			</section>
		{/each}
	</div>
{/if}

{#if manage}
	<LabelDialog bind:open={editOpen} label={editing} onsaved={load} />
	{#if deleting}
		<ConfirmDialog
			bind:open={deleteOpen}
			title="Delete {deleting.name}?"
			body="It is removed from {deleting.members === 1 ? 'one user' : `${deleting.members} users`}. Accounts and history are not changed."
			confirmLabel="Delete"
			danger
			action={doDelete}
		/>
	{/if}
{/if}
