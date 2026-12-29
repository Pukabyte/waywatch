<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, qs } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { can, session } from '#lib/session.svelte.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { formatHours, formatNumber, plural, relativeTime } from '#lib/format.ts';
	import { combinedCaption, managesPeople, suggestionTargets, type Person, type Suggestion } from '#lib/people.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Pagination from '#lib/components/Pagination.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import PersonDialog from '#lib/components/people/PersonDialog.svelte';
	import AddAccountDialog from '#lib/components/people/AddAccountDialog.svelte';
	import ConfirmDialog from '#lib/components/people/ConfirmDialog.svelte';

	const manage = $derived(managesPeople(session.principal));
	const scoped = $derived(Boolean(session.principal?.server_scope));
	const people = new Async<{ total: number; items: Person[] }>();
	const suggestions = new Async<{ items: Suggestion[]; limit: number }>();

	const LIMIT = 25;
	const q = $derived(page.url.searchParams.get('q') ?? '');
	const offset = $derived(Math.max(0, Number(page.url.searchParams.get('offset')) || 0));
	// svelte-ignore state_referenced_locally
	let search = $state(q);
	let timer: ReturnType<typeof setTimeout> | null = null;

	function setQuery(nq: string, no: number) {
		void goto(resolve('users/people') + qs({ q: nq, offset: no || null }), { replace: true, reset: false });
	}
	function onSearch() {
		if (timer) clearTimeout(timer);
		timer = setTimeout(() => setQuery(search.trim(), 0), 300);
	}

	function loadPeople() {
		void people.get('/api/v1/people', { q, limit: LIMIT, offset });
	}
	function load() {
		loadPeople();
		if (manage) void suggestions.run((signal) => api.get<{ items: Suggestion[]; limit: number }>('/api/v1/people/suggestions', { signal }), { keep: true });
	}
	$effect(() => {
		untrack(load);
		return () => {
			if (timer) clearTimeout(timer);
		};
	});
	let first = true;
	$effect(() => {
		void q;
		void offset;
		if (first) first = false;
		else untrack(loadPeople);
	});
	// Deleting the last person of a page leaves it empty: go back to the last one with people.
	$effect(() => {
		const d = people.data;
		if (d && !people.loading && d.items.length === 0 && d.total > 0 && offset >= d.total) setQuery(q, Math.floor((d.total - 1) / LIMIT) * LIMIT);
	});

	let editOpen = $state(false);
	let editing = $state<Person | null>(null);
	let addOpen = $state(false);
	let adding = $state<Person | null>(null);
	let confirm = $state<{ title: string; body: string; label: string; danger: boolean; action: () => Promise<void> } | null>(null);
	let confirmOpen = $state(false);

	function ask(c: NonNullable<typeof confirm>) {
		confirm = c;
		confirmOpen = true;
	}

	function unlink(p: Person, a: Person['accounts'][number]) {
		ask({
			title: `Unlink ${a.name} on ${a.server_name}?`,
			body: `The account stops counting towards ${p.name}. The account and its history are kept.`,
			label: 'Unlink account',
			danger: false,
			action: async () => {
				await api.del(`/api/v1/people/${p.id}/accounts/${a.id}`);
				toast(`Unlinked ${a.name} from ${p.name}.`);
				load();
			}
		});
	}

	function remove(p: Person) {
		ask({
			title: `Delete ${p.name}?`,
			body: `Its ${p.accounts.length === 1 ? 'account is' : `${p.accounts.length} accounts are`} unlinked. No account, play or history is deleted.`,
			label: 'Delete person',
			danger: true,
			action: async () => {
				await api.del(`/api/v1/people/${p.id}`);
				toast(`Deleted ${p.name}; its accounts were unlinked.`);
				load();
			}
		});
	}

	function accept(s: Suggestion) {
		const ids = suggestionTargets(s);
		const names = s.accounts.filter((a) => ids.includes(a.id)).map((a) => `${a.name} on ${a.server_name}`);
		ask({
			title: s.person_id ? `Link to ${s.person_name}?` : `Link ${names.length} accounts as one person?`,
			body: `This links ${names.join(', ')}${s.person_id ? ` to ${s.person_name}` : ` to a new person named “${s.accounts[0].name.trim()}”`}. A matching name is not proof that the accounts belong to the same person; link them only if you know they do.`,
			label: 'Link accounts',
			danger: false,
			action: async () => {
				if (s.person_id) {
					for (const id of ids) await api.post(`/api/v1/people/${s.person_id}/accounts`, { user_id: id });
				} else {
					await api.post('/api/v1/people', { name: s.accounts[0].name.trim(), user_ids: ids });
				}
				toast('Linked the accounts.');
				load();
			}
		});
	}

	const list = $derived(people.data?.items ?? []);
	const total = $derived(people.data?.total ?? 0);
	const sugg = $derived(suggestions.data?.items ?? []);
