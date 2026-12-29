<script lang="ts">
	// Links one media user to an existing person or to a new one. Linking is
	// always this explicit choice; nothing is linked automatically.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import { nameError, type Person } from '../../people.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';
	import SearchPicker, { type PickOption } from '../SearchPicker.svelte';
	import { searchPeople } from '../../pickers.ts';

	interface Props {
		open: boolean;
		userId: number;
		userName: string;
		serverName: string;
		onlinked?: (p: Person) => void;
	}
	let { open = $bindable(), userId, userName, serverName, onlinked }: Props = $props();

	let anyone = $state(false);
	let mode = $state<'new' | 'existing'>('new');
	let person = $state<PickOption | null>(null);
	let name = $state('');
	let busy = $state(false);
	let touched = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			name = userName;
			person = null;
			touched = false;
			error = null;
			void load();
		}
		wasOpen = open;
	});

	async function load() {
		try {
			anyone = (await api.get<{ total: number }>('/api/v1/people', { query: { limit: 1 } })).total > 0;
			mode = anyone ? 'existing' : 'new';
		} catch (err) {
			error = errorText(err);
		}
	}

	const nameErr = $derived(mode === 'new' ? nameError(name) : '');
	const ready = $derived(mode === 'new' ? !nameErr : person !== null);

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		if (!ready) return;
		busy = true;
		error = null;
		try {
			const p =
				mode === 'new'
					? await api.post<Person>('/api/v1/people', { name: name.trim(), user_ids: [userId] })
					: await api.post<Person>(`/api/v1/people/${person?.id}/accounts`, { user_id: userId });
			toast(`Linked ${userName} on ${serverName} to ${p.name}.`);
			open = false;
			onlinked?.(p);
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title="Link {userName} to a person" description="Accounts linked to one person are counted together where Waywatch says so." size="sm">
	<form id="link-person-form" class="space-y-4" onsubmit={submit} novalidate>
		<fieldset class="space-y-1">
			<legend class="label">Person</legend>
			<label class="flex items-center gap-2 text-sm">
				<input type="radio" name="lp-mode" value="existing" bind:group={mode} disabled={!anyone} /> An existing person
			</label>
			<label class="flex items-center gap-2 text-sm">
				<input type="radio" name="lp-mode" value="new" bind:group={mode} /> A new person
			</label>
		</fieldset>
		{#if mode === 'existing'}
			<div>
				<label class="label" for="lp-person">Existing person</label>
				{#if open}
					<SearchPicker id="lp-person" bind:selected={person} search={searchPeople(userName)} placeholder="Type a name or an account" invalid={touched && !person} describedby="lp-person-err" />
				{/if}
				{#if touched && !person}<p id="lp-person-err" class="mt-1 text-xs text-bad">Choose a person from the list.</p>{/if}
			</div>
		{:else}
			<div>
				<label class="label" for="lp-name">Name of the new person</label>
				<input id="lp-name" class="input" bind:value={name} autocomplete="off" aria-invalid={touched && nameErr ? 'true' : undefined} aria-describedby="lp-name-err" />
				{#if touched && nameErr}<p id="lp-name-err" class="mt-1 text-xs text-bad">{nameErr}</p>{/if}
			</div>
		{/if}
		{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="link-person-form" class="btn btn-primary" disabled={busy}>{busy ? 'Linking…' : 'Link account'}</button>
	{/snippet}
</Dialog>
