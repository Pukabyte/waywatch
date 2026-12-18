<script lang="ts">
	// Creates or edits a label or group.
	import { api, errorText } from '../../api.ts';
	import { toast } from '../../toast.svelte.ts';
	import { COLOR_NAMES, LABEL_COLORS, nameError, type Label, type LabelKind } from '../../people.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		open: boolean;
		label: Label | null;
		onsaved?: (l: Label) => void;
	}
	let { open = $bindable(), label, onsaved }: Props = $props();

	let name = $state('');
	let kind = $state<LabelKind>('label');
	let color = $state('');
	let description = $state('');
	let touched = $state(false);
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);
	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			name = label?.name ?? '';
			kind = label?.kind ?? 'label';
			color = label?.color ?? '';
			description = label?.description ?? '';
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
			const body = { name: name.trim(), kind, color, description: description.trim() };
			const l = label ? await api.patch<Label>(`/api/v1/labels/${label.id}`, body) : await api.post<Label>('/api/v1/labels', body);
			toast(label ? `Saved ${l.name}.` : `Created ${l.kind} ${l.name}.`);
			open = false;
			onsaved?.(l);
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title={label ? `Edit ${label.name}` : 'New label or group'} size="sm">
	<form id="label-form" class="space-y-4" onsubmit={submit} novalidate>
		<div>
			<label class="label" for="ld-name">Name</label>
			<input id="ld-name" class="input" bind:value={name} autocomplete="off" aria-invalid={touched && nameErr ? 'true' : undefined} aria-describedby="ld-name-err" />
			{#if touched && nameErr}<p id="ld-name-err" class="mt-1 text-xs text-bad">{nameErr}</p>{/if}
		</div>
		<fieldset class="space-y-1">
			<legend class="label">Type</legend>
			<label class="flex items-center gap-2 text-sm"><input type="radio" name="ld-kind" value="label" bind:group={kind} /> Label: a user can have any number</label>
			<label class="flex items-center gap-2 text-sm"><input type="radio" name="ld-kind" value="group" bind:group={kind} /> Group: a user is in at most one</label>
		</fieldset>
		<div>
			<label class="label" for="ld-color">Colour</label>
			<select id="ld-color" class="select" bind:value={color}>
				{#each LABEL_COLORS as c (c)}<option value={c}>{COLOR_NAMES[c]}</option>{/each}
			</select>
		</div>
		<div>
			<label class="label" for="ld-desc">Description <span class="text-subtle">(optional)</span></label>
			<input id="ld-desc" class="input" maxlength="300" bind:value={description} autocomplete="off" />
		</div>
		{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="label-form" class="btn btn-primary" disabled={busy}>{busy ? 'Saving…' : label ? 'Save' : 'Create'}</button>
	{/snippet}
</Dialog>
