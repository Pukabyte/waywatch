<script lang="ts">
	import { api, errorText } from '../../api.ts';
	import {
		emptyProbeForm,
		formFromCheck,
		parseStatusList,
		probeBody,
		PROBE_DEFAULT_INTERVAL,
		type Agent,
		type ProbeCheck,
		type ProbeKind,
		type ProbeKindInfo
	} from '../../infra.ts';
	import Notice from '../Notice.svelte';

	interface Props {
		check?: ProbeCheck | null;
		kinds: ProbeKindInfo[];
		servers: { id: number; name: string }[];
		agents: Agent[];
		onsaved: (c: ProbeCheck) => void;
		oncancel: () => void;
	}
	let { check = null, kinds, servers, agents, onsaved, oncancel }: Props = $props();

	// The editor is keyed by the check, so the initial value is all we need.
	// svelte-ignore state_referenced_locally
	let f = $state(check ? formFromCheck(check) : emptyProbeForm());
	let allAgents = $state(f.agent_ids === null);
	let busy = $state(false);
	let touched = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);

	const info = $derived(kinds.find((k) => k.kind === f.kind));
	const probeAgents = $derived(agents.filter((a) => a.roles.includes('probe') && a.revoked_at === null));
	const minInterval = $derived(info?.min_interval_seconds ?? 30);
	const statusOk = $derived(parseStatusList(f.expect_status) !== null);
	const valid = $derived(f.name.trim() !== '' && f.target.trim() !== '' && statusOk && (allAgents || (f.agent_ids?.length ?? 0) > 0));

	function changeKind(k: ProbeKind) {
		if (!check) f.interval_seconds = PROBE_DEFAULT_INTERVAL[k];
		f.kind = k;
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		error = null;
		if (!valid) return;
		f.agent_ids = allAgents ? null : (f.agent_ids ?? []);
		busy = true;
		try {
			const body = probeBody(f);
			const saved = check
				? await api.patch<ProbeCheck>(`/api/v1/probes/${check.id}`, body)
				: await api.post<ProbeCheck>('/api/v1/probes', body);
			onsaved(saved);
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}

	function toggleAgent(id: number, on: boolean) {
		const cur = new Set(f.agent_ids ?? []);
		if (on) cur.add(id);
		else cur.delete(id);
		f.agent_ids = [...cur];
	}
</script>

<form class="space-y-4" onsubmit={submit} novalidate>
	<div class="grid gap-4 sm:grid-cols-2">
		<div>
			<label class="label" for="pr-name">Name</label>
			<input id="pr-name" class="input" maxlength="100" bind:value={f.name} aria-invalid={touched && !f.name.trim() ? 'true' : undefined} />
			{#if touched && !f.name.trim()}<p class="help text-bad!">Enter a name.</p>{/if}
		</div>
		<div>
			<label class="label" for="pr-kind">Kind</label>
			<select id="pr-kind" class="select" value={f.kind} disabled={!!check} onchange={(e) => changeKind(e.currentTarget.value as ProbeKind)}>
				{#each kinds as k (k.kind)}
					<option value={k.kind} disabled={!k.available}>{k.label}{k.available ? '' : ' (not available)'}</option>
				{/each}
			</select>
		</div>
	</div>
	{#if info}<p class="help -mt-2">{info.description}</p>{/if}

	<div>
		<label class="label" for="pr-target">Target ({info?.target ?? 'target'})</label>
		<input
			id="pr-target"
			class="input font-mono"
			maxlength="2048"
			spellcheck="false"
			autocomplete="off"
			placeholder={f.kind === 'dns' ? 'media.example.com' : f.kind === 'tcp' || f.kind === 'latency' ? 'media.example.com:443' : f.kind === 'tls' ? 'media.example.com' : 'https://media.example.com/health'}
			bind:value={f.target}
			aria-invalid={touched && !f.target.trim() ? 'true' : undefined}
		/>
		{#if touched && !f.target.trim()}<p class="help text-bad!">Enter a target.</p>{/if}
		{#if f.kind === 'throughput' || f.kind === 'http_range'}
			<p class="help">Use a URL you are allowed to download from, such as a large static file on your own server.</p>
		{/if}
	</div>

	{#if f.kind === 'http'}
		<div class="grid gap-4 sm:grid-cols-3">
			<div>
				<label class="label" for="pr-method">Method</label>
				<select id="pr-method" class="select" bind:value={f.method}>
					<option>GET</option>
					<option>HEAD</option>
				</select>
			</div>
			<div>
				<label class="label" for="pr-status">Expected status</label>
				<input id="pr-status" class="input" placeholder="200-399" bind:value={f.expect_status} aria-invalid={!statusOk ? 'true' : undefined} />
				{#if !statusOk}<p class="help text-bad!">Comma-separated codes, e.g. 200, 204.</p>{/if}
			</div>
			<div>
				<label class="label" for="pr-contains">Body contains</label>
				<input id="pr-contains" class="input" maxlength="200" disabled={f.method === 'HEAD'} bind:value={f.expect_contains} />
			</div>
		</div>
	{:else if f.kind === 'dns'}
		<div class="grid gap-4 sm:grid-cols-3">
			<div>
				<label class="label" for="pr-rt">Record</label>
				<select id="pr-rt" class="select" bind:value={f.record_type}>
					<option value="A">A (IPv4)</option>
					<option value="AAAA">AAAA (IPv6)</option>
					<option value="ANY">Any address</option>
				</select>
			</div>
			<div>
				<label class="label" for="pr-res">Resolver</label>
				<input id="pr-res" class="input font-mono" placeholder="System resolver" bind:value={f.resolver} />
			</div>
			<div>
				<label class="label" for="pr-exp">Expected address</label>
				<input id="pr-exp" class="input font-mono" placeholder="Optional" bind:value={f.expect} />
			</div>
		</div>
	{:else if f.kind === 'latency'}
		<div class="max-w-48">
			<label class="label" for="pr-count">Connects per run</label>
			<input id="pr-count" class="input" type="number" min="1" max="10" bind:value={f.count} />
		</div>
	{:else if f.kind === 'tls'}
		<div class="grid gap-4 sm:grid-cols-2">
			<div>
				<label class="label" for="pr-sni">Server name (SNI)</label>
				<input id="pr-sni" class="input font-mono" placeholder="Same as the target host" bind:value={f.server_name} />
			</div>
			<div>
				<label class="label" for="pr-days">Fail when fewer days remain than</label>
				<input id="pr-days" class="input" type="number" min="1" max="365" bind:value={f.min_days} />
			</div>
		</div>
	{:else if f.kind === 'http_range'}
		<div class="max-w-48">
			<label class="label" for="pr-range">Range size (KiB)</label>
			<input id="pr-range" class="input" type="number" min="1" max="8192" bind:value={f.range_kib} />
		</div>
	{:else if f.kind === 'throughput'}
		<div class="grid gap-4 sm:grid-cols-3">
			<div>
				<label class="label" for="pr-mib">Stop after (MiB)</label>
				<input id="pr-mib" class="input" type="number" min="1" max="100" bind:value={f.max_mib} />
			</div>
			<div>
				<label class="label" for="pr-sec">Stop after (seconds)</label>
				<input id="pr-sec" class="input" type="number" min="1" max="30" bind:value={f.max_seconds} />
			</div>
			<div>
				<label class="label" for="pr-mbps">Bandwidth cap (Mbit/s)</label>
				<input id="pr-mbps" class="input" type="number" min="1" max="1000" bind:value={f.max_mbps} />
			</div>
		</div>
		<p class="help">Hard limits: 100 MiB, 30 seconds, 1 Gbit/s, one test at a time per agent, at most every 15 minutes. Agents can lower these caps further.</p>
	{/if}

	<div class="grid gap-4 sm:grid-cols-3">
		<div>
			<label class="label" for="pr-int">Every (seconds)</label>
			<input id="pr-int" class="input" type="number" min={minInterval} max="86400" bind:value={f.interval_seconds} />
			<p class="help">Minimum {minInterval} s.</p>
		</div>
		{#if f.kind !== 'throughput'}
			<div>
				<label class="label" for="pr-to">Timeout (ms)</label>
				<input id="pr-to" class="input" type="number" min="500" max="30000" step="500" bind:value={f.timeout_ms} />
			</div>
		{/if}
		<div>
			<label class="label" for="pr-srv">Media server</label>
			<select id="pr-srv" class="select" bind:value={f.server_id}>
				<option value={null}>None</option>
				{#each servers as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
			</select>
		</div>
	</div>

	<fieldset>
		<legend class="label">Run from</legend>
		<label class="flex items-center gap-2 text-sm">
			<input type="checkbox" class="checkbox" bind:checked={allAgents} />
			Every probe agent{probeAgents.length ? ` (${probeAgents.length})` : ''}
		</label>
		{#if !allAgents}
			<div class="mt-2 grid gap-1.5 sm:grid-cols-2">
				{#each probeAgents as a (a.id)}
					<label class="flex items-center gap-2 text-sm">
						<input
							type="checkbox"
							class="checkbox"
							checked={f.agent_ids?.includes(a.id) ?? false}
							onchange={(e) => toggleAgent(a.id, e.currentTarget.checked)}
						/>
						{a.name}{#if a.location}<span class="text-subtle">· {a.location}</span>{/if}
					</label>
				{:else}
					<p class="text-sm text-muted">No agents have the probe role yet.</p>
				{/each}
			</div>
			{#if touched && !(f.agent_ids?.length ?? 0)}<p class="help text-bad!">Choose at least one agent.</p>{/if}
		{/if}
		{#if probeAgents.length === 0}
			<p class="help">No agent runs probes yet. Add one with the probe role; the check starts when it connects.</p>
		{/if}
	</fieldset>

	<label class="flex items-center gap-2 text-sm">
		<input type="checkbox" class="checkbox" bind:checked={f.enabled} /> Enabled
	</label>

	{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}

	<div class="flex justify-end gap-2 border-t border-line pt-3">
		<button type="button" class="btn btn-ghost" onclick={oncancel}>Cancel</button>
		<button type="submit" class="btn btn-primary" disabled={busy}>{busy ? 'Saving…' : check ? 'Save check' : 'Create check'}</button>
	</div>
</form>
