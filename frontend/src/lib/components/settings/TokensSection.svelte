<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { can, session } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatDate, relativeTime } from '../../format.ts';
	import type { ApiToken, Permission, PermissionInfo } from '../../types.ts';
	import Dialog from '../Dialog.svelte';
	import Empty from '../Empty.svelte';
	import { TableSort } from '../../sort.svelte.ts';
	import SortHeader from '../SortHeader.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import CopyButton from './CopyButton.svelte';
	import Section from './Section.svelte';

	const tokens = new Async<ApiToken[]>();
	const perms = new Async<PermissionInfo[]>();

	function load() {
		void tokens.run((signal) =>
			api.get<{ tokens: ApiToken[] }>('/api/v1/auth/tokens', { signal }).then((r) => r.tokens ?? [])
		);
	}

	onMount(() => {
		load();
		void perms.run((signal) =>
			api
				.get<{ permissions: PermissionInfo[] }>('/api/v1/auth/permissions', { signal })
				.then((r) => r.permissions ?? [])
		);
	});

	const grantable = $derived((perms.data ?? []).filter((x) => x.permission !== '*' && can(x.permission)));

	// ------------------------------------------------ create
	let createOpen = $state(false);
	let name = $state('');
	let scopes = $state<Permission[]>([]);
	let ttl = $state('90');
	let busy = $state(false);
	let createError = $state<{ message: string; hint: string } | null>(null);
	let created = $state<{ token: string; note: string } | null>(null);
	let touched = $state(false);

	function openCreate() {
		name = '';
		scopes = [];
		ttl = '90';
		createError = null;
		created = null;
		touched = false;
		createOpen = true;
	}

	async function create(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		createError = null;
		if (!name.trim() || scopes.length === 0) return;
		busy = true;
		try {
			created = await api.post<{ token: string; note: string }>('/api/v1/auth/tokens', {
				name: name.trim(),
				scopes,
				ttl_days: Number(ttl)
			});
			load();
		} catch (err) {
			createError = errorText(err);
		} finally {
			busy = false;
		}
	}

	// ------------------------------------------------ revoke
	let revoking = $state<ApiToken | null>(null);
	let revokeOpen = $state(false);
	let revokeBusy = $state(false);
	let revokeError = $state<{ message: string; hint: string } | null>(null);

	async function revoke() {
		if (!revoking) return;
		revokeBusy = true;
		revokeError = null;
		try {
			await api.del(`/api/v1/auth/tokens/${revoking.id}`);
			toast(`Token “${revoking.name}” revoked.`);
			revokeOpen = false;
			load();
		} catch (err) {
			revokeError = errorText(err);
		} finally {
			revokeBusy = false;
		}
	}
	const sort = new TableSort<ApiToken>({
		name: (t) => t.name,
		created: (t) => t.created_at,
		expires: (t) => t.expires_at,
		used: (t) => t.last_used_at
	});
</script>

<Section
	title="API tokens"
	description="Tokens let scripts and integrations call the Waywatch API with a subset of your permissions."
