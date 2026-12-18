<script lang="ts">
	// Creates a person or renames one.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import { nameError, type Person } from '../../people.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		/** The person to rename; null creates a new one. */
		person: Person | null;
		onsaved?: (p: Person) => void;
	}
	let { open = $bindable(), person, onsaved }: Props = $props();

	let name = $state('');
	let notes = $state('');
	let touched = $state(false);
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);
	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			name = person?.name ?? '';
			notes = person?.notes ?? '';
			touched = false;
			error = null;
		}
		wasOpen = open;
	});
	const nameErr = $derived(nameError(name));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		if (nameErr) return;
		busy = true;
		error = null;
		try {
			const body = { name: name.trim(), notes: notes.trim() };
			const p = person ? await api.patch<Person>(`/api/v1/people/${person.id}`, body) : await api.post<Person>('/api/v1/people', body);
			toast(person ? `Saved ${p.name}.` : `Created ${p.name}. Link accounts to it next.`);
			open = false;
			onsaved?.(p);
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title={person ? `Edit ${person.name}` : 'New person'} size="sm">
	<form id="person-form" class="space-y-4" onsubmit={submit} novalidate>
		<div>
			<label class="label" for="pd-name">Name</label>
			<input id="pd-name" class="input" bind:value={name} autocomplete="off" aria-invalid={touched && nameErr ? 'true' : undefined} aria-describedby="pd-name-err" />
			{#if touched && nameErr}<p id="pd-name-err" class="mt-1 text-xs text-bad">{nameErr}</p>{/if}
		</div>
		<div>
			<label class="label" for="pd-notes">Notes <span class="text-subtle">(optional)</span></label>
			<textarea id="pd-notes" class="textarea" rows="3" maxlength="1000" bind:value={notes}></textarea>
		</div>
		{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="person-form" class="btn btn-primary" disabled={busy}>{busy ? 'Saving…' : person ? 'Save' : 'Create person'}</button>
	{/snippet}
</Dialog>
