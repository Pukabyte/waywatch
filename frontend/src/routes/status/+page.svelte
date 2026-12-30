<script lang="ts">
	// Public status page. Needs no session; reads only the public JSON
	// document, which never contains users, addresses or internal notes.
	import { onMount } from 'svelte';
	import { api, ApiError } from '#lib/api.ts';
	import { formatDateTime, formatDuration, relativeTime } from '#lib/format.ts';
	import { formatUptime, INCIDENT_SEVERITY, publicState, TONE_BG, TONE_TEXT, uptimeTone } from '#lib/ops.ts';
	import type { PublicIncident, PublicStatus } from '#lib/ops-types.ts';
	import UptimeBars from '#lib/components/incidents/UptimeBars.svelte';

	let doc = $state<PublicStatus | null>(null);
	let missing = $state(false);
	let failed = $state(false);

	async function load() {
		try {
			doc = await api.get<PublicStatus>('/api/v1/public/status', { skipAuthRedirect: true });
			missing = false;
			failed = false;
		} catch (err) {
			if (err instanceof ApiError && err.status === 404) {
				missing = true;
				doc = null;
			} else {
				failed = true;
			}
		}
	}

	onMount(() => {
		void load();
		const t = setInterval(() => void load(), 60_000);
		return () => clearInterval(t);
	});

	const overall = $derived(doc ? publicState(doc.overall) : null);
	const WINDOWS = ['24h', '7d', '30d', '90d'];
</script>

<svelte:head>
	<title>{doc?.title ?? 'Status'}</title>
	<meta name="robots" content="noindex" />
</svelte:head>