>
	{#snippet actions()}
		{#if !session.principal?.via_token}
			<button type="button" class="btn btn-primary btn-sm" onclick={openCreate}>
				<Icon name="plus" size={14} /> Create token
			</button>
		{/if}
	{/snippet}

	{#if tokens.error}
		<ErrorState error={tokens.error} what="API tokens" onretry={load} />
	{:else if tokens.loading && !tokens.data}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
	{:else if (tokens.data ?? []).length === 0}
		<Empty icon="key" title="No API tokens">Create a token to use the API from scripts or other tools.</Empty>
	{:else}
		<div class="-mx-pad overflow-x-auto">
			<table class="table">
				<thead>
					<tr>
						<SortHeader key="name" sort={sort.current} onsort={sort.toggle}>Name</SortHeader>
						<th scope="col">Prefix</th>
						<th scope="col">Scopes</th>
						<SortHeader key="created" sort={sort.current} onsort={sort.toggle} first="desc">Created</SortHeader>
						<SortHeader key="expires" sort={sort.current} onsort={sort.toggle}>Expires</SortHeader>
						<SortHeader key="used" sort={sort.current} onsort={sort.toggle} first="desc">Last used</SortHeader>
						<th scope="col"><span class="sr-only">Actions</span></th>
					</tr>
				</thead>
				<tbody>
					{#each sort.apply(tokens.data ?? []) as t (t.id)}
						{@const expired = t.expires_at !== null && t.expires_at < Date.now()}
						<tr>
							<td class="font-medium">{t.name}</td>
							<td class="font-mono text-xs text-muted">{t.prefix}…</td>
							<td>
								<div class="flex max-w-md flex-wrap gap-1">
									{#each t.scopes as s (s)}<span class="badge text-muted">{s}</span>{/each}
								</div>
							</td>
							<td class="num whitespace-nowrap text-muted">{formatDate(t.created_at)}</td>
							<td class="num whitespace-nowrap {expired ? 'text-bad' : 'text-muted'}">
								{t.expires_at ? (expired ? 'Expired ' : '') + formatDate(t.expires_at) : 'Never'}
							</td>
							<td class="whitespace-nowrap text-muted">{t.last_used_at ? relativeTime(t.last_used_at) : 'Never'}</td>
							<td class="text-right">
								<button
									type="button"
									class="btn btn-ghost btn-sm"
									onclick={() => {
										revoking = t;
										revokeError = null;
										revokeOpen = true;
									}}
								>
									<Icon name="trash" size={14} /> Revoke<span class="sr-only"> {t.name}</span>
								</button>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{/if}
</Section>

<Dialog bind:open={createOpen} title={created ? 'Token created' : 'Create API token'} size="md">
	{#if created}
		<div class="space-y-3">
			<Notice kind="warn" title="Copy this token now">
				{created.note || 'It will not be shown again.'}
			</Notice>
			<div class="flex items-center gap-2">
				<code class="min-w-0 flex-1 rounded bg-sunken px-2 py-1.5 font-mono text-xs break-all text-fg">{created.token}</code>
				<CopyButton text={created.token} />
			</div>
			<p class="help">Send it as <code class="font-mono">Authorization: Bearer &lt;token&gt;</code>.</p>
		</div>
	{:else}
		<form id="token-form" class="space-y-4" onsubmit={create} novalidate>
			<div>
				<label class="label" for="tok-name">Name</label>
				<input
					id="tok-name"
					class="input"
					maxlength="100"
					placeholder="e.g. Home Assistant"
					bind:value={name}
					aria-invalid={touched && !name.trim() ? 'true' : undefined}
				/>
				{#if touched && !name.trim()}<p class="help text-bad!">Enter a name.</p>{/if}
			</div>
			<div>
				<label class="label" for="tok-ttl">Expires</label>
				<select id="tok-ttl" class="select" bind:value={ttl}>
					<option value="30">In 30 days</option>
					<option value="90">In 90 days</option>
					<option value="365">In 1 year</option>
					<option value="0">Never</option>
				</select>
			</div>
			<fieldset>
				<legend class="label">Permissions</legend>
				{#if perms.error}
					<ErrorState error={perms.error} what="permissions" compact />
				{:else}
					<div class="grid gap-1.5 sm:grid-cols-2">
						{#each grantable as g (g.permission)}
							<label class="flex items-start gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
								<input type="checkbox" class="checkbox mt-0.5" value={g.permission} bind:group={scopes} />
								<span>
									<span class="block font-mono text-xs text-fg">{g.permission}</span>
									<span class="block text-xs text-muted">{g.description}</span>
								</span>
							</label>
						{/each}
					</div>
				{/if}
				{#if touched && scopes.length === 0}<p class="help text-bad!">Choose at least one permission.</p>{/if}
				<p class="help">You can only grant permissions you hold yourself.</p>
			</fieldset>
			{#if createError}<Notice kind="bad" title={createError.message} hint={createError.hint} />{/if}
		</form>
	{/if}
	{#snippet footer()}
		{#if created}
			<button type="button" class="btn btn-primary" onclick={() => (createOpen = false)}>Done</button>
		{:else}
			<button type="button" class="btn btn-ghost" onclick={() => (createOpen = false)}>Cancel</button>
			<button type="submit" form="token-form" class="btn btn-primary" disabled={busy}>
				{busy ? 'Creating…' : 'Create token'}
			</button>
		{/if}
	{/snippet}
</Dialog>

<Dialog bind:open={revokeOpen} title="Revoke token?" size="sm">
	<p class="text-sm text-muted">
		“{revoking?.name}” stops working immediately. Anything using it will lose access.
	</p>
	{#if revokeError}<Notice kind="bad" class="mt-3" title={revokeError.message} hint={revokeError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (revokeOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-danger" onclick={revoke} disabled={revokeBusy} data-autofocus>
			{revokeBusy ? 'Revoking…' : 'Revoke token'}
		</button>
	{/snippet}
</Dialog>
