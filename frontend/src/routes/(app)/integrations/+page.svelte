<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '#lib/api.ts';
	import { Async } from '#lib/async.svelte.ts';
	import { clock } from '#lib/clock.svelte.ts';
	import { can, session } from '#lib/session.svelte.ts';
	import { toast } from '#lib/toast.svelte.ts';
	import { formatDateTime, relativeTime } from '#lib/format.ts';
	import {
		displayStatus,
		groupByCategory,
		statRows,
		toggleInput,
		type Integration,
		type KindsResponse
	} from '#lib/integrations.ts';
	import ServiceLogo from '#lib/components/ServiceLogo.svelte';
	import PageHeader from '#lib/components/PageHeader.svelte';
	import Dialog from '#lib/components/Dialog.svelte';
	import ErrorState from '#lib/components/ErrorState.svelte';
	import Empty from '#lib/components/Empty.svelte';
	import Notice from '#lib/components/Notice.svelte';
	import Icon from '#lib/components/Icon.svelte';
	import IntegrationStatus from '#lib/components/integrations/IntegrationStatus.svelte';
	import IntegrationEditor from '#lib/components/integrations/IntegrationEditor.svelte';

	// Integrations are global; accounts limited to some servers can look but not change them.
	const manage = can('integrations.manage') && !session.principal?.server_scope;
	const REFRESH_MS = 30_000;

	const catalogue = new Async<KindsResponse>();
	const list = new Async<Integration[]>();

	function load(keep = false) {
		void list.run(
			(signal) => api.get<{ integrations: Integration[] }>('/api/v1/integrations', { signal }).then((r) => r.integrations ?? []),
			{ keep }
		);
	}

	onMount(() => {
		void catalogue.run((signal) => api.get<KindsResponse>('/api/v1/integrations/kinds', { signal }));
		load();
		const t = setInterval(() => {
			if (document.visibilityState === 'visible') load(true);
		}, REFRESH_MS);
		return () => clearInterval(t);
	});

	const kindOf = (k: string) => catalogue.data?.kinds.find((x) => x.kind === k) ?? null;
	const groups = $derived(groupByCategory(list.data ?? [], (it) => kindOf(it.kind)?.category ?? 'other'));

	let busy = $state<Record<number, string>>({});
	let editorOpen = $state(false);
	let editing = $state<Integration | null>(null);
	let deleting = $state<Integration | null>(null);
	let deleteOpen = $state(false);
	let deleteBusy = $state(false);
	let deleteError = $state<{ message: string; hint: string } | null>(null);
	let showAllIssues = $state<Record<number, boolean>>({});

	function replace(it: Integration) {
		if (!list.data) return;
		list.data = list.data.map((x) => (x.id === it.id ? it : x));
	}

	async function act(it: Integration, kind: 'check' | 'toggle') {
		busy[it.id] = kind;
		try {
			if (kind === 'check') {
				const updated = await api.post<Integration>(`/api/v1/integrations/${it.id}/check`, {});
				replace(updated);
				const st = displayStatus(updated);
				toast(st === 'error' ? `${it.name}: ${updated.state.message}` : `${it.name} checked.`, st === 'error' ? 'bad' : 'info');
			} else {
				const updated = await api.patch<Integration>(`/api/v1/integrations/${it.id}`, toggleInput(it));
				replace(updated);
				toast(`${it.name} ${updated.enabled ? 'enabled' : 'disabled'}.`);
			}
		} catch (err) {
			const t = errorText(err);
			toast(`${t.message}${t.hint ? ` ${t.hint}` : ''}`, 'bad', 8000);
		} finally {
			delete busy[it.id];
		}
	}

	function openAdd() {
		editing = null;
		editorOpen = true;
	}
	function openEdit(it: Integration) {
		editing = it;
		editorOpen = true;
	}
	function openDelete(it: Integration) {
		deleting = it;
		deleteError = null;
		deleteOpen = true;
	}

	async function confirmDelete() {
		if (!deleting) return;
		deleteBusy = true;
		deleteError = null;
		try {
			await api.del(`/api/v1/integrations/${deleting.id}`);
			toast(`${deleting.name} removed.`);
			deleteOpen = false;
			load(true);
		} catch (err) {
			deleteError = errorText(err);
		} finally {
			deleteBusy = false;
		}
	}
