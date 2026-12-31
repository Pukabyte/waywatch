<script lang="ts">
	// Roles: the built-in ones, and custom ones an administrator puts together.
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { can } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { plural } from '../../format.ts';
	import type { Permission, PermissionInfo, Role } from '../../types.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import ConfirmDialog from '../people/ConfirmDialog.svelte';
	import Section from './Section.svelte';

	let { roles, onchange }: { roles: Async<Role[]>; onchange: () => void } = $props();

	const perms = new Async<PermissionInfo[]>();
	onMount(() => {
		void perms.run((signal) =>
			api.get<{ permissions: PermissionInfo[] }>('/api/v1/auth/permissions', { signal }).then((r) => r.permissions ?? [])
		);
	});
	const describe = (p: Permission) => perms.data?.find((x) => x.permission === p)?.description ?? p;

	let open = $state(false);
	let editing = $state<Role | null>(null);
	let name = $state('');
	let description = $state('');
	let chosen = $state<Permission[]>([]);
	let touched = $state(false);
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	let deleting = $state<Role | null>(null);
	let deleteOpen = $state(false);

	function edit(r: Role | null) {
		editing = r;
		name = r?.name ?? '';
		description = r?.description ?? '';
		chosen = [...(r?.permissions ?? [])];
		touched = false;
		error = null;
		open = true;
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		error = null;
		if (name.trim().length < 2 || chosen.length === 0) return;
		busy = true;
		const body = { name: name.trim(), description: description.trim(), permissions: chosen };
		try {
			if (editing) await api.put(`/api/v1/roles/${editing.id}`, body);
			else await api.post('/api/v1/roles', body);
			toast(`Role “${body.name}” saved.`);
			open = false;
			onchange();
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}

	async function remove() {
		if (!deleting) return;
		await api.del(`/api/v1/roles/${deleting.id}`);
		toast(`Role “${deleting.name}” deleted.`);
		onchange();
	}
</script>

<Section title="Roles" description="What each role may see and do. A changed role applies to its accounts at once.">
	{#snippet actions()}
		<button type="button" class="btn btn-sm" onclick={() => edit(null)} disabled={!perms.data}><Icon name="plus" size={14} /> New role</button>
	{/snippet}
	{#if roles.error}
		<ErrorState error={roles.error} what="roles" compact onretry={onchange} />
	{:else if !roles.data}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
	{:else}
		<ul class="-my-3 divide-y divide-line" aria-label="Roles">
			{#each roles.data as r (r.id)}
				<li class="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 py-3 text-sm">
					<div class="min-w-0 flex-1">
						<p class="font-medium text-fg">
							{r.name}
							{#if r.builtin}<span class="badge ml-1 text-subtle">Built-in</span>{/if}
						</p>
						{#if r.description}<p class="text-xs text-muted">{r.description}</p>{/if}
						<details class="mt-1 text-xs text-muted">
							<summary class="cursor-pointer hover:text-fg">
								{r.permissions.includes('*') ? 'All permissions' : plural(r.permissions.length, 'permission')}, {plural(r.accounts, 'account')}
							</summary>
							<ul class="mt-1 list-disc space-y-0.5 pl-5">
								{#each r.permissions as p (p)}<li>{p === '*' ? 'Everything, including what later versions add' : describe(p)}</li>{/each}
							</ul>
						</details>
					</div>
					{#if !r.builtin}
						<div class="flex gap-2">
							<button type="button" class="btn btn-sm" aria-label="Edit {r.name}" onclick={() => edit(r)} disabled={!perms.data}>Edit</button>
							<button type="button" class="btn btn-sm" aria-label="Delete {r.name}" onclick={() => { deleting = r; deleteOpen = true; }}>Delete</button>
						</div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
</Section>

<Dialog bind:open title={editing ? 'Edit role' : 'New role'} size="lg">
	<form id="role-form" class="space-y-4" onsubmit={save} novalidate>
		<div>
			<label class="label" for="role-name">Name</label>
			<input id="role-name" class="input" maxlength="40" autocomplete="off" bind:value={name} aria-invalid={touched && name.trim().length < 2 ? 'true' : undefined} />
			{#if touched && name.trim().length < 2}<p class="help text-bad!">At least 2 characters.</p>{/if}
		</div>
		<div>
			<label class="label" for="role-desc">Description (optional)</label>
			<input id="role-desc" class="input" maxlength="200" autocomplete="off" bind:value={description} />
		</div>
		<fieldset>
			<legend class="label">Permissions</legend>
			<div class="grid gap-1 sm:grid-cols-2">
				{#each perms.data ?? [] as g (g.permission)}
					<label class="flex items-start gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
						<input type="checkbox" class="checkbox mt-0.5" value={g.permission} bind:group={chosen} disabled={!can(g.permission)} />
						<span>
							<span class="block text-fg">{g.description}</span>
							<span class="block font-mono text-xs text-muted">{g.permission}</span>
						</span>
					</label>
				{/each}
			</div>
			{#if touched && chosen.length === 0}<p class="help text-bad!">Choose at least one permission.</p>{/if}
			<p class="help">You can only grant permissions you hold yourself. Managing accounts, settings and the audit log also need an account that is not limited to some servers.</p>
		</fieldset>
		{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="role-form" class="btn btn-primary" disabled={busy}>{busy ? 'Saving…' : 'Save role'}</button>
	{/snippet}
</Dialog>

{#if deleting}
	<ConfirmDialog
		bind:open={deleteOpen}
		title="Delete the role “{deleting.name}”?"
		body="This cannot be undone. A role that accounts still use is not deleted; give them another role first."
		confirmLabel="Delete"
		danger
		action={remove}
	/>
{/if}
