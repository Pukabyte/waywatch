<script lang="ts">
	// Prometheus endpoint settings: off by default; scraping needs an API
	// token with metrics.view unless unauthenticated access is switched on.
	import { onMount } from 'svelte';
	import { api, errorText } from '../../api.ts';
	import { Async } from '../../async.svelte.ts';
	import { session } from '../../session.svelte.ts';
	import { toast } from '../../toast.svelte.ts';
	import Dialog from '../Dialog.svelte';
	import ErrorState from '../ErrorState.svelte';
	import Icon from '../Icon.svelte';
	import Notice from '../Notice.svelte';
	import Switch from '../notifications/Switch.svelte';
	import CopyButton from './CopyButton.svelte';
	import Section from './Section.svelte';

	interface MetricsSettings {
		enabled: boolean;
		allow_unauthenticated: boolean;
		path: string;
	}

	const settings = new Async<MetricsSettings>();
	let saving = $state(false);
	const scoped = $derived(!!session.principal?.server_scope);

	onMount(() => {
		void settings.run((signal) => api.get<MetricsSettings>('/api/v1/settings/metrics', { signal }));
	});

	const endpoint = $derived(
		typeof location === 'undefined' ? (settings.data?.path ?? '/metrics') : `${location.origin}${settings.data?.path ?? '/metrics'}`
	);
	const target = $derived.by(() => {
		try {
			const u = new URL(endpoint);
			return { host: u.host, scheme: u.protocol.replace(':', ''), path: u.pathname };
		} catch {
			return { host: 'waywatch:8181', scheme: 'http', path: '/metrics' };
		}
	});
	const scrapeConfig = $derived(
		[
			'scrape_configs:',
			'  - job_name: waywatch',
			'    scrape_interval: 30s',
			`    scheme: ${target.scheme}`,
			`    metrics_path: ${target.path}`,
			...(settings.data?.allow_unauthenticated
				? []
				: ['    authorization:', '      type: Bearer', '      credentials_file: /etc/prometheus/waywatch.token']),
			'    static_configs:',
			`      - targets: ['${target.host}']`
		].join('\n')
	);

	async function save(next: { enabled: boolean; allow_unauthenticated: boolean }) {
		saving = true;
		try {
			settings.data = await api.patch<MetricsSettings>('/api/v1/settings/metrics', next);
			toast(
				!next.enabled
					? 'The metrics endpoint is off.'
					: settings.data.allow_unauthenticated
						? 'Anyone who can reach Waywatch can now read the metrics.'
						: 'The metrics endpoint is on. Scrapers need a token with metrics.view.'
			);
		} catch (err) {
			const t = errorText(err);
			toast(`${t.message}${t.hint ? ` ${t.hint}` : ''}`, 'bad', 8000);
		} finally {
			saving = false;
		}
	}

	// ------------------------------------------------ scrape token
	let tokenOpen = $state(false);
	let tokenName = $state('Prometheus');
	let tokenBusy = $state(false);
	let tokenError = $state<{ message: string; hint: string } | null>(null);
	let created = $state<string | null>(null);

	function openToken() {
		tokenName = 'Prometheus';
		tokenError = null;
		created = null;
		tokenOpen = true;
	}

	async function createToken(e: SubmitEvent) {
		e.preventDefault();
		if (!tokenName.trim()) return;
		tokenBusy = true;
		tokenError = null;
		try {
			const r = await api.post<{ token: string }>('/api/v1/auth/tokens', {
				name: tokenName.trim(),
				scopes: ['metrics.view'],
				ttl_days: 365
			});
			created = r.token;
		} catch (err) {
			tokenError = errorText(err);
		} finally {
			tokenBusy = false;
		}
	}
</script>

<Section
	title="Prometheus metrics"
	description="Expose server, stream, play and integration metrics at /metrics in the Prometheus text format."