</script>

<PageHeader title="Integrations" description="Health and key numbers from the services around your media servers.">
	{#snippet actions()}
		{#if manage && catalogue.data}
			<button type="button" class="btn btn-primary" onclick={openAdd}><Icon name="plus" size={14} /> Add integration</button>
		{/if}
	{/snippet}
</PageHeader>

<Notice kind="info" class="mb-gutter">
	Integrations are built from each service’s published API documentation and have not yet been verified against live
	instances. Use <span class="font-medium text-fg">Test</span> when adding one and check that the numbers match what the
	service shows.
</Notice>

{#if list.error && !list.data}
	<ErrorState error={list.error} what="integrations" onretry={() => load()} />
{:else if !list.data}
	<div class="grid gap-gutter md:grid-cols-2">{#each [0, 1] as i (i)}<div class="skeleton h-44 rounded-card"></div>{/each}</div>
{:else if list.data.length === 0}
	<div class="card">
		<Empty icon="link" title="No integrations yet">
			Connect Sonarr, Radarr, a request manager or a download client to see their health next to your media servers.
			Disabled or absent integrations cost nothing.
			{#snippet action()}
				{#if manage && catalogue.data}
					<button type="button" class="btn btn-primary" onclick={openAdd}><Icon name="plus" size={14} /> Add integration</button>
				{/if}
			{/snippet}
		</Empty>
	</div>
{:else}
	<div class="space-y-6">
		{#each groups as g (g.category)}
			<section aria-labelledby="grp-{g.category}">
				<h2 id="grp-{g.category}" class="eyebrow mb-2">{g.label}</h2>
				<ul class="grid gap-gutter md:grid-cols-2">
					{#each g.items as it (it.id)}
						{@const st = displayStatus(it)}
						{@const k = kindOf(it.kind)}
						{@const rows = it.enabled && it.state.up ? statRows(it.state.stats, k, catalogue.data?.stats ?? []) : []}
						{@const issues = it.enabled ? (it.state.issues ?? []) : []}
						{@const shown = showAllIssues[it.id] ? issues : issues.slice(0, 3)}
						<li class="card flex flex-col" aria-labelledby="int-{it.id}">
							<div class="flex-1 space-y-3 p-pad">
								<div class="flex flex-wrap items-start justify-between gap-2">
									<div class="flex min-w-0 items-start gap-3">
										<ServiceLogo kind={it.kind} size={36} />
										<div class="min-w-0">
										<h3 id="int-{it.id}" class="text-base font-semibold">{it.name}</h3>
										<p class="text-xs text-muted">
											{it.state.product || k?.name || it.kind}{#if it.state.version}<span class="text-subtle">{' · '}{it.state.version}</span>{/if}
										</p>
										<p class="mt-0.5 truncate font-mono text-xs text-subtle" title={it.url}>{it.url}</p>
										</div>
									</div>
									<div class="flex flex-wrap items-center gap-2">
										{#if it.tls_skip_verify}<span class="badge text-warn" title="TLS certificate verification is disabled for this integration"><Icon name="alert" size={11} />TLS not verified</span>{/if}
										<IntegrationStatus status={st} />
									</div>
								</div>

								{#if it.enabled && it.state.message && st !== 'ok'}
									<p class="text-sm {st === 'error' ? 'text-bad' : 'text-warn'}">{it.state.message}</p>
								{/if}

								{#if rows.length}
									<dl class="grid grid-cols-2 gap-x-4 gap-y-2 sm:grid-cols-3">
										{#each rows as r (r.key)}
											<div title={r.help}>
												<dt class="text-xs text-subtle">{r.label}</dt>
												<dd class="num text-sm font-medium {r.attention ? 'text-bad' : 'text-fg'}">{r.value}</dd>
											</div>
										{/each}
									</dl>
								{:else if it.enabled && !it.state.up && it.state.success_at}
									<p class="text-xs text-subtle">Numbers are hidden while the service cannot be read.</p>
								{/if}

								{#if issues.length}
									<div>
										<p class="text-xs font-medium text-muted">Reported issues</p>
										<ul class="mt-1 space-y-1">
											{#each shown as iss, i (i)}
												<li class="flex gap-1.5 text-xs">
													<Icon name={iss.level === 'error' ? 'x-circle' : 'alert'} size={12} class="mt-0.5 shrink-0 {iss.level === 'error' ? 'text-bad' : 'text-warn'}" />
													<span class="text-fg">{#if iss.source}<span class="text-subtle">{iss.source}: </span>{/if}{iss.message}</span>
												</li>
											{/each}
										</ul>
										{#if issues.length > 3}
											<button type="button" class="btn btn-ghost btn-sm mt-1 -ml-2" onclick={() => (showAllIssues[it.id] = !showAllIssues[it.id])}>
												{showAllIssues[it.id] ? 'Show fewer' : `Show all ${issues.length}`}
											</button>
										{/if}
									</div>
								{/if}

								<dl class="grid grid-cols-2 gap-x-4 gap-y-1 text-xs sm:grid-cols-3">
									<div>
										<dt class="text-subtle">Last checked</dt>
										<dd class="num text-fg" title={formatDateTime(it.state.checked_at)}>
											{relativeTime(it.state.checked_at, clock.now)}{#if it.state.duration_ms !== null}<span class="text-subtle">{' · '}{it.state.duration_ms} ms</span>{/if}
										</dd>
									</div>
									<div>
										<dt class="text-subtle">Last success</dt>
										<dd class="num text-fg" title={formatDateTime(it.state.success_at)}>{relativeTime(it.state.success_at, clock.now)}</dd>
									</div>
									<div>
										<dt class="text-subtle">Interval</dt>
										<dd class="num text-fg">{it.enabled ? `${it.poll_interval_seconds} s` : 'Not polled'}</dd>
									</div>
								</dl>
							</div>
							{#if manage}
								<div class="flex flex-wrap items-center gap-1 border-t border-line px-2 py-1.5">
									<button type="button" class="btn btn-ghost btn-sm" disabled={!!busy[it.id] || !it.enabled} onclick={() => act(it, 'check')}>
										<Icon name="refresh" size={14} /> {busy[it.id] === 'check' ? 'Checking…' : 'Check now'}
									</button>
									<span class="flex-1"></span>
									<button type="button" class="btn btn-ghost btn-sm" disabled={!!busy[it.id]} onclick={() => act(it, 'toggle')}>
										<Icon name="power" size={14} /> {it.enabled ? 'Disable' : 'Enable'}
									</button>
									<button type="button" class="btn btn-ghost btn-sm" disabled={!catalogue.data} onclick={() => openEdit(it)}><Icon name="edit" size={14} /> Edit</button>
									<button type="button" class="btn btn-ghost btn-sm text-bad hover:text-bad" onclick={() => openDelete(it)}><Icon name="trash" size={14} /> Remove</button>
								</div>
							{/if}
						</li>
					{/each}
				</ul>
			</section>
		{/each}
	</div>
{/if}

{#if catalogue.data?.not_implemented.length}
	<details class="card mt-gutter px-pad py-3">
		<summary class="cursor-pointer text-sm font-medium text-muted">Services without an integration, and why</summary>
		<dl class="mt-3 space-y-3 text-sm">
			{#each catalogue.data.not_implemented as n (n.name)}
				<div>
					<dt class="font-medium text-fg">{n.name}</dt>
					<dd class="text-muted">{n.reason}</dd>
				</div>
			{/each}
		</dl>
	</details>
{/if}

{#if manage && catalogue.data}
	<IntegrationEditor bind:open={editorOpen} integration={editing} catalogue={catalogue.data} onsaved={() => load(true)} />

	<Dialog bind:open={deleteOpen} title="Remove {deleting?.name ?? 'integration'}?" size="sm" onclose={() => (deleting = null)}>
		<p class="text-sm text-muted">
			Waywatch stops checking it and forgets its settings and stored credentials. Nothing changes on the service itself.
		</p>
		{#if deleteError}<Notice kind="bad" title={deleteError.message} hint={deleteError.hint} class="mt-3" />{/if}
		{#snippet footer()}
			<button type="button" class="btn btn-ghost" onclick={() => (deleteOpen = false)}>Cancel</button>
			<button type="button" class="btn btn-danger" disabled={deleteBusy} onclick={confirmDelete}>
				{deleteBusy ? 'Removing…' : 'Remove integration'}
			</button>
		{/snippet}
	</Dialog>
{/if}
