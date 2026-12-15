<script lang="ts">
	// Third step: preview, server and user mapping, duplicate check and commit.
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { formatDate, formatDateTime, formatDuration, formatNumber, itemTitles, methodLabel, plural, providerLabel } from '../../format.ts';
	import {
		acceptIdMatches,
		buildMapping,
		initialChoice,
		userChoiceKey,
		type Duplicates,
		type Import,
		type MappingForm,
		type Preview,
		type PreviewUser,
		type UserChoice
	} from '../../imports.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';

	interface Props {
		imp: Import;
		onstarted: (imp: Import) => void;
		onreanalyze: () => void;
	}
	let { imp, onstarted, onreanalyze }: Props = $props();

	const preview = new Async<Preview>();
	const dups = new Async<Duplicates>();
	let form = $state<MappingForm>({ servers: {}, users: {}, defaultUserAction: '', windowMinutes: 5, skipProbable: true, includeAddresses: false });
	let saved = $state(false);
	let saving = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);
	let confirmOpen = $state(false);
	let committing = $state(false);
	let commitError = $state<{ message: string; hint: string } | null>(null);
	let userFilter = $state('');
	let targetUsers = $state<Record<number, { id: number; name: string; remote_id: string }[]>>({});
	let searchFor = $state<Record<number, string>>({});

	function load() {
		void preview.run((signal) =>
			api.get<Preview>(`/api/v1/imports/${imp.id}/preview`, { signal }).then((p) => {
				const servers: MappingForm['servers'] = {};
				for (const s of p.servers ?? []) servers[s.server_key] = s.decided ? s.target_server_id : s.suggested_server_id ?? undefined;
				const users: Record<string, UserChoice> = {};
				for (const u of p.users) users[userChoiceKey(u)] = initialChoice(u);
				form = {
					servers,
					users,
					defaultUserAction: p.mapping.default_user_action ?? '',
					windowMinutes: p.mapping.duplicate_window_minutes,
					skipProbable: p.mapping.skip_probable_duplicates,
					includeAddresses: p.mapping.include_addresses
				};
				saved = p.missing.length === 0 && (p.mapping.servers?.length ?? 0) > 0;
				if (saved) loadDups();
				return p;
			})
		);
	}
	function loadDups() {
		void dups.run((signal) => api.get<Duplicates>(`/api/v1/imports/${imp.id}/duplicates`, { signal }));
	}
	$effect(() => {
		void imp.id;
		load();
	});

	const p = $derived(preview.data);
	const sum = $derived(imp.summary);
	const users = $derived(p?.users ?? []);
	const shownUsers = $derived(
		userFilter.trim()
			? users.filter((u) => `${u.user_name} ${u.user_id}`.toLowerCase().includes(userFilter.trim().toLowerCase()))
			: users
	);
	const built = $derived(buildMapping(form, users));
	const targetName = (id: number | null | undefined) => p?.targets.find((t) => t.id === id)?.name ?? `#${id}`;
	const idMatches = $derived(users.filter((u) => !form.users[userChoiceKey(u)]?.action && u.candidates.filter((c) => c.match === 'id').length === 1).length);

	function changed() {
		saved = false;
		saveError = null;
	}
	function setServer(key: string, v: string) {
		form.servers[key] = v === '' ? undefined : v === 'skip' ? null : Number(v);
		changed();
	}
	function setUser(u: PreviewUser, action: string, mediaUserId: number | null = null) {
		form.users[userChoiceKey(u)] = { action: action as UserChoice['action'], mediaUserId };
		changed();
	}
	function userTarget(u: PreviewUser): number | null {
		const t = form.servers[u.server_key];
		return typeof t === 'number' ? t : null;
	}
	async function searchUsers(serverId: number) {
		const q = searchFor[serverId] ?? '';
		try {
			const r = await api.get<{ items: { id: number; name: string; remote_id: string }[] }>(`/api/v1/imports/targets/${serverId}/users`, { query: { q } });
			targetUsers[serverId] = r.items;
		} catch (err) {
			saveError = errorText(err);
		}
	}
	$effect(() => {
		for (const t of Object.values(form.servers)) {
			if (typeof t === 'number' && !(t in targetUsers)) {
				targetUsers[t] = [];
				void searchUsers(t);
			}
		}
	});

	async function save() {
		if (built.problems.length) return;
		saving = true;
		saveError = null;
		try {
			await api.post(`/api/v1/imports/${imp.id}/mapping`, built.mapping);
			saved = true;
			loadDups();
		} catch (err) {
			saveError = errorText(err);
		} finally {
			saving = false;
		}
	}

	async function commit() {
		committing = true;
		commitError = null;
		try {
			const next = await api.post<Import>(`/api/v1/imports/${imp.id}/commit`, { confirm: true });
			confirmOpen = false;
			onstarted(next);
		} catch (err) {
			commitError = errorText(err);
		} finally {
			committing = false;
		}
	}

	const toImport = $derived.by(() => {
		const d = dups.data;
		if (!d) return null;
		return Math.max(0, d.checked - d.existing - (form.skipProbable ? d.probable : 0));
	});