>
	{#if settings.error && !settings.data}
		<ErrorState error={settings.error} what="metrics settings" />
	{:else if !settings.data}
		<div class="space-y-2"><div class="skeleton h-8"></div><div class="skeleton h-8"></div></div>
	{:else}
		{@const st = settings.data}
		<div class="space-y-5">
			{#if scoped}
				<Notice kind="info">Accounts restricted to specific servers cannot change the metrics endpoint: it covers every server.</Notice>
			{/if}
			<div class="flex flex-wrap items-center justify-between gap-3">
				<div class="min-w-0">
					<p class="text-sm font-medium text-fg">Metrics endpoint</p>
					<p class="text-xs text-muted">Off by default. When off, /metrics answers 404. Provider operation counters remain in memory until restart.</p>
				</div>
				<Switch
					checked={st.enabled}
					label="Enable the metrics endpoint"
					busy={saving}
					disabled={scoped}
					onchange={(v) => save({ enabled: v, allow_unauthenticated: v && st.allow_unauthenticated })}
				/>
			</div>

			{#if st.enabled}
				<div>
					<p class="label">Endpoint</p>
					<div class="flex items-center gap-2">
						<code class="min-w-0 flex-1 rounded bg-sunken px-2 py-1.5 font-mono text-xs break-all text-fg">{endpoint}</code>
						<CopyButton text={endpoint} />
					</div>
				</div>

				<div class="space-y-2">
					<label class="flex items-start gap-2 text-sm">
						<input
							type="checkbox"
							class="checkbox mt-0.5"
							checked={st.allow_unauthenticated}
							disabled={saving || scoped}
							onchange={(e) => save({ enabled: true, allow_unauthenticated: e.currentTarget.checked })}
						/>
						<span>
							<span class="font-medium text-fg">Allow scraping without a token</span>
							<span class="block text-xs text-subtle">
								Only for a Prometheus on a trusted network that cannot send a token. Metrics include server names,
								integration names and activity counts.
							</span>
						</span>
					</label>
					{#if st.allow_unauthenticated}
						<Notice kind="warn" title="Anyone who can reach Waywatch can read the metrics.">
							Turn this off and use a token unless the endpoint is only reachable from your monitoring network.
						</Notice>
					{/if}
				</div>

				{#if !st.allow_unauthenticated}
					<div class="flex flex-wrap items-center justify-between gap-3 rounded-md border border-line px-3 py-2.5">
						<p class="min-w-0 text-sm text-muted">
							Scrapers authenticate with an API token that has the <span class="font-mono text-xs text-fg">metrics.view</span>
							permission, sent as <span class="font-mono text-xs text-fg">Authorization: Bearer &lt;token&gt;</span>.
						</p>
						{#if !session.principal?.via_token}
							<button type="button" class="btn btn-sm" onclick={openToken}><Icon name="key" size={14} /> Create scrape token</button>
						{/if}
					</div>
				{/if}

				<div>
					<div class="mb-1 flex items-center justify-between gap-2">
						<p class="label mb-0">Prometheus scrape configuration</p>
						<CopyButton text={scrapeConfig} />
					</div>
					<pre class="overflow-x-auto rounded bg-sunken px-3 py-2 font-mono text-xs text-fg">{scrapeConfig}</pre>
					<p class="help">
						Every metric, its type and labels are listed in docs/prometheus.md; docs/grafana-dashboard.json is an example
						dashboard. Labels never identify users, items, addresses or sessions.
					</p>
				</div>
			{/if}
		</div>
	{/if}
</Section>

<Dialog bind:open={tokenOpen} title={created ? 'Scrape token created' : 'Create a scrape token'} size="md">
	{#if created}
		<div class="space-y-3">
			<Notice kind="warn" title="Copy this token now">It will not be shown again. Save it in the file your scrape configuration reads.</Notice>
			<div class="flex items-center gap-2">
				<code class="min-w-0 flex-1 rounded bg-sunken px-2 py-1.5 font-mono text-xs break-all text-fg">{created}</code>
				<CopyButton text={created} />
			</div>
			<p class="help">It can only read /metrics, expires in a year and can be revoked under API tokens.</p>
		</div>
	{:else}
		<form id="metrics-token-form" class="space-y-4" onsubmit={createToken} novalidate>
			<div>
				<label class="label" for="metrics-token-name">Name</label>
				<input id="metrics-token-name" class="input" maxlength="100" bind:value={tokenName} />
				{#if !tokenName.trim()}<p class="help text-bad!">Enter a name.</p>{/if}
			</div>
			<p class="text-sm text-muted">
				The token gets only the <span class="font-mono text-xs text-fg">metrics.view</span> permission and expires in a year.
			</p>
			{#if tokenError}<Notice kind="bad" title={tokenError.message} hint={tokenError.hint} />{/if}
		</form>
	{/if}
	{#snippet footer()}
		{#if created}
			<button type="button" class="btn btn-primary" onclick={() => (tokenOpen = false)}>Done</button>
		{:else}
			<button type="button" class="btn btn-ghost" onclick={() => (tokenOpen = false)}>Cancel</button>
			<button type="submit" form="metrics-token-form" class="btn btn-primary" disabled={tokenBusy || !tokenName.trim()}>
				{tokenBusy ? 'Creating…' : 'Create token'}
			</button>
		{/if}
	{/snippet}
</Dialog>
