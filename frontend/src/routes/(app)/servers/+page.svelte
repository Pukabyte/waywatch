<script lang="ts">
	import { onMount } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, errorText } from '#lib/api.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { directory } from '#lib/directory.svelte.ts';
	import { live } from '#lib/live.svelte.ts';
	import { can } from '#lib/session.svelte.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import { hasCap, isAvailable } from '#lib/capabilities.ts';
	import { serverTabs } from '#lib/server-log.ts';
	import { formatDateTime, formatPercent, relativeTime } from '#lib/format.ts';
	import type { Server, ServerChecks } from '#lib/types.ts';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import ServerForm from '#lib/components/ServerForm.svelte';
	import CapabilityMatrix from '#lib/components/CapabilityMatrix.svelte';
	import ProviderBadge from '#lib/components/ProviderBadge.svelte';
	import StatusDot from '#lib/components/StatusDot.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Icon from '#lib/components/Icon.svelte';

	const manage = can('servers.manage');
	const tabs = serverTabs(can);
	let addOpen = $state(false);
	let addKey = $state(0);
	let editing = $state<Server | null>(null);
	let editOpen = $state(false);
	let deleting = $state<Server | null>(null);
	let deleteOpen = $state(false);
	let deleteName = $state('');
	let deleteBusy = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);
	let busy = $state<Record<number, string>>({});
	let expanded = $state<Record<number, boolean>>({});
	let checks = $state<Record<number, ServerChecks | 'error'>>({});

	const servers = $derived(directory.list ?? []);

	async function loadChecks(list: Server[]) {
		await Promise.all(
			list.map(async (s) => {
				try {
					checks[s.id] = await api.get<ServerChecks>(`/api/v1/servers/${s.id}/checks`, { query: { hours: 24 } });
				} catch {
					checks[s.id] = 'error';
				}
			})
		);
	}

	$effect(() => {
		const list = directory.list;
		if (list) void loadChecks(list);
	});

	onMount(() => {
		void directory.load();
		if (manage && page.url.searchParams.get('add') === '1') {
			addOpen = true;
			void goto(resolve('servers'), { replace: true, reset: false });
		}
	});

	function status(s: Server): string {
		if (!s.enabled) return 'disabled';
		return live.snapshots[s.id]?.status ?? s.status ?? 'unknown';
	}

	async function act(s: Server, kind: 'toggle' | 'refresh') {
		busy[s.id] = kind;
		try {
			if (kind === 'refresh') {
				await api.post(`/api/v1/servers/${s.id}/refresh`, {});
				toast(`Reconnecting to ${s.name} and re-detecting capabilities.`, 'info');
			} else {
				await api.patch(`/api/v1/servers/${s.id}`, {
					name: s.name,
					provider: s.provider,
					url: s.url,
					api_key: '',
					tls_skip_verify: s.tls_skip_verify,
					enabled: !s.enabled
				});
				toast(`${s.name} ${s.enabled ? 'disabled' : 'enabled'}.`);
			}
			await directory.load();
		} catch (err) {
			const t = errorText(err);
			toast(`${t.message}${t.hint ? ` ${t.hint}` : ''}`, 'bad', 8000);
		} finally {
			delete busy[s.id];
		}
	}

	function openEdit(s: Server) {
		editing = s;
		editOpen = true;
	}
	function openDelete(s: Server) {
		deleting = s;
		deleteName = '';
		deleteError = null;
		deleteOpen = true;
	}

	async function confirmDelete(e: SubmitEvent) {
		e.preventDefault();
		if (!deleting || deleteName !== deleting.name) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/servers/${deleting.id}`, { query: { confirm: deleting.name } });
			toast(`${deleting.name} and its history were deleted.`);
			deleteOpen = false;
			await directory.load();
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleteBusy = false;
		}
	}

	function capsSummary(s: Server) {
		const all = Object.values(s.capabilities ?? {});
		return { avail: all.filter((c) => isAvailable(c?.support)).length, total: all.length };
	}
</script>

<PageHeader title="Servers" description="Media servers Waywatch monitors, their health and what each one supports.">
	{#snippet actions()}
		{#if manage}
			<button type="button" class="btn btn-primary" onclick={() => { addKey++; addOpen = true; }}>
				<Icon name="plus" size={14} /> Add server
			</button>
		{/if}
	{/snippet}
</PageHeader>

{#if directory.error && !directory.list}
	<ErrorState error={new Error(directory.error)} what="servers" onretry={() => directory.load()} />
{:else if !directory.list}
	<div class="space-y-3">{#each [0, 1] as i (i)}<div class="skeleton h-36 rounded-card"></div>{/each}</div>
{:else if servers.length === 0}
	<div class="card">
		<Empty icon="servers" title="No servers yet">
			Add an Emby, Jellyfin, Plex or Silo server to start monitoring.
			{#snippet action()}
				{#if manage}<button type="button" class="btn btn-primary" onclick={() => (addOpen = true)}><Icon name="plus" size={14} /> Add server</button>{/if}
			{/snippet}
		</Empty>
	</div>
{:else}
	<ul class="space-y-gutter">
		{#each servers as s (s.id)}
			{@const st = status(s)}
			{@const ck = checks[s.id]}
			{@const snap = live.snapshots[s.id]}
			{@const cs = capsSummary(s)}
			<li class="card" aria-labelledby="srv-{s.id}">
				<div class="flex flex-wrap items-start gap-x-6 gap-y-3 p-pad">
					<div class="min-w-0 flex-1 basis-64">
						<div class="flex flex-wrap items-center gap-2">
							<h2 id="srv-{s.id}" class="text-base font-semibold">{s.name}</h2>
							<ProviderBadge provider={s.provider} />
							<StatusDot status={st} />
							{#if s.tls_skip_verify}<span class="badge text-warn" title="TLS certificate verification is disabled for this server"><Icon name="alert" size={11} />TLS not verified</span>{/if}
						</div>
						<p class="mt-1 truncate font-mono text-xs text-muted">{s.url}</p>
						{#if (st === 'offline' || st === 'unknown') && (snap?.message || s.status_message)}
							<p class="mt-1 text-xs text-bad">{snap?.message || s.status_message}</p>
						{/if}
					</div>
					<dl class="grid grid-cols-2 gap-x-6 gap-y-1 text-xs sm:grid-cols-4">
						<div><dt class="text-subtle">Version</dt><dd class="text-fg">{s.version || '—'}</dd></div>
						<div><dt class="text-subtle">Last seen</dt><dd class="num text-fg" title={formatDateTime(s.last_seen_at)}>{relativeTime(s.last_seen_at, clock.now)}</dd></div>
						<div>
							<dt class="text-subtle">Uptime (24 h)</dt>
							<dd class="num text-fg" title={ck && ck !== 'error' ? ck.definition : undefined}>
								{#if ck === undefined}…{:else if ck === 'error'}—{:else if ck.uptime_pct === null}No checks yet{:else}{formatPercent(ck.uptime_pct, ck.uptime_pct < 99.95 ? 1 : 0)}{#if ck.avg_latency_ms !== null}<span class="text-subtle">{' · '}{Math.round(ck.avg_latency_ms)} ms</span>{/if}{/if}
							</dd>
						</div>
						<div>
							<dt class="text-subtle">Updates</dt>
							<dd class="text-fg">{snap ? (snap.realtime ? 'Real-time push' : 'Polling') : '—'}</dd>
						</div>
					</dl>
				</div>
				<div class="flex flex-wrap items-center gap-1 border-t border-line px-2 py-1.5">
					<button type="button" class="btn btn-ghost btn-sm" aria-expanded={!!expanded[s.id]} aria-controls="caps-{s.id}" onclick={() => (expanded[s.id] = !expanded[s.id])}>
						<Icon name={expanded[s.id] ? 'chevron-up' : 'chevron-down'} size={14} />
						Capabilities <span class="num text-subtle">{cs.avail}/{cs.total}</span>
					</button>
					{#each tabs as t (t.id)}
						{#if s.enabled && hasCap(s.capabilities, t.cap)}
							<a class="btn btn-ghost btn-sm" href={resolve(`servers/${s.id}`) + `?tab=${t.id}`} aria-label="{t.label} of {s.name}"><Icon name={t.icon} size={14} /> {t.label}</a>
						{/if}
					{/each}
					{#if manage}
						<!-- On a phone the four actions share a row of their own. -->
						<div class="flex items-center gap-1 max-sm:w-full max-sm:justify-between sm:ml-auto">
						<button type="button" class="btn btn-ghost btn-sm" disabled={!!busy[s.id] || !s.enabled} onclick={() => act(s, 'refresh')}>
							<Icon name="refresh" size={14} /> {busy[s.id] === 'refresh' ? 'Refreshing…' : 'Refresh'}
						</button>
						<button type="button" class="btn btn-ghost btn-sm" disabled={!!busy[s.id]} onclick={() => act(s, 'toggle')}>
							<Icon name="power" size={14} /> {s.enabled ? 'Disable' : 'Enable'}
						</button>
						<button type="button" class="btn btn-ghost btn-sm" onclick={() => openEdit(s)}><Icon name="edit" size={14} /> Edit</button>
						<button type="button" class="btn btn-ghost btn-sm text-bad hover:text-bad" onclick={() => openDelete(s)}><Icon name="trash" size={14} /> Delete</button>
						</div>
					{/if}
				</div>
				{#if expanded[s.id]}
					<div id="caps-{s.id}" class="border-t border-line p-pad">
						<CapabilityMatrix capabilities={s.capabilities} caption="Capabilities of {s.name}" />
						<p class="mt-2 text-xs text-subtle">Use Refresh after installing a plugin or upgrading the server to re-detect.</p>
					</div>
				{/if}
			</li>
		{/each}
	</ul>
{/if}

{#if manage}
	<Dialog bind:open={addOpen} title="Add a media server" size="lg">
		{#key addKey}
			<ServerForm
				onsaved={(s) => { addOpen = false; toast(`${s.name} added. Monitoring has started.`); void directory.load(); }}
				oncancel={() => (addOpen = false)}
			/>
		{/key}
	</Dialog>

	<Dialog bind:open={editOpen} title={editing ? `Edit ${editing.name}` : 'Edit server'} size="lg" onclose={() => (editing = null)}>
		{#if editing}
			{#key editing.id}
				<ServerForm
					server={editing}
					onsaved={(s) => { editOpen = false; toast(`${s.name} saved.`); void directory.load(); }}
					oncancel={() => (editOpen = false)}
				/>
			{/key}
		{/if}
	</Dialog>

	<Dialog bind:open={deleteOpen} title="Delete {deleting?.name ?? 'server'}?" size="sm" onclose={() => (deleting = null)}>
		<form id="del-form" class="space-y-4" onsubmit={confirmDelete} novalidate>
			<Notice kind="bad" title="This also deletes the server’s entire playback history.">
				Plays, statistics, users and devices recorded for this server are removed permanently. Disable the server instead
				to keep its history.
			</Notice>
			<div>
				<label class="label" for="del-name">Type <span class="font-mono text-fg">{deleting?.name}</span> to confirm</label>
				<input id="del-name" class="input" autocomplete="off" spellcheck="false" bind:value={deleteName} />
			</div>
			{#if deleteError}<Notice kind="bad" title={deleteError.message} hint={deleteError.hint} />{/if}
		</form>
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>Cancel</button>
			<button type="submit" form="del-form" class="btn btn-danger" disabled={deleteBusy || deleteName !== deleting?.name}>
				{deleteBusy ? 'Deleting…' : 'Delete server and history'}
			</button>
		{/snippet}
	</Dialog>
{/if}
