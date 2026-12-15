<script lang="ts">
	// Second step: parse settings (time zone, CSV column mapping), then analyze.
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import {
		browserTimeZone,
		guessColumns,
		type CSVOptions,
		type GenericField,
		type Import,
		type ImportOptions,
		type Sniff,
		type SourceInfo
	} from '../../imports.ts';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import TimeZoneSelect from './TimeZoneSelect.svelte';

	interface Props {
		imp: Import;
		source: SourceInfo | null;
		fields: GenericField[];
		onstarted: (imp: Import) => void;
	}
	let { imp, source, fields, onstarted }: Props = $props();

	const isCSV = $derived(imp.kind === 'generic_csv');
	const prev = $derived(imp.options);
	let timeZone = $state(browserTimeZone());
	let delimiter = $state('');
	let timeFormat = $state<CSVOptions['time_format']>('local');
	let durationUnit = $state<CSVOptions['duration_unit']>('s');
	let columns = $state<Record<string, string>>({});
	let busy = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);
	const sniff = new Async<Sniff>();

	// Start from the settings of a previous analysis.
	let seeded = false;
	$effect(() => {
		if (seeded) return;
		seeded = true;
		if (prev.time_zone) timeZone = prev.time_zone;
		if (prev.csv) {
			delimiter = prev.csv.delimiter;
			timeFormat = prev.csv.time_format;
			durationUnit = prev.csv.duration_unit;
			columns = { ...prev.csv.columns };
		}
	});

	function loadColumns(d: string) {
		void sniff.run((signal) =>
			api.get<Sniff>(`/api/v1/imports/${imp.id}/columns`, { query: { delimiter: d }, signal }).then((s) => {
				if (!d) delimiter = s.delimiter;
				const valid = Object.fromEntries(Object.entries(columns).filter(([, c]) => s.columns.includes(c)));
				columns = Object.keys(valid).length ? valid : guessColumns(fields, s.columns);
				return s;
			})
		);
	}
	$effect(() => {
		if (isCSV && !sniff.data && !sniff.loading && !sniff.error) loadColumns(delimiter);
	});

	const needsZone = $derived(
		source?.needs_time_zone === true && imp.kind !== 'server_pull' ? true : isCSV ? timeFormat === 'local' : false
	);
	const csvProblems = $derived.by(() => {
		if (!isCSV) return [];
		const p: string[] = [];
		if (!columns.started_at) p.push('Choose the column with the start time.');
		if (!columns.title && !columns.item_id) p.push('Choose the column with the title or the item id.');
		return p;
	});

	async function analyze() {
		error = null;
		busy = true;
		const opt: ImportOptions = { time_zone: needsZone || imp.kind === 'server_pull' ? timeZone : '' };
		if (imp.kind === 'server_pull') {
			opt.time_zone = prev.time_zone ?? '';
			opt.since = prev.since;
		}
		if (isCSV) {
			const cols = Object.fromEntries(Object.entries(columns).filter(([, v]) => v));
			opt.csv = { delimiter, time_format: timeFormat, duration_unit: durationUnit, columns: cols };
		}
		try {
			onstarted(await api.post<Import>(`/api/v1/imports/${imp.id}/analyze`, opt));
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<section class="card card-pad" aria-labelledby="imp-opt-h">
	<h2 id="imp-opt-h" class="text-base font-semibold text-fg">2. Read the {imp.kind === 'server_pull' ? 'server history' : 'file'}</h2>
	<p class="mt-0.5 text-sm text-muted">
		{imp.kind === 'server_pull' ? `Reading from ${imp.source_server_name || 'the server'}.` : `${imp.file_name}`}
		Analysis checks every row, finds duplicates within the source and prepares a preview. Nothing is imported yet.
	</p>

	{#if imp.status === 'failed' && imp.message}
		<Notice kind="bad" class="mt-3" title="The last analysis failed">{imp.message}</Notice>
	{:else if imp.message}
		<Notice kind="info" class="mt-3">{imp.message}</Notice>
	{/if}

	{#if needsZone && imp.kind !== 'server_pull'}
		<div class="mt-4 max-w-sm"><TimeZoneSelect id="imp-opt-tz" bind:value={timeZone} /></div>
	{/if}

	{#if isCSV}
		<div class="mt-4 grid max-w-3xl gap-3 sm:grid-cols-3">
			<div>
				<label class="label" for="imp-delim">Separator</label>
				<select id="imp-delim" class="select" value={delimiter} onchange={(e) => { delimiter = e.currentTarget.value; loadColumns(delimiter); }}>
					<option value=",">Comma</option>
					<option value=";">Semicolon</option>
					<option value={'\t'}>Tab</option>
					<option value="|">Vertical bar</option>
				</select>
			</div>
			<div>
				<label class="label" for="imp-tf">Time format</label>
				<select id="imp-tf" class="select" bind:value={timeFormat}>
					<option value="local">Local time (YYYY-MM-DD HH:MM[:SS])</option>
					<option value="rfc3339">ISO 8601 with time zone</option>
					<option value="unix_s">Unix seconds</option>
					<option value="unix_ms">Unix milliseconds</option>
				</select>
			</div>
			<div>
				<label class="label" for="imp-du">Durations are in</label>
				<select id="imp-du" class="select" bind:value={durationUnit}>
					<option value="s">Seconds</option>
					<option value="ms">Milliseconds</option>
					<option value="min">Minutes</option>
				</select>
				<p class="mt-1 text-xs text-subtle">H:MM:SS values are also accepted.</p>
			</div>
		</div>

		{#if sniff.error}
			<div class="mt-4"><ErrorState error={sniff.error} what="the file's columns" onretry={() => loadColumns(delimiter)} compact /></div>
		{:else if sniff.data}
			<h3 class="eyebrow mt-5 mb-2">Columns</h3>
			<p class="mb-3 text-sm text-muted">Choose the column for each value the file has. Values without a column are imported as unknown.</p>
			<div class="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-3">
				{#each fields as f (f.name)}
					<div>
						<label class="label" for="imp-col-{f.name}">{f.label}{f.required ? ' (required)' : ''}</label>
						<select id="imp-col-{f.name}" class="select" value={columns[f.name] ?? ''} onchange={(e) => (columns = { ...columns, [f.name]: e.currentTarget.value })}>
							<option value="">Not in the file</option>
							{#each sniff.data.columns as c (c)}<option value={c}>{c}</option>{/each}
						</select>
						{#if f.help}<p class="mt-1 text-xs text-subtle">{f.help}</p>{/if}
					</div>
				{/each}
			</div>
			{#if sniff.data.sample.length}
				<h3 class="eyebrow mt-5 mb-2">First rows</h3>
				<div class="overflow-x-auto rounded-md border border-line">
					<table class="table text-xs">
						<thead><tr>{#each sniff.data.columns as c, i (i)}<th scope="col" class="whitespace-nowrap">{c}</th>{/each}</tr></thead>
						<tbody>
							{#each sniff.data.sample as row, r (r)}
								<tr>{#each row as cell, i (i)}<td class="max-w-[14rem] truncate whitespace-nowrap">{cell}</td>{/each}</tr>
							{/each}
						</tbody>
					</table>
				</div>
			{/if}
		{:else}
			<div class="skeleton mt-4 h-24" role="status" aria-label="Reading columns"></div>
		{/if}
	{/if}

	{#each csvProblems as p (p)}<p class="mt-3 text-xs text-warn">{p}</p>{/each}
	{#if error}<Notice kind="bad" class="mt-3" title={error.message} hint={error.hint} />{/if}

	<div class="mt-4">
		<button type="button" class="btn btn-primary" disabled={busy || csvProblems.length > 0 || (needsZone && !timeZone.trim())} onclick={analyze}>
			<Icon name="table" size={14} /> {busy ? 'Starting…' : 'Analyze'}
		</button>
	</div>
</section>