{#snippet incident(inc: PublicIncident)}
	{@const sev = INCIDENT_SEVERITY[inc.severity] ?? INCIDENT_SEVERITY.major}
	<article class="space-y-2 px-5 py-4">
		<div class="flex flex-wrap items-center gap-2">
			<h3 class="font-semibold text-fg">{inc.title}</h3>
			<span class="badge {TONE_TEXT[sev.tone]}">{sev.label}</span>
			<span class="badge {inc.status === 'open' ? 'text-bad' : 'text-ok'}">{inc.status === 'open' ? 'Ongoing' : 'Resolved'}</span>
		</div>
		<p class="text-xs text-subtle">
			{formatDateTime(inc.started_at)}
			{#if inc.resolved_at}· resolved after {formatDuration(inc.resolved_at - inc.started_at)}{/if}
			{#if inc.affected?.length}· {inc.affected.join(', ')}{/if}
		</p>
		{#if inc.updates?.length}
			<ol class="space-y-1.5 border-l border-line pl-3">
				{#each inc.updates as u, i (i)}
					<li class="text-sm">
						<span class="text-xs text-subtle">{formatDateTime(u.ts)}</span>
						<p class="whitespace-pre-line text-muted">{u.body}</p>
					</li>
				{/each}
			</ol>
		{/if}
	</article>
{/snippet}

<main class="mx-auto min-h-dvh max-w-3xl px-4 py-10" style:--status-accent={doc?.accent_color || null}>
	{#if missing}
		<div class="py-24 text-center">
			<h1 class="text-xl font-semibold text-fg">No status page here</h1>
			<p class="mt-2 text-sm text-muted">This server does not publish a status page.</p>
		</div>
	{:else if !doc}
		<div class="py-24 text-center" role="status">
			{#if failed}
				<p class="font-medium text-fg">The status could not be loaded.</p>
				<button type="button" class="btn mt-4" onclick={load}>Try again</button>
			{:else}
				<p class="text-sm text-muted">Loading status…</p>
			{/if}
		</div>
	{:else}
		<header class="mb-6">
			<h1 class="text-2xl font-semibold text-fg">{doc.title}</h1>
			{#if doc.description}<p class="mt-1 text-muted">{doc.description}</p>{/if}
		</header>

		{#if overall}
			<div class="card mb-6 flex items-center gap-3 px-5 py-4 accent-bar" role="status">
				<span class="size-3 shrink-0 rounded-full {TONE_BG[overall.tone]}" aria-hidden="true"></span>
				<p class="font-semibold text-fg">{overall.headline}</p>
				<p class="ml-auto text-xs text-subtle">Updated {relativeTime(doc.generated_at)}</p>
			</div>
		{/if}
		{#if failed}<p class="mb-4 text-xs text-warn">Refreshing failed; showing the last loaded status.</p>{/if}

		{#if doc.active_incidents.length}
			<section class="mb-6" aria-labelledby="st-active">
				<h2 id="st-active" class="eyebrow mb-2">Current incidents</h2>
				<div class="card divide-y divide-line">
					{#each doc.active_incidents as inc, i (i)}{@render incident(inc)}{/each}
				</div>
			</section>
		{/if}

		{#if doc.maintenance.length}
			<section class="mb-6" aria-labelledby="st-maint">
				<h2 id="st-maint" class="eyebrow mb-2">Maintenance</h2>
				<div class="card divide-y divide-line">
					{#each doc.maintenance as m, i (i)}
						<article class="px-5 py-4">
							<div class="flex flex-wrap items-center gap-2">
								<h3 class="font-semibold text-fg">{m.title}</h3>
								<span class="badge {m.state === 'active' ? 'text-info' : 'text-muted'}">{m.state === 'active' ? 'In progress' : m.state === 'scheduled' ? 'Scheduled' : 'Completed'}</span>
							</div>
							<p class="text-xs text-subtle">
								{formatDateTime(m.starts_at)} to {formatDateTime(m.ends_at)}{#if m.affected?.length}
									{' '}· {m.affected.join(', ')}{/if}
							</p>
							{#if m.description}<p class="mt-1 text-sm whitespace-pre-line text-muted">{m.description}</p>{/if}
						</article>
					{/each}
				</div>
			</section>
		{/if}

		<section class="mb-6" aria-labelledby="st-components">
			<h2 id="st-components" class="eyebrow mb-2">Services</h2>
			{#if doc.components.length === 0}
				<p class="text-sm text-muted">No services are listed.</p>
			{:else}
				<div class="card divide-y divide-line">
					{#each doc.components as c, i (i)}
						{@const st = publicState(c.status)}
						<div class="space-y-3 px-5 py-4">
							<div class="flex flex-wrap items-center gap-2">
								<h3 class="font-medium text-fg">{c.name}</h3>
								<span class="ml-auto flex items-center gap-1.5 text-sm {TONE_TEXT[st.tone]}">
									<span class="size-2 rounded-full {TONE_BG[st.tone]}" aria-hidden="true"></span>{st.label}
								</span>
							</div>
							{#if doc.show_uptime && c.uptime}
								<dl class="flex flex-wrap gap-x-6 gap-y-1 text-sm">
									{#each WINDOWS as w (w)}
										<div class="flex gap-1.5">
											<dt class="text-subtle">{w}</dt>
											<dd class="num {TONE_TEXT[uptimeTone(c.uptime[w])]}">{formatUptime(c.uptime[w])}</dd>
										</div>
									{/each}
								</dl>
								{#if c.days?.length}<UptimeBars days={c.days} label="Daily availability of {c.name}" />{/if}
							{/if}
						</div>
					{/each}
				</div>
			{/if}
		</section>

		<section class="mb-6" aria-labelledby="st-history">
			<h2 id="st-history" class="eyebrow mb-2">Past incidents (last {doc.history_days} days)</h2>
			{#if doc.recent_incidents.length === 0}
				<p class="text-sm text-muted">No incidents reported.</p>
			{:else}
				<div class="card divide-y divide-line">
					{#each doc.recent_incidents as inc, i (i)}{@render incident(inc)}{/each}
				</div>
			{/if}
		</section>

		<footer class="space-y-1 border-t border-line pt-4 text-xs text-subtle">
			{#if doc.footer}<p>{doc.footer}</p>{/if}
			<p>{doc.note}</p>
		</footer>
	{/if}
</main>

<style>
	.accent-bar {
		border-color: color-mix(in srgb, var(--status-accent, var(--ww-accent)) 45%, var(--ww-line));
		background-image: linear-gradient(
			90deg,
			color-mix(in srgb, var(--status-accent, var(--ww-accent)) 8%, transparent),
			transparent 60%
		);
	}
	h1 {
		color: var(--status-accent, inherit);
	}
</style>
