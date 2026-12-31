<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { directory } from '../../directory.svelte.ts';
	import { session } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatDate, providerLabel, relativeTime } from '../../format.ts';
	import type { Account, Role } from '../../types.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import RolesSection from './RolesSection.svelte';
	import Section from './Section.svelte';

	const accounts = new Async<Account[]>();
	const roles = new Async<Role[]>();

	function load() {
		void accounts.run((signal) =>
			api.get<{ accounts: Account[] }>('/api/v1/accounts', { signal }).then((r) => r.accounts ?? [])
		);
		void roles.run((signal) => api.get<{ roles: Role[] }>('/api/v1/roles', { signal }).then((r) => r.roles ?? []));
	}

	onMount(() => {
		load();
		if (!directory.list) void directory.load();
	});

	function serverNames(scope: number[] | null): string {
		if (!scope) return 'All servers';
		if (scope.length === 0) return 'No servers';
		return scope.map((id) => directory.name(id)).join(', ');
	}

	// ------------------------------------------------ create and edit
	let open = $state(false);
	let editing = $state<Account | null>(null);
	let disabled = $state(false);
	let username = $state('');
	let password = $state('');
	let confirm = $state('');
	let roleId = $state<number | ''>('');
	let scope = $state<number[]>([]);
	let busy = $state(false);
	let touched = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	const usernameError = $derived(
		!username.trim()
			? 'Enter a username.'
			: !/^[A-Za-z0-9._@-]{2,64}$/.test(username.trim())
				? '2 to 64 characters: letters, digits and . _ - @'
				: ''
	);
	const passwordError = $derived(password.length < 10 ? 'At least 10 characters.' : '');
	const confirmError = $derived(confirm !== password ? 'The passwords do not match.' : '');

	function openDialog(a: Account | null) {
		editing = a;
		username = password = confirm = '';
		roleId = a?.role_id ?? roles.data?.find((r) => r.name === 'viewer')?.id ?? '';
		scope = [...(a?.server_scope ?? [])];
		disabled = a?.disabled ?? false;
		touched = false;
		error = null;
		open = true;
	}

	async function saveEdit(a: Account) {
		busy = true;
		try {
			// The servers are only sent when they were changed: an empty choice means all of them.
			const same = JSON.stringify([...scope].sort()) === JSON.stringify([...(a.server_scope ?? [])].sort());
			await api.patch(`/api/v1/accounts/${a.id}`, {
				role_id: roleId,
				disabled,
				...(same ? {} : { server_scope: scope.length ? scope : null })
			});
			toast(`Account “${a.username}” saved.`);
			open = false;
			load();
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}

	async function create(e: SubmitEvent) {
		e.preventDefault();
		if (editing) return saveEdit(editing);
		touched = true;
		error = null;
		if (usernameError || passwordError || confirmError || roleId === '') return;
		busy = true;
		try {
			await api.post('/api/v1/accounts', {
				username: username.trim(),
				password,
				role_id: roleId,
				server_scope: scope.length ? scope : null
			});
			toast(`Account “${username.trim()}” created.`);
			open = false;
			load();
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}

	const selectedRole = $derived(roles.data?.find((r) => r.id === roleId) ?? null);
	const sort = new TableSort<Account>({
		name: (a) => a.username,
		role: (a) => a.role,
		totp: (a) => a.totp_enabled,
		status: (a) => !a.disabled,
		created: (a) => a.created_at,
		login: (a) => a.last_login_at
	});
</script>

<div class="space-y-5">
	<Section title="Accounts" description="People who can sign in to Waywatch, and what their role allows.">
		{#snippet actions()}
			<button type="button" class="btn btn-primary btn-sm" onclick={() => openDialog(null)} disabled={!roles.data}>
				<Icon name="plus" size={14} /> Create account
			</button>
		{/snippet}

		{#if accounts.error}
			<ErrorState error={accounts.error} what="accounts" onretry={load} />
		{:else if accounts.loading && !accounts.data}
			<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
		{:else if (accounts.data ?? []).length === 0}
			<Empty icon="users" title="No accounts" />
		{:else}
			<div class="-mx-pad overflow-x-auto">
				<table class="table">
					<thead>
						<tr>
							<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Username</SortHeader>
							<SortHeader key="role" sort={sort.current} onsort={sort.toggle}>Role</SortHeader>
							<th scope="col">Servers</th>
							<SortHeader key="totp" sort={sort.current} onsort={sort.toggle}>Two-factor</SortHeader>
							<SortHeader key="status" sort={sort.current} onsort={sort.toggle}>Status</SortHeader>
							<SortHeader key="created" sort={sort.current} onsort={sort.toggle} first="desc">Created</SortHeader>
							<SortHeader key="login" sort={sort.current} onsort={sort.toggle} first="desc">Last sign-in</SortHeader>
							<th scope="col"><span class="sr-only">Actions</span></th>
						</tr>
					</thead>
					<tbody>
						{#each sort.apply(accounts.data ?? []) as a (a.id)}
							<tr>
								<td class="font-medium">{a.username}</td>
								<td class="first-letter:uppercase">{a.role}</td>
								<td class="max-w-xs truncate text-muted" title={serverNames(a.server_scope)}>{serverNames(a.server_scope)}</td>
								<td>
									{#if a.totp_enabled}<span class="badge text-ok">On</span>{:else}<span class="badge text-subtle">Off</span>{/if}
								</td>
								<td>
									{#if a.disabled}<span class="badge text-bad">Disabled</span>{:else}<span class="badge text-ok">Active</span>{/if}
								</td>
								<td class="num whitespace-nowrap text-muted">{formatDate(a.created_at)}</td>
								<td class="whitespace-nowrap text-muted">{a.last_login_at ? relativeTime(a.last_login_at) : 'Never'}</td>
								<td class="text-right">
									{#if a.id !== session.principal?.id}
										<button type="button" class="btn btn-sm" aria-label="Edit {a.username}" onclick={() => openDialog(a)} disabled={!roles.data}>Edit</button>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</Section>

	<RolesSection {roles} onchange={load} />
</div>

<Dialog bind:open title={editing ? `Edit ${editing.username}` : 'Create account'} size="md">
	<form id="acct-form" class="space-y-4" onsubmit={create} novalidate>
		{#if !editing}
			<div>
				<label class="label" for="acct-user">Username</label>
				<input
					id="acct-user"
					class="input"
					autocomplete="off"
					maxlength="64"
					bind:value={username}
					aria-invalid={touched && usernameError ? 'true' : undefined}
					aria-describedby="acct-user-help"
				/>
				<p id="acct-user-help" class="help {touched && usernameError ? 'text-bad!' : ''}">
					{touched && usernameError ? usernameError : 'Letters, digits and . _ - @'}
				</p>
			</div>
			<div class="grid gap-4 sm:grid-cols-2">
				<div>
					<label class="label" for="acct-pw">Password</label>
					<input
						id="acct-pw"
						class="input"
						type="password"
						autocomplete="new-password"
						bind:value={password}
						aria-invalid={touched && passwordError ? 'true' : undefined}
						aria-describedby="acct-pw-help"
					/>
					<p id="acct-pw-help" class="help {touched && passwordError ? 'text-bad!' : ''}">At least 10 characters.</p>
				</div>
				<div>
					<label class="label" for="acct-pw2">Confirm password</label>
					<input
						id="acct-pw2"
						class="input"
						type="password"
						autocomplete="new-password"
						bind:value={confirm}
						aria-invalid={touched && confirmError ? 'true' : undefined}
					/>
					{#if touched && confirmError}<p class="help text-bad!">{confirmError}</p>{/if}
				</div>
			</div>
		{/if}
		<div>
			<label class="label" for="acct-role">Role</label>
			<select id="acct-role" class="select" bind:value={roleId} aria-invalid={touched && roleId === '' ? 'true' : undefined}>
				<option value="" disabled>Choose a role</option>
				{#each roles.data ?? [] as r (r.id)}
					<option value={r.id}>{r.name}{r.description ? ` — ${r.description}` : ''}</option>
				{/each}
			</select>
			{#if selectedRole}
				<p class="help">
					{selectedRole.permissions.includes('*') ? 'All permissions.' : selectedRole.permissions.join(', ')}
				</p>
			{/if}
		</div>
		<fieldset>
			<legend class="label">Server access</legend>
			{#if directory.options.length === 0}
				<p class="text-sm text-muted">All servers (none configured yet).</p>
			{:else}
				<div class="grid gap-1 sm:grid-cols-2">
					{#each directory.options as o (o.id)}
						<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
							<input type="checkbox" class="checkbox" value={o.id} bind:group={scope} />
							{o.name} <span class="text-xs text-subtle">({providerLabel(o.provider)})</span>
						</label>
					{/each}
				</div>
				<p class="help">Leave all unchecked to allow every server, including ones added later.</p>
			{/if}
		</fieldset>
		{#if editing}
			<label class="flex items-start gap-2 text-sm">
				<input type="checkbox" class="checkbox mt-0.5" bind:checked={disabled} />
				<span>Disabled<span class="block text-xs text-muted">Signs the account out and stops its API tokens. Nothing is deleted.</span></span>
			</label>
		{/if}
		{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
	</form>
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="acct-form" class="btn btn-primary" disabled={busy}>
			{editing ? (busy ? 'Saving…' : 'Save changes') : busy ? 'Creating…' : 'Create account'}
		</button>
	{/snippet}
</Dialog>
