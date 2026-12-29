<script lang="ts">
	// Adds an unlinked media account to a person, chosen by searching names.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import type { PeopleUserList, Person } from '../../people.ts';
	import { formatNumber } from '../../format.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';
	import ProviderBadge from '../ProviderBadge.svelte';

	interface Props {
		open: boolean;
		person: Person;
		onlinked?: (p: Person) => void;
	}
	let { open = $bindable(), person, onlinked }: Props = $props();

	let q = $state('');
	let results = $state<PeopleUserList | null>(null);
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);
	let timer: ReturnType<typeof setTimeout> | undefined;
	let ctrl: AbortController | null = null;

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			q = person.name;
			error = null;
			void search();
		}
		wasOpen = open;
	});

	async function search() {
		ctrl?.abort();
		const c = new AbortController();
		ctrl = c;
		try {
			const r = await api.get<PeopleUserList>('/api/v1/users', { query: { q: q.trim(), linked: 0, sort: 'match', limit: 20 }, signal: c.signal });
			if (!c.signal.aborted) results = r;
		} catch (err) {
			if (!c.signal.aborted) error = errorText(err);
		}
	}

	function onInput() {
		clearTimeout(timer);
		timer = setTimeout(() => void search(), 250);
	}

	async function add(id: number, name: string, server: string) {
		busy = true;
		error = null;
		try {
			const p = await api.post<Person>(`/api/v1/people/${person.id}/accounts`, { user_id: id });
			toast(`Linked ${name} on ${server} to ${p.name}.`);
			open = false;
			onlinked?.(p);
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title="Link an account to {person.name}" description="Only accounts that are not linked to anyone are listed." size="md">
	<label class="label" for="aa-q">Search accounts</label>
	<input id="aa-q" type="search" class="input" bind:value={q} oninput={onInput} autocomplete="off" />
	<div class="mt-3" aria-live="polite">
		{#if !results}
			<div class="skeleton h-8"></div>
		{:else if results.items.length === 0}
			<p class="text-sm text-muted">No unlinked accounts match.</p>
		{:else}
			<ul class="divide-y divide-line">
				{#each results.items as u (u.id)}
					<li class="flex items-center justify-between gap-3 py-2">
						<span class="flex min-w-0 items-center gap-2 text-sm">
							<span class="truncate font-medium text-fg">{u.name}</span>
							<span class="truncate text-muted">{u.server_name}</span>
							<ProviderBadge provider={u.provider} />
						</span>
						<button type="button" class="btn btn-sm" disabled={busy} onclick={() => add(u.id, u.name, u.server_name)}>
							Link<span class="sr-only"> {u.name} on {u.server_name}</span>
						</button>
					</li>
				{/each}
			</ul>
			{#if results.total > results.items.length}
				<p class="mt-2 text-xs text-muted">The {results.items.length} closest of {formatNumber(results.total)}. Keep typing to narrow them down.</p>
			{/if}
		{/if}
	</div>
	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Close</button>
	{/snippet}
</Dialog>