</script>

<div class="mb-3">
	<a href={resolve('users')} class="inline-flex items-center gap-1 text-sm text-muted hover:text-fg"><Icon name="chevron-left" size={14} /> Users</a>
</div>

<PageHeader title="People" description="Media server accounts that belong to the same person, linked by an administrator or automatically when the name matches on another server.">
	{#snippet actions()}
		<a class="btn" href={resolve('users/labels')}>Labels and groups</a>
		{#if manage}
			<button type="button" class="btn btn-primary" onclick={() => { editing = null; editOpen = true; }}><Icon name="plus" size={14} /> New person</button>
		{/if}
	{/snippet}
</PageHeader>

{#if scoped}
	<Notice kind="info" class="mb-4" title="Only accounts on the servers you can see are shown">
		Totals are combined over those accounts only. Linking accounts needs an account that is not limited to specific servers.
	</Notice>
{:else if can('users.manage') === false}
	<p class="mb-4 text-sm text-muted">You can view people. Linking accounts needs the “Link users, manage labels and server accounts” permission.</p>
{/if}

{#if manage && sugg.length}
	<section class="card mb-5" aria-labelledby="sugg-h">
		<header class="px-pad pt-pad pb-2">
			<h2 id="sugg-h" class="text-sm font-semibold">Suggestions</h2>
			<p class="text-xs text-muted">
				Accounts with the same name on different servers. These are only suggestions: nothing is linked until you confirm.
				{#if sugg.length >= (suggestions.data?.limit ?? 50)}Showing the first {suggestions.data?.limit}.{/if}
			</p>
		</header>
		<ul class="divide-y divide-line">
			{#each sugg as s, i (i)}
				<li class="flex flex-wrap items-center justify-between gap-3 px-pad py-3">
					<div class="min-w-0 text-sm">
						<p class="text-xs text-subtle">Suggestion · {s.reason}{#if s.person_id} · {s.person_name} already has some of them{/if}</p>
						<p class="mt-1 flex flex-wrap gap-1.5">
							{#each s.accounts as a (a.id)}
								<span class="badge {a.person_id ? 'text-subtle' : 'text-fg'}">{a.name} · {a.server_name}</span>
							{/each}
						</p>
					</div>
					<button type="button" class="btn btn-sm" onclick={() => accept(s)}>
						<Icon name="link" size={13} /> {s.person_id ? `Add to ${s.person_name}` : 'Link as one person'}…
					</button>
				</li>
			{/each}
		</ul>
	</section>
{/if}

{#if q || total > 0}
	<div class="mb-4 flex flex-wrap items-center gap-3">
		<div class="relative w-full max-w-sm">
			<label for="people-search" class="sr-only">Search people</label>
			<Icon name="search" size={14} class="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-subtle" />
			<input id="people-search" type="search" class="input pl-8" placeholder="Search by person or account name" bind:value={search} oninput={onSearch} autocomplete="off" />
		</div>
		<p class="num text-sm text-muted" aria-live="polite">{plural(total, 'person', 'people')}</p>
	</div>
{/if}

{#if people.error}
	<ErrorState error={people.error} what="people" onretry={load} />
{:else if !people.data}
	<div class="space-y-2" aria-hidden="true">{#each [0, 1, 2] as i (i)}<div class="skeleton h-24"></div>{/each}</div>
{:else if list.length === 0 && q}
	<div class="card">
		<Empty icon="users" title="No matching people">No person or linked account has a name like “{q}”.</Empty>
	</div>
{:else if list.length === 0}
	<div class="card">
		<Empty icon="users" title="No linked people yet">
			{manage ? 'Create a person and link the accounts that belong to them, or confirm a suggestion above.' : 'An administrator has not linked any accounts yet.'}
		</Empty>
	</div>
{:else}
	<ul class="space-y-3 {people.loading ? 'opacity-70' : ''}">
		{#each list as p (p.id)}
			<li class="card" aria-labelledby="person-{p.id}">
				<header class="flex flex-wrap items-start justify-between gap-3 px-pad pt-pad">
					<div class="min-w-0">
						<h2 id="person-{p.id}" class="text-base font-semibold text-fg">{p.name}</h2>
						{#if p.notes}<p class="mt-0.5 text-sm text-muted">{p.notes}</p>{/if}
						<p class="num mt-1 text-xs text-muted">
							<span class="text-subtle">{combinedCaption(p.accounts.length)}:</span>
							{formatNumber(p.plays)} plays · {formatHours(p.watched_ms)} · active {relativeTime(p.last_activity_at, clock.now)}
						</p>
					</div>
					<div class="flex flex-wrap gap-2">
						{#if can('history.view')}
							<a class="btn btn-sm" href={resolve('history') + `?person_id=${p.id}&person_name=${encodeURIComponent(p.name)}`}>History</a>
						{/if}
						{#if manage}
							<button type="button" class="btn btn-sm" onclick={() => { adding = p; addOpen = true; }}><Icon name="link" size={13} /> Link account<span class="sr-only"> to {p.name}</span></button>
							<button type="button" class="btn btn-sm" onclick={() => { editing = p; editOpen = true; }}><Icon name="edit" size={13} /> Edit<span class="sr-only"> {p.name}</span></button>
							<button type="button" class="btn btn-sm" onclick={() => remove(p)}><Icon name="trash" size={13} /> Delete<span class="sr-only"> {p.name}</span></button>
						{/if}
					</div>
				</header>
				{#if p.accounts.length === 0}
					<p class="px-pad py-3 text-sm text-subtle">No accounts linked yet.</p>
				{:else}
					<ul class="mt-2 divide-y divide-line border-t border-line">
						{#each p.accounts as a (a.id)}
							<li class="flex flex-wrap items-center justify-between gap-2 px-pad py-2 text-sm">
								<span class="flex min-w-0 items-center gap-2">
									<a class="truncate font-medium text-fg hover:underline" href={resolve(`users/${a.id}`)}>{a.name}</a>
									<span class="truncate text-muted">{a.server_name}</span>
									<ProviderBadge provider={a.provider} />
									{#if a.is_disabled}<span class="badge text-subtle">Disabled</span>{/if}
								</span>
								<span class="flex items-center gap-3">
									<span class="num text-xs text-muted">{formatNumber(a.plays)} plays · {formatHours(a.watched_ms)}</span>
									{#if manage}
										<button type="button" class="btn btn-ghost btn-sm" onclick={() => unlink(p, a)}>Unlink<span class="sr-only"> {a.name} on {a.server_name}</span></button>
									{/if}
								</span>
							</li>
						{/each}
					</ul>
				{/if}
			</li>
		{/each}
	</ul>
	{#if total > LIMIT}
		<div class="mt-4"><Pagination {total} limit={LIMIT} {offset} onchange={(o) => setQuery(q, o)} /></div>
	{/if}
{/if}

{#if manage}
	<PersonDialog bind:open={editOpen} person={editing} onsaved={load} />
	{#if adding}<AddAccountDialog bind:open={addOpen} person={adding} onlinked={load} />{/if}
{/if}
{#if confirm}
	<ConfirmDialog bind:open={confirmOpen} title={confirm.title} body={confirm.body} confirmLabel={confirm.label} danger={confirm.danger} action={confirm.action} />
{/if}
