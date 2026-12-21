<script lang="ts">
	// Create or edit a scheduled report: sections, servers, schedule, branding
	// and channels, with an on-demand preview built from current data.
	import { tick } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { directory } from '../../directory.svelte.ts';
	import { humanize, providerLabel } from '../../format.ts';
	import { timeZoneOptions } from '../../notifications.ts';
	import { notifyData } from '../../notify-data.svelte.ts';
	import {
		buildReportInput,
		defaultRange,
		FREQUENCY_LABELS,
		LIMITS,
		newReportForm,
		newsletterForm,
		orderSections,
		RANGE_LABELS,
		rangePhrase,
		reportFormFrom,
		WEEKDAYS,
		type Catalog,
		type ChannelRef,
		type PreviewResult,
		type RangeKind,
		type Report,
		type ReportForm
	} from '../../reports.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import ReportPreview from './ReportPreview.svelte';

	interface Props {
		open: boolean;
		/** The report to edit; null creates a new one. */
		report: Report | null;
		/** Starting point for a new report: 'newsletter' is the weekly "What's new" list with posters. */
		preset?: 'newsletter' | null;
		catalog: Catalog | null;
		catalogError: unknown;
		channels: ChannelRef[] | null;
		channelsError: unknown;
		onsaved?: (r: Report) => void;
	}
	let { open = $bindable(), report, preset = null, catalog, catalogError, channels, channelsError, onsaved }: Props = $props();

	const uid = `rep-${Math.random().toString(36).slice(2, 8)}`;
	let form = $state<ReportForm>(newReportForm());
	let touched = $state(false);
	let busy = $state(false);
	let saveError = $state<{ message: string; hint: string } | null>(null);

	let preview = $state<PreviewResult | null>(null);
	let previewError = $state<{ message: string; hint: string } | null>(null);
	let previewBusy = $state(false);
	let previewCtrl: AbortController | null = null;

	const sections = $derived(catalog?.sections ?? []);
	const servers = $derived(directory.options);
	const chans = $derived(channels ?? []);
	const built = $derived(buildReportInput(form));
	const errors = $derived(touched ? built.errors : {});
	const zones = $derived(timeZoneOptions([form.timezone]));

	let wasOpen = false;
	$effect(() => {
		if (open && !wasOpen) {
			form = report ? reportFormFrom(report) : preset === 'newsletter' ? newsletterForm() : newReportForm();
			touched = false;
			saveError = null;
			previewCtrl?.abort();
			preview = null;
			previewError = null;
			previewBusy = false;
		}
		if (!open && wasOpen) previewCtrl?.abort();
		wasOpen = open;
	});

	function toggle<T>(list: T[], v: T, on: boolean): T[] {
		return on ? (list.includes(v) ? list : [...list, v]) : list.filter((x) => x !== v);
	}

	async function runPreview() {
		const { input, errors: errs } = buildReportInput(form, { preview: true });
		if (Object.keys(errs).length) {
			touched = true;
			previewError = { message: 'Fix the highlighted fields to preview.', hint: '' };
			return;
		}
		input.sections = orderSections(input.sections, sections);
		previewCtrl?.abort();
		const ctrl = new AbortController();
		previewCtrl = ctrl;
		previewBusy = true;
		previewError = null;
		try {
			preview = await api.post<PreviewResult>('/api/v1/reports/preview', input, { signal: ctrl.signal });
		} catch (err) {
			if (ctrl.signal.aborted) return;
			previewError = errorText(err);
		} finally {
			if (previewCtrl === ctrl) previewBusy = false;
		}
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		saveError = null;
		if (Object.keys(built.errors).length) {
			await tick();
			document.querySelector<HTMLElement>(`#${uid}-form [aria-invalid="true"]`)?.focus();
			return;
		}
		const input = { ...built.input, sections: orderSections(built.input.sections, sections) };
		busy = true;
		try {
			const saved = report
				? await api.patch<Report>(`/api/v1/reports/${report.id}`, input)
				: await api.post<Report>('/api/v1/reports', input);
			toast(report ? `Report “${saved.name}” saved.` : `Report “${saved.name}” created.`);
			open = false;
			onsaved?.(saved);
		} catch (err) {
			saveError = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

{#snippet err(key: string)}
	{#if errors[key]}<p id="{uid}-{key}-err" class="help text-bad!">{errors[key]}</p>{/if}
{/snippet}

<Dialog
	bind:open
	title={report ? `Edit report “${report.name}”` : 'New report'}
	description="What the report covers, when it is sent and where it goes."
	size="xl"
>
	{#if catalogError && !catalog}
		<ErrorState error={catalogError} what="report sections" />
	{:else if !catalog}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-24"></div></div>
	{:else}
		<div class="grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
			<form id="{uid}-form" class="min-w-0 space-y-6" onsubmit={save} novalidate>
				<div>
					<label class="label" for="{uid}-name">Name</label>
					<input
						id="{uid}-name"
						class="input"
						maxlength={LIMITS.name}
						bind:value={form.name}
						placeholder="e.g. Weekly summary"
						aria-invalid={errors.name ? 'true' : undefined}
						aria-describedby={errors.name ? `${uid}-name-err` : undefined}
					/>
					{@render err('name')}
				</div>

				<fieldset>
					<legend class="label">Sections</legend>
					<div class="space-y-1 rounded-md border border-line p-1">
						{#each sections as s (s.id)}
							<label class="flex items-start gap-2 rounded px-2 py-1.5 text-sm hover:bg-hover">
								<input
									type="checkbox"
									class="checkbox mt-0.5"
									checked={form.sections.includes(s.id)}
									onchange={(e) => (form.sections = toggle(form.sections, s.id, e.currentTarget.checked))}
									aria-describedby="{uid}-sec-{s.id}"
								/>
								<span class="min-w-0">
									<span class="font-medium text-fg">{s.name}</span>
									<span id="{uid}-sec-{s.id}" class="block text-xs text-subtle">
										{s.description}{#if s.note}<span class="block text-muted">{s.note}</span>{/if}
									</span>
								</span>
							</label>
						{/each}
					</div>
					{@render err('sections')}
				</fieldset>

				<div>
					<label class="label" for="{uid}-topn">Items in each top list</label>
					<input
						id="{uid}-topn"
						class="input num max-w-32"
						inputmode="numeric"
						bind:value={form.topN}
						aria-invalid={errors.topN ? 'true' : undefined}
						aria-describedby="{uid}-topn-help"
					/>
					<p id="{uid}-topn-help" class="help">{LIMITS.topNMin} to {LIMITS.topNMax}. Blank uses {LIMITS.topNDefault}.</p>
					{@render err('topN')}
				</div>

				<fieldset>
					<legend class="label">Servers</legend>
					<div class="space-y-1">
						<label class="flex items-center gap-2 text-sm">
							<input type="radio" name="{uid}-srv" checked={form.allServers} onchange={() => (form.allServers = true)} />
							All servers, including ones added later
						</label>
						<label class="flex items-center gap-2 text-sm">
							<input
								type="radio"
								name="{uid}-srv"
								checked={!form.allServers}
								onchange={() => (form.allServers = false)}
								disabled={servers.length === 0}
							/>
							Only these servers
						</label>
					</div>
					{#if !form.allServers}
						<div class="mt-2 grid gap-1 pl-6 sm:grid-cols-2">
							{#each servers as s (s.id)}
								<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
									<input
										type="checkbox"
										class="checkbox"
										checked={form.serverIds.includes(s.id)}
										onchange={(e) => (form.serverIds = toggle(form.serverIds, s.id, e.currentTarget.checked))}
									/>
									{s.name} <span class="text-xs text-subtle">({providerLabel(s.provider)})</span>
								</label>
							{/each}
						</div>
					{/if}
					{@render err('servers')}
				</fieldset>

				<fieldset class="space-y-4 rounded-md border border-line p-3">
					<legend class="px-1 text-xs font-medium text-muted">Schedule</legend>
					<div class="grid gap-4 sm:grid-cols-2">
						<div>
							<label class="label" for="{uid}-freq">Frequency</label>
							<select id="{uid}-freq" class="select" bind:value={form.frequency}>
								{#each catalog.frequencies as f (f)}<option value={f}>{FREQUENCY_LABELS[f] ?? f}</option>{/each}
							</select>
						</div>
						{#if form.frequency === 'weekly'}
							<div>
								<label class="label" for="{uid}-wd">Day</label>
								<select id="{uid}-wd" class="select" bind:value={form.weekday}>
									{#each WEEKDAYS as d, i (d)}<option value={i + 1}>{d}</option>{/each}
								</select>
								{@render err('weekday')}
							</div>
						{:else if form.frequency === 'monthly'}
							<div>
								<label class="label" for="{uid}-dom">Day of the month</label>
								<select
									id="{uid}-dom"
									class="select"
									bind:value={form.dayOfMonth}
									aria-describedby="{uid}-dom-help"
								>
									{#each { length: 28 } as _, i (i)}<option value={i + 1}>{i + 1}</option>{/each}
								</select>
								<p id="{uid}-dom-help" class="help">Up to the 28th so every month has the day.</p>
								{@render err('dayOfMonth')}
							</div>
						{/if}
						<div>
							<label class="label" for="{uid}-time">Time</label>
							<input
								id="{uid}-time"
								type="time"
								class="input num"
								bind:value={form.time}
								aria-invalid={errors.time ? 'true' : undefined}
							/>
							{@render err('time')}
						</div>
						<div>
							<label class="label" for="{uid}-tz">Time zone</label>
							<select id="{uid}-tz" class="select" bind:value={form.timezone} aria-invalid={errors.timezone ? 'true' : undefined}>
								{#each zones as z (z)}<option value={z}>{z}</option>{/each}
							</select>
							{@render err('timezone')}
						</div>
					</div>
					<div>
						<label class="label" for="{uid}-range">Covers</label>
						<select id="{uid}-range" class="select" bind:value={form.range} aria-describedby="{uid}-range-help">
							<option value="">Match the frequency: {rangePhrase(defaultRange(form.frequency))}</option>
							{#each catalog.ranges as r (r)}<option value={r}>{RANGE_LABELS[r as RangeKind] ?? r}</option>{/each}
						</select>
						<p id="{uid}-range-help" class="help">
							Whole calendar days in the schedule’s time zone, ending before the run. A run delayed by downtime still covers
							the period it was scheduled for.
						</p>
					</div>
				</fieldset>

				<fieldset class="space-y-4 rounded-md border border-line p-3">
					<legend class="px-1 text-xs font-medium text-muted">Branding</legend>
					<div>
						<label class="label" for="{uid}-title">Title</label>
						<input
							id="{uid}-title"
							class="input"
							maxlength={LIMITS.title}
							bind:value={form.title}
							placeholder="Blank uses the report name"
							aria-invalid={errors.title ? 'true' : undefined}
						/>
						{@render err('title')}
					</div>
					<div>
						<label class="label" for="{uid}-footer">Footer</label>
						<textarea
							id="{uid}-footer"
							class="textarea min-h-16"
							rows="2"
							maxlength={LIMITS.footer}
							bind:value={form.footer}
							placeholder="Optional, e.g. who to contact about the server"
							aria-invalid={errors.footer ? 'true' : undefined}
						></textarea>
						{@render err('footer')}
					</div>
					<label class="flex items-center gap-2 text-sm">
						<input type="checkbox" class="checkbox" bind:checked={form.showLogo} />
						Show the Waywatch logo
					</label>
					{#if form.sections.includes('recently_added')}
						<label class="flex items-start gap-2 text-sm">
							<input type="checkbox" class="checkbox mt-0.5" bind:checked={form.showPosters} />
							<span>
								Show posters next to movies and series
								<span class="block text-xs text-muted">
									Read from the media server when the report is built and sent inline with email. Channels that cannot show inline images (Discord, chat apps) ignore them. Up to 12 small posters.
								</span>
							</span>
						</label>
					{/if}
				</fieldset>

				<fieldset>
					<legend class="label">Send to</legend>
					{#if channelsError && !channels}
						<ErrorState error={channelsError} what="notification channels" compact />
					{:else if chans.length === 0}
						<p class="text-sm text-muted">
							No notification channels exist yet. Add one under Notifications, then choose it here.
						</p>
					{:else}
						<div class="grid gap-1 sm:grid-cols-2">
							{#each chans as ch (ch.id)}
								<label class="flex items-center gap-2 rounded-md px-1 py-1 text-sm hover:bg-hover">
									<input
										type="checkbox"
										class="checkbox"
										checked={form.channelIds.includes(ch.id)}
										onchange={(e) => (form.channelIds = toggle(form.channelIds, ch.id, e.currentTarget.checked))}
									/>
									<span class="min-w-0 truncate">{ch.name}</span>
									<span class="text-xs text-subtle">{notifyData.kind(ch.kind)?.name ?? humanize(ch.kind)}{ch.enabled ? '' : ', disabled'}</span>
								</label>
							{/each}
						</div>
						<p class="help">
							Email gets the full report. Other channels get a short summary. Quiet hours do not apply to reports.
						</p>
					{/if}
					{@render err('channels')}
				</fieldset>

				<label class="flex items-start gap-2 text-sm">
					<input type="checkbox" class="checkbox mt-0.5" bind:checked={form.enabled} />
					<span>
						Send on schedule
						<span class="block text-xs text-subtle">Turn off to keep the report for previews, downloads and manual sends.</span>
					</span>
				</label>

				{#if saveError}<Notice kind="bad" title={saveError.message} hint={saveError.hint} />{/if}
				{#if touched && Object.keys(built.errors).length}
					<p class="text-sm text-bad" role="alert">Fix the highlighted fields before saving.</p>
				{/if}
			</form>

			<section class="min-w-0 space-y-3" aria-labelledby="{uid}-pv" aria-busy={previewBusy}>
				<header class="flex flex-wrap items-center justify-between gap-2">
					<h3 id="{uid}-pv" class="text-sm font-semibold text-fg">Preview</h3>
					<button type="button" class="btn btn-sm" onclick={runPreview} disabled={previewBusy}>
						<Icon name="refresh" size={14} />
						{previewBusy ? 'Building…' : preview ? 'Refresh preview' : 'Build preview'}
					</button>
				</header>
				<div aria-live="polite">
					{#if previewError}
						<Notice kind="warn" title={previewError.message} hint={previewError.hint} />
					{:else if preview}
						<ReportPreview {preview} busy={previewBusy} />
					{:else if previewBusy}
						<div class="space-y-2"><div class="skeleton h-10"></div><div class="skeleton h-64"></div></div>
					{:else}
						<p class="rounded-md border border-dashed border-line-strong px-4 py-8 text-center text-sm text-muted">
							Build a preview to see the report for the period it would cover if it ran now. Nothing is sent.
						</p>
					{/if}
				</div>
			</section>
		</div>
	{/if}
	{#snippet footer()}
		<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
		<button type="submit" form="{uid}-form" class="btn btn-primary" disabled={busy || !catalog}>
			{busy ? 'Saving…' : report ? 'Save report' : 'Create report'}
		</button>
	{/snippet}
</Dialog>
