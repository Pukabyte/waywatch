<script lang="ts">
	// Create a single-use enrollment token and show it once, with install
	// commands for each platform.
	import { api, errorText } from '../../api.ts';
	import { session } from '../../session.svelte.ts';
	import {
		dockerInstall,
		linuxInstall,
		windowsInstall,
		ROLE_LABELS,
		type AgentRole,
		type EnrollmentCreated
	} from '../../infra.ts';
	import { formatDateTime } from '../../format.ts';
	import Dialog from '../Dialog.svelte';
	import Notice from '../Notice.svelte';
	import CopyButton from '../settings/CopyButton.svelte';

	let { open = $bindable(), oncreated }: { open: boolean; oncreated?: () => void } = $props();

	let name = $state('');
	let loc = $state('');
	let roles = $state<AgentRole[]>(['metrics']);
	let ttl = $state('60');
	let busy = $state(false);
	let touched = $state(false);
	let error = $state<{ message: string; hint: string } | null>(null);
	let created = $state<EnrollmentCreated | null>(null);
	let platform = $state<'linux' | 'docker' | 'windows'>('linux');

	$effect(() => {
		if (open) {
			name = '';
			loc = '';
			roles = ['metrics'];
			ttl = '60';
			touched = false;
			error = null;
			created = null;
			platform = 'linux';
		}
	});

	const serverUrl = $derived(created?.server_url || window.location.origin);
	const commands = $derived.by(() => {
		if (!created) return '';
		const input = { serverUrl, token: created.token };
		return platform === 'linux' ? linuxInstall(input) : platform === 'docker' ? dockerInstall(input) : windowsInstall(input);
	});
	const httpWarning = $derived(serverUrl.startsWith('http://'));

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		touched = true;
		error = null;
		if (!name.trim() || roles.length === 0) return;
		busy = true;
		try {
			created = await api.post<EnrollmentCreated>('/api/v1/agents/enrollments', {
				name: name.trim(),
				location: loc.trim(),
				roles,
				ttl_minutes: Number(ttl)
			});
			oncreated?.();
		} catch (err) {
			error = errorText(err);
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title={created ? 'Install the agent' : 'Add an agent'} size="lg">
	{#if created}
		<div class="space-y-4">
			<Notice kind="warn" title="Shown only once">
				{created.note} It expires {formatDateTime(created.enrollment.expires_at)}.
			</Notice>
			<div class="flex items-center gap-2">
				<code class="min-w-0 flex-1 rounded bg-sunken px-2 py-1.5 font-mono text-xs break-all text-fg">{created.token}</code>
				<CopyButton text={created.token} label="Copy token" />
			</div>
			{#if !created.server_url}
				<p class="help">
					The commands use this page's address, <span class="font-mono">{serverUrl}</span>. Set the public base URL in
					the server configuration if agents reach Waywatch at a different address.
				</p>
			{/if}
			{#if httpWarning}
				<Notice kind="warn" title="This address is not HTTPS">
					The agent refuses http:// unless started with <code class="font-mono">--allow-http</code>, because its
					credential would travel unencrypted. Put Waywatch behind TLS before enrolling remote agents.
				</Notice>
			{/if}
			<div>
				<div class="mb-2 flex flex-wrap items-center gap-1 rounded-md border border-line bg-surface p-0.5" role="group" aria-label="Platform">
					{#each [['linux', 'Linux (systemd)'], ['docker', 'Docker'], ['windows', 'Windows']] as [id, label] (id)}
						<button
							type="button"
							class="btn btn-sm border-transparent {platform === id ? 'bg-accent-soft text-fg' : 'btn-ghost'}"
							aria-pressed={platform === id}
							onclick={() => (platform = id as typeof platform)}>{label}</button
						>
					{/each}
					<span class="flex-1"></span>
					<CopyButton text={commands} label="Copy commands" />
				</div>
				<pre class="max-h-80 overflow-auto rounded bg-sunken p-3 font-mono text-xs leading-5 whitespace-pre text-fg">{commands}</pre>
				{#if platform === 'docker'}
					<p class="help">
						Runs unprivileged and never touches the Docker socket. The host file system is mounted read-only so the
						agent reports host metrics; per-process GPU engine data needs the native install.
					</p>
				{:else if platform === 'windows'}
					<p class="help">The service logs to C:\ProgramData\Waywatch\agent.log.</p>
				{/if}
			</div>
			<p class="help">The agent appears in the list after its first report. See docs/agent.md for all options.</p>
		</div>
	{:else}
		<form id="enroll-form" class="space-y-4" onsubmit={submit} novalidate>
			<div>
				<label class="label" for="en-name">Name</label>
				<input
					id="en-name"
					class="input"
					maxlength="100"
					placeholder="e.g. media-host or probe-frankfurt"
					bind:value={name}
					aria-invalid={touched && !name.trim() ? 'true' : undefined}
				/>
				{#if touched && !name.trim()}<p class="help text-bad!">Enter a name.</p>{/if}
			</div>
			<div>
				<label class="label" for="en-loc">Location</label>
				<input id="en-loc" class="input" maxlength="96" placeholder="e.g. Home, Frankfurt, US East" bind:value={loc} />
				<p class="help">Probe results are grouped by location, so one failing region does not mark a server down.</p>
			</div>
			<fieldset>
				<legend class="label">Roles</legend>
				<div class="flex flex-wrap gap-4">
					{#each ['metrics', 'probe'] as r (r)}
						<label class="flex items-center gap-2 text-sm">
							<input type="checkbox" class="checkbox" value={r} bind:group={roles} />
							{ROLE_LABELS[r as AgentRole]}
						</label>
					{/each}
				</div>
				{#if touched && roles.length === 0}<p class="help text-bad!">Choose at least one role.</p>{/if}
				<p class="help">Host metrics: CPU, memory, disks, network, GPU and transcodes of the machine it runs on. Probes: checks you configure, run from this location.</p>
			</fieldset>
			<div>
				<label class="label" for="en-ttl">Token valid for</label>
				<select id="en-ttl" class="select" bind:value={ttl}>
					<option value="15">15 minutes</option>
					<option value="60">1 hour</option>
					<option value="1440">1 day</option>
					<option value="10080">7 days</option>
				</select>
			</div>
			{#if session.principal?.via_token}
				<Notice kind="info">API tokens cannot create enrollment tokens. Sign in to the web interface.</Notice>
			{/if}
			{#if error}<Notice kind="bad" title={error.message} hint={error.hint} />{/if}
		</form>
	{/if}
	{#snippet footer()}
		{#if created}
			<button type="button" class="btn btn-primary" onclick={() => (open = false)}>Done</button>
		{:else}
			<button type="button" class="btn btn-ghost" onclick={() => (open = false)}>Cancel</button>
			<button type="submit" form="enroll-form" class="btn btn-primary" disabled={busy}>
				{busy ? 'Creating…' : 'Create enrollment token'}
			</button>
		{/if}
	{/snippet}
</Dialog>
