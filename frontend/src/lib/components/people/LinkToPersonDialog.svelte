<script lang="ts">
	// Links one media user to an existing person or to a new one. Linking is
	// always this explicit choice; nothing is linked automatically.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import { nameError, type Person } from '../../people.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		userId: number;
		userName: string;
		serverName: string;
		onlinked?: (p: Person) => void;
	}
	let { open = $bindable(), userId, userName, serverName, onlinked }: Props = $props();

	let people = $state<Person[] | null>(null);
	let mode = $state<'new' | 'existing'>('new');
	let personId = $state('');
	let name = $state('');
	let busy = $state(false);
	let touched = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			name = userName;
			personId = '';
			touched = false;
			error = null;
			void load();
		}
		wasOpen = open;
	});

	async function load() {
		try {
			people = (await api.get<{ items: Person[] }>('/api/v1/people')).items;
			mode = people.length ? 'existing' : 'new';
		} catch (err) {
			error = errorText(err);
		}
	}

	const nameErr = $derived(mode === 'new' ? nameError(name) : '');
	const ready = $derived(mode === 'new' ? !nameErr : personId !== '');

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
					: await api.post<Person>(`/api/v1/people/${personId}/accounts`, { user_id: userId });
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
				<input type="radio" name="lp-mode" value="existing" bind:group={mode} disabled={!people?.length} /> An existing person
			</label>
			<label class="flex items-center gap-2 text-sm">
				<input type="radio" name="lp-mode" value="new" bind:group={mode} /> A new person
			</label>
		</fieldset>
		{#if mode === 'existing'}
			<div>
				<label class="label" for="lp-person">Existing person</label>
				<select id="lp-person" class="select" bind:value={personId} aria-invalid={touched && !personId ? 'true' : undefined}>
					<option value="">Choose…</option>
					{#each people ?? [] as p (p.id)}
						<option value={String(p.id)}>{p.name} ({p.accounts.length} {p.accounts.length === 1 ? 'account' : 'accounts'})</option>
					{/each}
				</select>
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
