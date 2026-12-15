<script lang="ts">
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { clock } from '../../clock.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import { formatBytes, formatDateTime, formatNumber, relativeTime } from '../../format.ts';
	import {
		confirmationChanges,
		destructive,
		draftChanges,
		groupPolicies,
		periodChoices,
		periodLabel,
		reportSummary,
		type RetentionChange,
		type RetentionList,
		type RetentionPolicy,
		type RetentionReport
	} from '../../privacy.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Section from '../settings/Section.svelte';

	interface Props {
		/** Called after a run so storage figures can be refreshed. */
		onrun?: () => void;
	}
	let { onrun }: Props = $props();

	const list = new Async<RetentionList>();
	let draft = $state<Record<string, number>>({});

	function load() {
		void list.run(
			async (signal) => {
				const r = await api.get<RetentionList>('/api/v1/retention', { signal });
				draft = Object.fromEntries(r.policies.map((p) => [p.key, p.days]));
				return r;
			},
			{ keep: true }
		);
	}
	onMount(load);

	const policies = $derived(list.data?.policies ?? []);
	const groups = $derived(groupPolicies(policies));
	const changes = $derived(draftChanges(policies, draft));
	const changed = $derived(Object.keys(changes).length > 0);

	function dueText(p: RetentionPolicy): string {
		if (p.due === null) return 'Could not count';
		if (p.days === 0 && !p.fixed) return '—';
		if (p.due === 0) return 'Nothing due';
		return `${formatNumber(p.due)} ${p.unit} due`;
	}

	// ---------------------------------------------------------------- review and save

	let reviewOpen = $state(false);
	let preview = $state<RetentionChange[] | null>(null);
	let previewError = $state<{ message: string; hint: string } | null>(null);
	let acknowledged = $state(false);
	let saving = $state(false);
	const risky = $derived(destructive(preview ?? []));

	async function review() {
		reviewOpen = true;
		preview = null;
		previewError = null;
		acknowledged = false;
		try {
			const r = await api.post<{ changes: RetentionChange[] }>('/api/v1/retention/preview', { policies: changes });
			preview = r.changes;
		} catch (err) {
			previewError = errorText(err);
		}
	}

	async function save() {
		saving = true;
		previewError = null;
		try {
			await api.patch('/api/v1/retention', { policies: changes, confirm: risky.length > 0 && acknowledged });
			toast(risky.length ? 'Retention saved. The data shown will be removed at the next run.' : 'Retention saved.');
			reviewOpen = false;
			load();
		} catch (err) {
			const fresh = confirmationChanges(err);
			if (fresh) {
				// More rows became due since the preview: show the new counts.
				preview = fresh;
				acknowledged = false;
				previewError = { message: 'The counts changed since the preview. Review them and confirm again.', hint: '' };
			} else {
				previewError = errorText(err);
			}
		} finally {
			saving = false;
		}
	}

	// ---------------------------------------------------------------- run now

	let runOpen = $state(false);
	let running = $state(false);
	let runError = $state<{ message: string; hint: string } | null>(null);
	const duePolicies = $derived(policies.filter((p) => (p.days > 0 || p.fixed) && (p.due ?? 0) > 0));

	async function runNow() {
		running = true;
		runError = null;
		try {
			const rep = await api.post<RetentionReport>('/api/v1/retention/run', {});
			toast(reportSummary(rep), rep.results.some((r) => r.error) ? 'bad' : 'ok');
			runOpen = false;
			load();
			onrun?.();
		} catch (err) {
			runError = errorText(err);
		} finally {
			running = false;
		}
	}

	const last = $derived(list.data?.last_run ?? null);
</script>

<Section
	title="Data retention"
	description="How long Waywatch keeps each kind of data. Expired data is removed once a day in small batches."