</script>

<section class="card card-pad" aria-labelledby="imp-sum-h">
	<div class="flex flex-wrap items-start justify-between gap-2">
		<div>
			<h2 id="imp-sum-h" class="text-base font-semibold text-fg">3. Review</h2>
			<p class="mt-0.5 text-sm text-muted">{imp.kind === 'server_pull' ? imp.source_server_name : imp.file_name}</p>
		</div>
		<button type="button" class="btn btn-ghost btn-sm" onclick={onreanalyze}><Icon name="refresh" size={14} /> Change settings and analyze again</button>
	</div>

	<dl class="mt-4 grid grid-cols-2 gap-3 sm:grid-cols-4">
		<div class="rounded-md border border-line p-3"><dt class="text-xs text-muted">Plays ready</dt><dd class="num text-lg font-semibold text-fg">{formatNumber(sum.staged)}</dd></div>
		<div class="rounded-md border border-line p-3"><dt class="text-xs text-muted">Rows with errors</dt><dd class="num text-lg font-semibold {sum.invalid ? 'text-warn' : 'text-fg'}">{formatNumber(sum.invalid)}</dd></div>
		<div class="rounded-md border border-line p-3"><dt class="text-xs text-muted">Repeated in the source</dt><dd class="num text-lg font-semibold text-fg">{formatNumber(sum.duplicates_in_file)}</dd></div>
		<div class="rounded-md border border-line p-3">
			<dt class="text-xs text-muted">Date range</dt>
			<dd class="text-sm font-medium text-fg">{sum.first_started_at ? `${formatDate(sum.first_started_at)} – ${formatDate(sum.last_started_at)}` : '—'}</dd>
		</div>
	</dl>

	<ul class="mt-3 space-y-1 text-sm text-muted">
		{#if sum.approx_start}<li>{formatNumber(sum.approx_start)} start times are approximate (the source records when it first saw a play, or derives the start from the end).</li>{/if}
		{#if sum.derived_stop}<li>{formatNumber(sum.derived_stop)} stop times are derived from the start and the play duration.</li>{/if}
		{#if sum.approx_watched}<li>{formatNumber(sum.approx_watched)} watched times are derived from wall-clock time.</li>{/if}
		{#each sum.notes ?? [] as n (n)}<li>{n}</li>{/each}
	</ul>

	{#if imp.error_count > 0}
		<details class="mt-3 text-sm">
			<summary class="cursor-pointer text-warn">{plural(imp.error_count, 'row')} skipped{imp.error_count > imp.errors.length ? ` (first ${imp.errors.length} shown)` : ''}</summary>
			<ul class="mt-2 max-h-64 space-y-1 overflow-y-auto rounded-md border border-line p-2 font-mono text-xs">
				{#each imp.errors as e, i (i)}<li><span class="text-subtle">{e.row}:</span> {e.message}</li>{/each}
			</ul>
		</details>
	{/if}
</section>

{#if preview.error}
	<div class="card card-pad mt-gutter"><ErrorState error={preview.error} what="the preview" onretry={load} /></div>
{:else if !p}
	<div class="card card-pad mt-gutter space-y-2" role="status" aria-label="Loading preview"><div class="skeleton h-20"></div><div class="skeleton h-40"></div></div>
{:else}
	{#if p.sample.length}
		<section class="card mt-gutter" aria-labelledby="imp-sample-h">
			<h3 id="imp-sample-h" class="eyebrow px-pad pt-4">Sample of parsed plays</h3>
			<div class="overflow-x-auto">
				<table class="table text-sm">
					<thead><tr><th scope="col">Started</th><th scope="col">Title</th><th scope="col">User</th><th scope="col">Client</th><th scope="col">Method</th><th scope="col" class="text-right">Watched</th></tr></thead>
					<tbody>
						{#each p.sample as s, i (i)}
							{@const t = itemTitles({ title: s.play.item.title ?? '', series_title: s.play.item.series_title ?? '', item_type: s.play.item.type ?? 'other', season_number: s.play.item.season_number ?? null, episode_number: s.play.item.episode_number ?? null })}
							<tr>
								<td class="num whitespace-nowrap text-muted">{formatDateTime(s.play.started_at)}{s.play.start_approx ? ' (approx.)' : ''}</td>
								<td class="max-w-[20rem]"><span class="block truncate text-fg">{t.primary}</span>{#if t.secondary}<span class="block truncate text-xs text-muted">{t.secondary}</span>{/if}</td>
								<td class="whitespace-nowrap">{s.play.user_name || s.play.user_id || '—'}</td>
								<td class="max-w-[12rem] truncate text-muted">{s.play.client || '—'}{s.play.device_name ? ` · ${s.play.device_name}` : ''}</td>
								<td class="whitespace-nowrap text-muted">{s.play.method && s.play.method !== 'unknown' ? methodLabel(s.play.method) : 'Not recorded'}</td>
								<td class="num text-right whitespace-nowrap">{formatDuration(s.play.watched_ms)}{s.play.watched_approx ? ' (approx.)' : ''}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		</section>
	{/if}

	<section class="card card-pad mt-gutter" aria-labelledby="imp-map-h">
		<h3 id="imp-map-h" class="text-base font-semibold text-fg">Where the plays go</h3>
		{#if p.targets.length === 0}
			<Notice kind="warn" class="mt-3" title="No server to import into">Add the server these plays belong to first; imported plays always belong to a monitored server.</Notice>
		{/if}
		<div class="mt-3 space-y-3">
			{#each p.servers ?? [] as s (s.server_key)}
				{@const cur = form.servers[s.server_key]}
				<div class="grid gap-2 rounded-md border border-line p-3 sm:grid-cols-[1fr_18rem] sm:items-center">
					<div class="text-sm">
						<p class="font-medium text-fg">{s.server_name || s.server_key || 'Plays without a server'}</p>
						<p class="text-muted">{plural(s.plays, 'play')} · {formatDate(s.first_started_at)} – {formatDate(s.last_started_at)}</p>
						{#if s.suggested_server_id && !s.decided}
							<p class="text-xs text-subtle">
								Suggested: {targetName(s.suggested_server_id)} ({s.suggested_by === 'server_id' ? 'same server id' : s.suggested_by === 'source' ? 'the server it was read from' : s.suggested_by === 'name' ? 'same name and platform' : 'the only server'}). Check it before saving.
							</p>
						{/if}
					</div>
					<div>
						<label class="sr-only" for="imp-srv-{s.server_key}">Target server for {s.server_name || s.server_key}</label>
						<select id="imp-srv-{s.server_key}" class="select" value={cur === undefined ? '' : cur === null ? 'skip' : String(cur)} onchange={(e) => setServer(s.server_key, e.currentTarget.value)}>
							<option value="">Choose…</option>
							{#each p.targets as t (t.id)}<option value={String(t.id)}>{t.name} ({providerLabel(t.provider)})</option>{/each}
							<option value="skip">Do not import these plays</option>
						</select>
					</div>
				</div>
			{/each}
		</div>
	</section>

	<section class="card card-pad mt-gutter" aria-labelledby="imp-users-h">
		<div class="flex flex-wrap items-end justify-between gap-2">
			<div>
				<h3 id="imp-users-h" class="text-base font-semibold text-fg">Users</h3>
				<p class="mt-0.5 max-w-3xl text-sm text-muted">
					Decide whose account each source user is. Matches are suggestions only: a matching name does not mean the same
					person, so nothing is linked until you choose it.
				</p>
			</div>
			<div class="flex flex-wrap gap-2">
				{#if idMatches > 0}
					<button type="button" class="btn btn-sm" onclick={() => { form.users = acceptIdMatches(users, form.users); changed(); }}>
						<Icon name="check" size={14} /> Link {plural(idMatches, 'same-id match', 'same-id matches')}
					</button>
				{/if}
				{#if users.length > 8}
					<input class="input w-48" type="search" placeholder="Filter users" aria-label="Filter users" bind:value={userFilter} />
				{/if}
			</div>
		</div>
		{#if p.users_truncated}
			<Notice kind="info" class="mt-3">Showing the {formatNumber(p.users.length)} users with the most plays of {formatNumber(p.users_total)}; the default below applies to the rest.</Notice>
		{/if}

		<div class="mt-3 overflow-x-auto">
			<table class="table text-sm">
				<thead><tr><th scope="col">Source user</th><th scope="col" class="text-right">Plays</th><th scope="col">Suggestions</th><th scope="col">Decision</th></tr></thead>
				<tbody>
					{#each shownUsers as u (userChoiceKey(u))}
						{@const c = form.users[userChoiceKey(u)] ?? { action: '', mediaUserId: null }}
						{@const target = userTarget(u)}
						<tr>
							<td class="align-top">
								<span class="block font-medium text-fg">{u.user_name || '(no name)'}</span>
								{#if u.user_id}<span class="block font-mono text-xs text-subtle">{u.user_id}</span>{/if}
							</td>
							<td class="num text-right align-top">{formatNumber(u.plays)}</td>
							<td class="align-top text-xs">
								{#each u.candidates as m (m.media_user_id)}
									<button type="button" class="link block text-left" disabled={!target} onclick={() => setUser(u, 'map', m.media_user_id)}>
										{m.name} — {m.match === 'id' ? 'same account id' : 'same name only; confirm it is the same person'}
									</button>
								{:else}
									<span class="text-subtle">{target ? 'No match on the target server' : 'Choose the target server first'}</span>
								{/each}
							</td>
							<td class="min-w-[16rem] align-top">
								<label class="sr-only" for="imp-u-{u.user_key}">Decision for {u.user_name || u.user_id}</label>
								<select id="imp-u-{u.user_key}" class="select" value={c.action} onchange={(e) => setUser(u, e.currentTarget.value, c.mediaUserId)}>
									<option value="">{form.defaultUserAction ? `Default (${form.defaultUserAction === 'skip' ? 'skip' : 'import without a linked user'})` : 'Undecided'}</option>
									<option value="map" disabled={!target}>Link to an existing user…</option>
									{#if p.can_create_users && u.user_id}<option value="create" disabled={!target}>Add as a user of the target server</option>{/if}
									<option value="unlinked">Import without a linked user</option>
									<option value="skip">Skip this user's plays</option>
								</select>
								{#if c.action === 'map' && target}
									{@const opts = [...u.candidates.map((m) => ({ id: m.media_user_id, name: m.name, remote_id: m.remote_id })), ...(targetUsers[target] ?? []).filter((x) => !u.candidates.some((m) => m.media_user_id === x.id))]}
									<div class="mt-1.5 flex gap-1.5">
										<label class="sr-only" for="imp-mu-{u.user_key}">Existing user</label>
										<select id="imp-mu-{u.user_key}" class="select" value={c.mediaUserId ? String(c.mediaUserId) : ''} onchange={(e) => setUser(u, 'map', Number(e.currentTarget.value) || null)}>
											<option value="">Choose a user…</option>
											{#each opts as o (o.id)}<option value={String(o.id)}>{o.name}</option>{/each}
										</select>
									</div>
									<div class="mt-1.5 flex gap-1.5">
										<input class="input" type="search" placeholder="Search users of {targetName(target)}" aria-label="Search users of {targetName(target)}" value={searchFor[target] ?? ''} oninput={(e) => (searchFor[target] = e.currentTarget.value)} onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void searchUsers(target); } }} />
										<button type="button" class="btn btn-sm" onclick={() => searchUsers(target)}><Icon name="search" size={14} /><span class="sr-only">Search</span></button>
									</div>
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>

		<div class="mt-4 max-w-md">
			<label class="label" for="imp-default">Users without a decision</label>
			<select id="imp-default" class="select" bind:value={form.defaultUserAction} onchange={changed}>
				<option value="">Must be decided one by one</option>
				<option value="unlinked">Import without a linked user</option>
				<option value="skip">Skip their plays</option>
			</select>
		</div>
	</section>

	<section class="card card-pad mt-gutter" aria-labelledby="imp-dup-h">
		<h3 id="imp-dup-h" class="text-base font-semibold text-fg">Duplicates and privacy</h3>
		<p class="mt-0.5 max-w-3xl text-sm text-muted">
			Rows imported before (same source row) are always skipped. A probable duplicate is an existing play of the same item by
			the same user on the same server that started within the window, for example one Waywatch recorded live.
		</p>
		<div class="mt-3 grid max-w-3xl gap-3 sm:grid-cols-2">
			<div>
				<label class="label" for="imp-win">Duplicate window (minutes)</label>
				<input id="imp-win" class="input" type="number" min="0" max="120" step="1" bind:value={form.windowMinutes} oninput={changed} />
			</div>
			<label class="flex items-center gap-2 self-end text-sm">
				<input type="checkbox" bind:checked={form.skipProbable} onchange={changed} /> Skip probable duplicates
			</label>
			{#if sum.with_address > 0}
				<label class="flex items-start gap-2 text-sm sm:col-span-2">
					<input type="checkbox" class="mt-1" bind:checked={form.includeAddresses} onchange={changed} />
					<span>
						Import client IP addresses ({formatNumber(sum.with_address)} plays have one)
						<span class="block text-xs text-subtle">Off by default. The IP storage setting under Settings → Privacy applies to imported addresses too.</span>
					</span>
				</label>
			{/if}
		</div>

		{#each built.problems as pr (pr)}<p class="mt-2 text-xs text-warn">{pr}</p>{/each}
		{#if saveError}<Notice kind="bad" class="mt-3" title={saveError.message} hint={saveError.hint} />{/if}

		<div class="mt-4 flex flex-wrap items-center gap-2">
			<button type="button" class="btn" disabled={saving || built.problems.length > 0 || saved} onclick={save}>
				<Icon name="check" size={14} /> {saving ? 'Saving…' : saved ? 'Mapping saved' : 'Save mapping and check duplicates'}
			</button>
			{#if saved}
				{#if dups.error}
					<ErrorState error={dups.error} what="the duplicate check" onretry={loadDups} compact />
				{:else if dups.data}
					<p class="text-sm text-muted">
						Of {formatNumber(dups.data.checked)} plays for mapped servers: {formatNumber(dups.data.existing)} already imported,
						{formatNumber(dups.data.probable)} probable {dups.data.probable === 1 ? 'duplicate' : 'duplicates'}{form.skipProbable ? ' (skipped)' : ' (kept)'}.
					</p>
				{:else}
					<span class="text-sm text-muted" role="status">Checking for duplicates…</span>
				{/if}
			{/if}
		</div>
	</section>

	<div class="mt-gutter flex justify-end">
		<button type="button" class="btn btn-primary" disabled={!saved || !dups.data} onclick={() => { commitError = null; confirmOpen = true; }}>
			Import plays…
		</button>
	</div>
{/if}

<Dialog bind:open={confirmOpen} title="Import these plays?" size="sm" initialFocus="[data-autofocus]">
	<p class="text-sm text-muted">
		{#if toImport !== null}Up to {plural(toImport, 'play')}{:else}The plays{/if} will be added to your history and statistics,
		marked as imported. Users and servers are mapped as you chose. If the import stops or you cancel it, everything it added is
		removed again; afterwards you can roll the whole import back from the list of imports.
	</p>
	{#if form.skipProbable === false && (dups.data?.probable ?? 0) > 0}
		<Notice kind="warn" class="mt-3">{plural(dups.data?.probable ?? 0, 'probable duplicate')} will be imported as well.</Notice>
	{/if}
	{#if commitError}<Notice kind="bad" class="mt-3" title={commitError.message} hint={commitError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" data-autofocus onclick={() => (confirmOpen = false)}>Cancel</button>
		<button type="button" class="btn btn-primary" disabled={committing} onclick={commit}>{committing ? 'Starting…' : 'Import'}</button>
	{/snippet}
</Dialog>
