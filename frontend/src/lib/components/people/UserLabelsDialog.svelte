<script lang="ts">
	// Chooses the group (at most one) and labels of one media user.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import { splitLabels, toggleLabel, withGroup, type Label, type LabelRef } from '../../people.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		userId: number;
		userName: string;
		current: readonly LabelRef[];
		onsaved?: (labels: LabelRef[]) => void;
	}
	let { open = $bindable(), userId, userName, current, onsaved }: Props = $props();

	let all = $state<Label[] | null>(null);
	let selected = $state<number[]>([]);
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			selected = current.map((l) => l.id);
			error = null;
			void load();
		}
		wasOpen = open;
	});

	async function load() {
		try {
			all = (await api.get<{ items: Label[] }>('/api/v1/labels')).items;
		} catch (err) {
			error = errorText(err);
		}
	}

	const split = $derived(splitLabels(all ?? []));
	const group = $derived(split.groups.find((g) => selected.includes(g.id))?.id ?? null);

	async function save() {
		busy = true;
		error = null;
		try {
			const res = await api.put<{ labels: LabelRef[] }>(`/api/v1/users/${userId}/labels`, { label_ids: selected });
			toast(`Saved the labels of ${userName}.`);
			open = false;
			onsaved?.(res.labels);
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title="Labels for {userName}" description="A user can be in one group and have any number of labels." size="sm">
	{#if !all && !error}
		<div class="space-y-2" role="status" aria-label="Loading labels"><div class="skeleton h-6"></div><div class="skeleton h-6"></div></div>
	{:else if all && all.length === 0}
		<p class="text-sm text-muted">No labels or groups exist yet. Create them on the Labels page.</p>
	{:else if all}
		<div class="space-y-4">
			<div>
				<label class="label" for="ul-group">Group</label>
				<select
					id="ul-group"
					class="select"
					value={group === null ? '' : String(group)}
					onchange={(e) => (selected = withGroup(selected, all ?? [], e.currentTarget.value ? Number(e.currentTarget.value) : null))}
				>
					<option value="">No group</option>
					{#each split.groups as g (g.id)}<option value={String(g.id)}>{g.name}</option>{/each}
				</select>
			</div>
			<fieldset>
				<legend class="label">Labels</legend>
				{#if split.labels.length === 0}
					<p class="text-sm text-subtle">No labels exist yet.</p>
				{:else}
					<div class="grid gap-1 sm:grid-cols-2">
						{#each split.labels as l (l.id)}
							<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
								<input
									type="checkbox"
									class="checkbox"
									checked={selected.includes(l.id)}
									onchange={(e) => (selected = toggleLabel(selected, l.id, e.currentTarget.checked))}
								/>
								{l.name}
							</label>
						{/each}
					</div>
				{/if}
			</fieldset>
		</div>
	{/if}
	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="button" class="btn btn-primary" disabled={!all || busy} onclick={save}>{busy ? 'Saving…' : 'Save labels'}</button>
	{/snippet}
</Dialog>