>
	{#snippet actions()}
		<button
			type="button"
			class="btn btn-sm"
			disabled={!list.data || changed}
			title={changed ? 'Save or discard your changes first' : undefined}
			onclick={() => {
				runError = null;
				runOpen = true;
			}}
		>
			<Icon name="play" size={14} /> Run now…
		</button>
	{/snippet}

	{#if list.error && !list.data}
		<ErrorState error={list.error} what="retention policies" onretry={load} />
	{:else if !list.data}
		<div class="space-y-2" role="status" aria-label="Loading retention policies">
			{#each [0, 1, 2, 3] as i (i)}<div class="skeleton h-12"></div>{/each}
		</div>
	{:else}
		<div class="space-y-5">
			{#each groups as g (g.group)}
				<div>
					<h3 class="eyebrow mb-1">{g.group}</h3>
					<ul class="divide-y divide-line rounded-md border border-line">
						{#each g.items as p (p.key)}
							{@const choices = periodChoices(p)}
							{@const edited = !p.fixed && draft[p.key] !== p.days}
							<li class="grid gap-3 px-3 py-3 sm:grid-cols-[minmax(0,1fr)_11rem_9rem] sm:items-center">
								<div class="min-w-0">
									<p class="text-sm font-medium text-fg">
										<label for="ret-{p.key}">{p.label}</label>
										{#if p.action === 'clear'}<span class="badge ml-1 text-info">clears a field</span>{/if}
									</p>
									<p class="text-xs text-muted">{p.description}</p>
									{#if p.note}<p class="mt-0.5 text-xs text-subtle">{p.note}</p>{/if}
								</div>
								<div>
									{#if p.fixed}
										<p class="text-sm text-fg">{periodLabel(p.days)}</p>
										<p class="text-xs text-subtle">Not adjustable</p>
									{:else}
										<select
											id="ret-{p.key}"
											class="select {edited ? 'border-accent' : ''}"
											value={draft[p.key]}
											onchange={(e) => (draft[p.key] = Number(e.currentTarget.value))}
										>
											{#each choices as d (d)}
												<option value={d}>{periodLabel(d)}{d === p.default_days ? ' (default)' : ''}</option>
											{/each}
										</select>
									{/if}
								</div>
								<p class="num text-sm text-muted sm:text-right" title="Affected by the next run with the saved setting">
									{dueText(p)}
								</p>
							</li>
						{/each}
					</ul>
				</div>
			{/each}

			<div class="flex flex-wrap items-center justify-between gap-3 border-t border-line pt-4">
				<p class="text-xs text-muted">
					{#if last}
						Last run {relativeTime(last.finished_at, clock.now)}
						<span class="text-subtle">({last.trigger === 'manual' ? 'started by hand' : 'scheduled'}, {formatDateTime(
								last.finished_at
							)})</span>: {reportSummary(last)}
						{#if last.reclaimed_bytes > 0}{formatBytes(last.reclaimed_bytes)} returned to the disk.{/if}
					{:else}
						The first run happens within 15 minutes of Waywatch starting, then daily.
					{/if}
				</p>
				<div class="flex gap-2">
					<button
						type="button"
						class="btn btn-ghost"
						disabled={!changed}
						onclick={() => (draft = Object.fromEntries(policies.map((p) => [p.key, p.days])))}
					>
						Discard
					</button>
					<button type="button" class="btn btn-primary" disabled={!changed} onclick={review}>Review changes…</button>
				</div>
			</div>
		</div>
	{/if}
</Section>

<Dialog bind:open={reviewOpen} title="Review retention changes" size="md">
	{#if !preview && !previewError}
		<div class="space-y-2" role="status" aria-label="Counting affected rows">
			<div class="skeleton h-10"></div>
			<div class="skeleton h-10"></div>
		</div>
	{:else if preview}
		<ul class="divide-y divide-line rounded-md border border-line text-sm">
			{#each preview as c (c.key)}
				<li class="flex flex-wrap items-baseline justify-between gap-2 px-3 py-2">
					<span class="font-medium text-fg">{c.label}</span>
					<span class="text-muted">
						{periodLabel(c.from_days)} <Icon name="arrow-right" size={12} class="inline" />
						<span class="text-fg">{periodLabel(c.to_days)}</span>
					</span>
					<span class="w-full text-xs {c.shorter && c.due > 0 ? 'text-bad' : 'text-subtle'}">
						{#if c.shorter && c.due > 0}
							{formatNumber(c.due)} {c.unit} older than {periodLabel(c.to_days).toLowerCase()} will be
							{policies.find((p) => p.key === c.key)?.action === 'clear' ? 'cleared' : 'permanently deleted'} at the next run.
						{:else if c.to_days === 0}
							Nothing will be removed.
						{:else}
							Nothing is old enough to be removed now.
						{/if}
					</span>
				</li>
			{/each}
		</ul>
		{#if risky.length}
			<Notice kind="warn" class="mt-3" title="This removes existing data">
				The next run (daily, or Run now) removes what is listed above. A backup taken before then still contains it.
			</Notice>
			<label class="mt-3 flex items-start gap-2 text-sm text-fg">
				<input type="checkbox" class="checkbox mt-0.5" bind:checked={acknowledged} />
				I understand that this data will be removed and cannot be recovered from Waywatch.
			</label>
		{/if}
	{/if}
	{#if previewError}<Notice kind="bad" class="mt-3" title={previewError.message} hint={previewError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (reviewOpen = false)}>Cancel</button>
		<button
			type="button"
			class="btn {risky.length ? 'btn-danger' : 'btn-primary'}"
			disabled={!preview || saving || (risky.length > 0 && !acknowledged)}
			onclick={save}
		>
			{saving ? 'Saving…' : risky.length ? 'Save and confirm' : 'Save'}
		</button>
	{/snippet}
</Dialog>

<Dialog bind:open={runOpen} title="Run retention now?" size="sm">
	{#if duePolicies.length}
		<p class="text-sm text-muted">This applies the saved periods now:</p>
		<ul class="mt-2 space-y-1 text-sm">
			{#each duePolicies as p (p.key)}
				<li class="flex justify-between gap-3">
					<span class="text-fg">{p.label}</span>
					<span class="num text-muted">{formatNumber(p.due ?? 0)} {p.unit} {p.action === 'clear' ? 'cleared' : 'removed'}</span>
				</li>
			{/each}
		</ul>
	{:else}
		<p class="text-sm text-muted">Nothing is due under the saved periods. The run only confirms that.</p>
	{/if}
	{#if runError}<Notice kind="bad" class="mt-3" title={runError.message} hint={runError.hint} />{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (runOpen = false)}>Cancel</button>
		<button type="button" class="btn {duePolicies.length ? 'btn-danger' : 'btn-primary'}" onclick={runNow} disabled={running} data-autofocus>
			{running ? 'Running…' : 'Run now'}
		</button>
	{/snippet}
</Dialog>
